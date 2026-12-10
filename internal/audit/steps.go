package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// waitStable waits until document is complete, fonts are ready, DOM mutations settle for quietMs,
// and two animation frames complete (capped at maxWaitMs).
func waitStable(ctx context.Context, cl *cdp.Client, quietMs, maxWaitMs int) {
	if quietMs <= 0 {
		quietMs = 45
	}
	if maxWaitMs <= 0 {
		maxWaitMs = 2500
	}
	expr := fmt.Sprintf(`new Promise(resolve => {
		const quietMs = %d;
		const maxMs = %d;
		let done = false;
		let quietTimer = null;
		const finish = () => {
			if (done) return;
			done = true;
			if (quietTimer) clearTimeout(quietTimer);
			if (obs) obs.disconnect();
			requestAnimationFrame(() => requestAnimationFrame(() => resolve('stable')));
		};
		const maxTimer = setTimeout(finish, maxMs);
		let obs = null;
		const bump = () => {
			if (quietTimer) clearTimeout(quietTimer);
			quietTimer = setTimeout(() => { clearTimeout(maxTimer); finish(); }, quietMs);
		};
		const start = () => {
			try {
				obs = new MutationObserver(bump);
				if (document.body) obs.observe(document.body, { childList: true, subtree: true, attributes: true });
			} catch (_) {}
			const fonts = (document.fonts && document.fonts.ready) ? document.fonts.ready : Promise.resolve();
			fonts.then(bump, bump);
		};
		if (document.readyState === 'complete') {
			start();
		} else {
			window.addEventListener('load', start, { once: true });
		}
	})`, quietMs, maxWaitMs)

	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(maxWaitMs+1000)*time.Millisecond)
	defer cancel()
	_, _ = cl.Call(waitCtx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	})
}

// StepResult records the outcome of a single interaction/assertion step.
type StepResult struct {
	Tab          string `json:"tab,omitempty"`
	FaultApplied bool   `json:"fault_applied,omitempty"`
	Skipped      string `json:"skipped,omitempty"`
	Action       string `json:"action"`
	Target       string `json:"target,omitempty"`
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	SnapPath     string `json:"snap_path,omitempty"`
	DurationMs   int64  `json:"duration_ms"`
}

// Shared JS helper to resolve an element by CSS selector, form label, or button/link visible text.
const locateElementJS = `
const findEl = (sel, label, text) => {
  if (sel) {
    const el = document.querySelector(sel);
    if (el) return el;
  }
  if (label) {
    const needle = label.trim().toLowerCase();
    // 1. Matching <label> (via for= or nested input)
    for (const lb of document.querySelectorAll('label')) {
      const lt = (lb.innerText || lb.textContent || '').replace(/\*/g, '').trim().toLowerCase();
      if (lt === needle || lt.includes(needle)) {
        const forId = lb.getAttribute('for');
        if (forId) {
          const target = document.getElementById(forId);
          if (target) return target;
        }
        const nested = lb.querySelector('input, select, textarea');
        if (nested) return nested;
        if (lb.parentElement) {
          const sib = lb.parentElement.querySelector('input, select, textarea');
          if (sib) return sib;
        }
      }
    }
    // 2. Matching aria-label, placeholder, or name
    for (const el of document.querySelectorAll('input, select, textarea')) {
      const al = (el.getAttribute('aria-label') || '').trim().toLowerCase();
      const ph = (el.getAttribute('placeholder') || '').trim().toLowerCase();
      const nm = (el.getAttribute('name') || '').trim().toLowerCase();
      if (al === needle || ph === needle || nm === needle || al.includes(needle) || ph.includes(needle)) {
        return el;
      }
    }
  }
  if (text) {
    const needle = text.trim().toLowerCase();
    const clickables = document.querySelectorAll('button, a, input[type="submit"], input[type="button"], [role="button"]');
    let partial = null;
    for (const el of clickables) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 && r.height === 0) continue;
      const t = (el.innerText || el.value || el.getAttribute('aria-label') || '').trim().toLowerCase();
      if (t === needle) return el;
      if (!partial && t.includes(needle)) partial = el;
    }
    if (partial) return partial;
  }
  return null;
};
`

func stepTargetSummary(st manifest.Step) string {
	if st.Selector != "" {
		return st.Selector
	}
	if st.Label != "" {
		return "label:" + st.Label
	}
	if st.Text != "" {
		return "text:" + st.Text
	}
	return st.Value
}

func runSteps(
	ctx context.Context,
	cl *cdp.Client,
	baseURL string,
	spec ShotSpec,
	inflightCount func() int,
	netIntercept *networkInterceptor,
	filmstrip bool,
	snapFn func(name string) (string, error),
) ([]StepResult, []string) {
	var results []StepResult
	var failures []string
	primary := newJourneyTab(cl, netIntercept, inflightCount, snapFn)
	tabs := map[string]*journeyTab{"": primary}
	ordered := []*journeyTab{primary}
	settle := func() {
		if netIntercept.recordGateActive() {
			waitStable(ctx, cl, 40, 350)
			return
		}
		if inflightCount != nil {
			waitNetworkIdle(ctx, inflightCount, 80, 3500)
		}
		waitStable(ctx, cl, 40, 2000)
		if inflightCount != nil && inflightCount() > 0 {
			waitNetworkIdle(ctx, inflightCount, 80, 2500)
			waitStable(ctx, cl, 35, 1000)
		}
	}

	for i, st := range spec.Steps {
		t0 := time.Now()
		res := StepResult{Tab: st.Tab, Action: st.Action, Target: stepTargetSummary(st), OK: true}
		var err error
		active := tabs[st.Tab]
		if active == nil {
			res.OK = false
			res.Error = "unknown tab: " + st.Tab
			results = append(results, res)
			failures = append(failures, res.Error)
			break
		}
		cl, netIntercept, inflightCount, snapFn = active.cl, active.network, active.inflight, active.snap
		checkpoint, observations := &active.checkpoint, active.observations
		if spec.fault == "context-click" && st.Action == "right_click" {
			st.Action = "click"
			res.FaultApplied = true
		}
		if spec.fault == "drop-noop" && st.Action == "drag" {
			res.FaultApplied = true
			results = append(results, res)
			continue
		}
		switch st.Action {
		case "remember_records", "reveal_record", "assert_records":
			err = active.recordFields(ctx, st)
		case "assert_error_message", "require_record_keys", "require_unique", "assert_unique", "remember_record_order", "assert_record_order", "assert_attachments":
			err = active.recordAssertion(ctx, st)
		case "drag_cancel":
			err = cancelRecordDrag(ctx, cl, st)
		case "attach_image":
			var cleanup func()
			cleanup, err = attachTestImage(ctx, cl, st)
			if cleanup != nil {
				defer cleanup()
			}
		case "remember_value", "assert_original_value":
			var current string
			err = readJS(ctx, cl, fmt.Sprintf("String(document.querySelector(%s).value)", jsStr(st.Selector)), &current)
			if err == nil {
				if st.Action == "remember_value" {
					active.originalValues[st.Selector] = current
				} else if want, ok := active.originalValues[st.Selector]; !ok || want != current {
					err = fmt.Errorf("original field value was not preserved")
				}
			}
		case "require_change":
			var current string
			err = readJS(ctx, cl, fmt.Sprintf("String(document.querySelector(%s).value)", jsStr(st.Selector)), &current)
			if err == nil && current == st.Value {
				err = errWorkflowPrecondition
			}
		case "view_link":
			err = readJS(ctx, cl, fmt.Sprintf(`(()=>{const a=document.querySelector(%s);if(!a?.href || a.origin!==location.origin || (a.target && a.target!=='_self'))throw Error('expected same-tab same-origin link');a.scrollIntoView({block:'nearest'});return a.href})()`, jsStr(st.Selector)), &active.linkLocation)
		case "remember_location":
			err = readJS(ctx, cl, "location.href", &active.originLocation)
		case "assert_location", "assert_link_location":
			want := active.originLocation
			if st.Action == "assert_link_location" {
				want = active.linkLocation
			}
			if want == "" {
				err = fmt.Errorf("missing navigation checkpoint")
			} else {
				err = evalStepJS(ctx, cl, fmt.Sprintf("location.href===%s?'':'unexpected browser location'", jsStr(want)))
			}
		case "open_tab":
			if spec.tabs == nil || st.Name == "" || tabs[st.Name] != nil {
				err = fmt.Errorf("open_tab needs an unused name and a live browser")
				break
			}
			var t *journeyTab
			t, err = spec.tabs.open(ctx, st)
			if err == nil {
				tabs[st.Name] = t
				ordered = append(ordered, t)
			}
		case "history_back", "history_forward", "reload_page":
			err = historyStep(ctx, cl, st.Action)
			if err == nil {
				settle()
			}
		case "lose_response", "assert_response_lost":
			if netIntercept == nil {
				err = fmt.Errorf("network interception unavailable")
			} else {
				err = netIntercept.lossStep(ctx, cl, st)
			}
		case "remember_scroll", "assert_scroll":
			err = active.scrollStep(ctx, st)
		case "confirm_cleanup":
			if active.cleanup == nil {
				err = fmt.Errorf("missing arm_cleanup")
			} else {
				active.cleanup.CleanupGuard = nil
			}
		case "arm_cleanup":
			if st.Selector == "" {
				err = fmt.Errorf("cleanup requires an explicit selector")
				break
			}
			copy := st
			active.cleanup = &copy
		case "revisit":
			err = revisit(ctx, cl, spec.URL, st.Value)
			if err == nil {
				settle()
			}
		case "require_visible", "require_new_values", "wait_output", "remember_output", "assert_same_output", "assert_output", "assert_focus", "ime_commit", "paste", "select_all":
			err = workflowInput(ctx, cl, st, observations)
		case "assert_response_status", "hold_record_response", "hold_response", "wait_held", "release_response":
			if netIntercept == nil {
				err = fmt.Errorf("network interceptor unavailable")
				break
			}
			err = netIntercept.responseStep(ctx, cl, st)
			if err == nil && (st.Action == "release_response" || st.Action == "assert_response_status") {
				settle()
			}
		case "mark_retry", "mark_requests", "assert_request", "assert_no_request", "assert_request_count", "mark_document", "assert_reloaded", "assert_same_document", "remember_form_values", "assert_form_values", "assert_form_changed":
			err = checkpoint.verify(ctx, cl, netIntercept, st)
		case "goto":
			targetURL := resolveRouteURL(baseURL, st.Value)
			if tryInertiaNavigate(ctx, cl, targetURL) {
				time.Sleep(35 * time.Millisecond)
				settle()
			} else if err = navigate(ctx, cl, targetURL); err == nil {
				time.Sleep(50 * time.Millisecond)
				settle()
			}

		case "click", "submit", "dblclick", "right_click":
			sel := st.Selector
			if st.Action == "submit" && sel == "" && st.Text == "" && st.Label == "" {
				sel = `button[type="submit"], input[type="submit"]`
			}
			var pt point
			pt, err = elementPoint(ctx, cl, sel, st.Label, st.Text, st.Position)
			if err == nil {
				err = dispatchClick(ctx, cl, pt, st.Action)
			}
			if err == nil {
				time.Sleep(40 * time.Millisecond)
				settle()
			}

		case "fill":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				%s
				const el = findEl(%s, %s, %s);
				if (!el) return 'input not found: ' + %s;
				if (el.matches(':disabled,[aria-disabled=true]') || el.readOnly) return 'field is not editable';
                el.scrollIntoView({ block: 'center' });
				el.focus();
				const proto = el.tagName === 'TEXTAREA' ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
				const desc = Object.getOwnPropertyDescriptor(proto, 'value');
				if (desc && desc.set) desc.set.call(el, %s);
				else el.value = %s;
				el.dispatchEvent(new Event('input', { bubbles: true }));
				el.dispatchEvent(new Event('change', { bubbles: true }));
				el.dispatchEvent(new Event('blur', { bubbles: true }));
				return '';
			})()`, locateElementJS, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), jsStr(st.Value), jsStr(st.Value)))

		case "select":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				%s
				const el = findEl(%s, %s, %s);
				if (!el || el.tagName !== 'SELECT') return 'select not found: ' + %s;
                if (el.matches(':disabled,[aria-disabled=true]') || !el.getClientRects().length || getComputedStyle(el).visibility==='hidden') return 'select is disabled or hidden';
				const want = %s;
				let matched = false;
				for (const opt of el.options) {
					if (opt.value === want || (opt.text || '').trim().toLowerCase() === want.trim().toLowerCase()) {
						if(opt.matches(':disabled') || opt.hidden || opt.closest('optgroup[hidden]')) continue;
                        el.value = opt.value;
                        matched = true;
						break;
					}
				}
				if (!matched) return 'no enabled matching option';
				el.dispatchEvent(new Event('input', { bubbles: true }));
				el.dispatchEvent(new Event('change', { bubbles: true }));
				return '';
			})()`, locateElementJS, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), jsStr(st.Value)))

		case "check", "uncheck":
			want := st.Action == "check"
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				%s
				const el = findEl(%s, %s, %s);
				if (!el) return 'checkbox/toggle not found: ' + %s;
				if (el.checked !== %t) {
					el.click();
				}
				return '';
			})()`, locateElementJS, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), want))

		case "drag":
			from, pErr := elementCenter(ctx, cl, st.Selector, st.Label, st.Text)
			if pErr != nil {
				err = fmt.Errorf("drag source %s: %w", stepTargetSummary(st), pErr)
			} else {
				to := point{X: from.X + float64(st.DX), Y: from.Y + float64(st.DY)}
				if err = dispatchDragAt(ctx, cl, from, to, st.ToSelector, st.Position, 10); err == nil {
					time.Sleep(35 * time.Millisecond)
					settle()
				}
			}

		case "wheel":
			pt := point{X: float64(spec.Width) / 2, Y: float64(spec.Height) / 2}
			if st.Selector != "" || st.Label != "" || st.Text != "" {
				pt, err = elementCenter(ctx, cl, st.Selector, st.Label, st.Text)
				if err != nil {
					break
				}
			}
			if err = dispatchWheel(ctx, cl, pt, st.DX, st.DY); err == nil {
				waitStable(ctx, cl, 35, 600)
			}

		case "type":
			if st.Selector != "" || st.Label != "" || st.Text != "" {
				err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
					%s
					const el = findEl(%s, %s, %s);
					if (!el) return 'type target not found: ' + %s;
					el.focus();
					return '';
				})()`, locateElementJS, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st))))
			}
			if err == nil {
				_, err = cl.Call(ctx, "Input.insertText", map[string]any{"text": st.Value})
			}

		case "press":
			if st.Selector != "" || st.Label != "" || st.Text != "" {
				err = evalStepJS(ctx, cl, fmt.Sprintf(`(()=>{%s;const el=findEl(%s,%s,%s);if(!el)return 'key target unavailable';el.focus();return document.activeElement===el?'':'key target not focused'})()`, locateElementJS, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text)))
				if err != nil {
					break
				}
			}
			key := st.Value
			if key == "" {
				key = "Enter"
			}
			if err = dispatchKeyCombo(ctx, cl, key); err == nil {
				time.Sleep(35 * time.Millisecond)
				settle()
			}

		case "eval":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => { %s; return ''; })()`, st.Value))

		case "assert_eval":
			err = evalStepPromiseJS(ctx, cl, fmt.Sprintf(`(async () => {
				const ok = Boolean(await (%s));
				return ok ? '' : ('assert_eval failed: ' + %s);
			})()`, st.Value, jsStr(st.Value)))

		case "wait_fn":
			err = evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve => {
				const deadline = Date.now() + 4000;
				const check = async () => {
					try {
							if (Boolean(await (%s))) return resolve('');
					} catch (_) {}
					if (Date.now() > deadline) return resolve('timed out waiting for fn: ' + %s);
					setTimeout(check, 35);
				};
				check();
			})`, st.Value, jsStr(st.Value)))

		case "stays":
			dur := st.DurationMs
			if dur <= 0 {
				dur = 500
			}
			err = evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve => {
				const end = Date.now() + %d;
				const check = () => {
					try {
						if (!Boolean((%s))) return resolve('condition broke during stays: ' + %s);
					} catch (e) {
						return resolve('stays error: ' + String(e));
					}
					if (Date.now() >= end) return resolve('');
					setTimeout(check, 40);
				};
				check();
			})`, dur, st.Value, jsStr(st.Value)))

		case "assert_required", "assert_optional", "assert_checked", "assert_unchecked", "assert_enabled", "assert_disabled", "assert_open", "assert_closed", "assert_expanded", "assert_collapsed", "assert_selected", "assert_order", "assert_inside":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
                const e=document.querySelector(%s),action=%s;
                if(!e)return 'assertion target missing';
                const order=%s;
                if(action==='assert_order'){
                    const nodes=JSON.parse(order).map(s=>document.querySelector(s));
                    return nodes.every((n,i)=>n && n.parentElement===e && (!i || (nodes[i-1].compareDocumentPosition(n)&4)))?'':'unexpected item order';
                }
                if(action==='assert_inside')return document.querySelector(%s)?.contains(e)?'':'unexpected drop location';
                const required=e.required===true || e.getAttribute('aria-required')==='true';
                const properties={assert_required:required,assert_optional:!required,assert_checked:e.checked===true,assert_unchecked:e.checked===false,assert_enabled:!e.matches(':disabled,[aria-disabled=true]'),assert_disabled:e.matches(':disabled,[aria-disabled=true]'),assert_open:e.open===true,assert_closed:e.open===false,assert_expanded:e.getAttribute('aria-expanded')==='true',assert_collapsed:e.getAttribute('aria-expanded')==='false',assert_selected:e.getAttribute('aria-selected')==='true'};
                return properties[action]?'':'unexpected control state: '+action
            })()`, jsStr(st.Selector), jsStr(st.Action), jsStr(st.Value), jsStr(st.ToSelector)))
		case "assert_invalid", "assert_valid":
			wantValid := st.Action == "assert_valid"
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				%s
				const el = findEl(%s, %s, %s);
				if (!el || typeof el.checkValidity !== 'function') return 'validatable field not found: ' + %s;
				const valid = el.checkValidity() && el.getAttribute('aria-invalid') !== 'true';
				if (valid !== %t) {
					return 'expected valid=' + %t + ', got valid=' + valid + ' (msg: ' + (el.validationMessage || '') + ')';
				}
				return '';
			})()`, locateElementJS, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), wantValid, wantValid))

		case "scroll":
			target := st.Value
			if target == "" {
				target = "bottom"
			}
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const sel = %s;
				const val = %s;
				const el = sel ? document.querySelector(sel) : document.scrollingElement || document.documentElement;
				if (!el) return 'scroll target not found: ' + sel;
				if (val === 'bottom') el.scrollTop = el.scrollHeight;
				else if (val === 'top') el.scrollTop = 0;
				else if (val === 'right') el.scrollLeft = el.scrollWidth;
				else el.scrollTop = parseInt(val, 10) || 0;
				return '';
			})()`, jsStr(st.Selector), jsStr(target)))
			if err == nil {
				waitStable(ctx, cl, 30, 500)
			}

		case "wait_text":
			err = evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve => {
				const needle = %s;
				const deadline = Date.now() + 4000;
				const check = () => {
					const txt = (document.body && document.body.innerText) || '';
					if (txt.includes(needle)) return resolve('');
					if (Date.now() > deadline) return resolve('timed out waiting for text: ' + needle);
					setTimeout(check, 35);
				};
				check();
			})`, jsStr(st.Value)))

		case "wait_selector", "wait_visible", "wait_hidden":
			err = evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve => {
				const sel = %s;
				const deadline = Date.now() + 4000;
				const check = () => {
					const el = document.querySelector(sel);
                    const visible = !!(el?.getClientRects().length && getComputedStyle(el).visibility !== 'hidden');
                    if (%s === 'wait_selector' ? el : visible === (%s === 'wait_visible')) return resolve('');
					if (Date.now() > deadline) return resolve('timed out waiting for selector: ' + sel);
					setTimeout(check, 35);
				};
				check();
			})`, jsStr(st.Selector), jsStr(st.Action), jsStr(st.Action)))

		case "assert_text":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const txt = (document.body && document.body.innerText) || '';
				return txt.includes(%s) ? '' : ('expected text not found: ' + %s);
			})()`, jsStr(st.Value), jsStr(st.Value)))

		case "assert_no_text":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const txt = (document.body && document.body.innerText) || '';
				return !txt.includes(%s) ? '' : ('unexpected text still present: ' + %s);
			})()`, jsStr(st.Value), jsStr(st.Value)))

		case "assert_selector":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				return document.querySelector(%s) ? '' : ('expected selector not found: ' + %s);
			})()`, jsStr(st.Selector), jsStr(st.Selector)))

		case "assert_url":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const cur = window.location.href;
				return cur.includes(%s) ? '' : ('expected URL to include ' + %s + ', got ' + cur);
			})()`, jsStr(st.Value), jsStr(st.Value)))

		case "assert_value":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				%s
				const el = findEl(%s, %s, %s);
				if (!el) return 'field not found for assert_value: ' + %s;
				const got = String(el.value ?? '');
				const want = %s;
				return got === want ? '' : ('expected value ' + JSON.stringify(want) + ', got ' + JSON.stringify(got));
			})()`, locateElementJS, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), jsStr(st.Value)))

		case "assert_no_overflow":
			err = evalStepJS(ctx, cl, `(() => {
				const sw = document.documentElement.scrollWidth;
				const cw = document.documentElement.clientWidth;
				return sw <= cw + 2 ? '' : ('horizontal overflow: ' + sw + 'px > ' + cw + 'px');
			})()`)

		case "slow_network":
			delay := st.DurationMs
			if delay <= 0 {
				delay = 500
			}
			if netIntercept != nil {
				err = netIntercept.addRule(ctx, cl, netRule{pattern: st.Value, delayMs: delay})
			}

		case "block_network":
			if netIntercept != nil {
				err = netIntercept.addRule(ctx, cl, netRule{pattern: st.Value, block: true})
			}

		case "clear_network":
			if netIntercept != nil {
				err = netIntercept.clear(ctx, cl)
			}

		case "looks":
			err = spec.looks.runLooksStep(ctx, cl, spec, st, spec.looksSteps)

		case "snap":
			snapName := st.Name
			if snapName == "" {
				snapName = fmt.Sprintf("step-%d", i+1)
			}
			var p string
			p, err = snapFn(snapName)
			res.SnapPath = p

		default:
			err = fmt.Errorf("unknown step action %q", st.Action)
		}

		if err == nil && st.Selector != "" {
			switch st.Action {
			case "fill", "type", "press", "select", "check", "uncheck", "ime_commit", "paste":
				observations.edited[st.Selector] = true
			}
		}
		if err == nil && (st.Action == "fill" || st.Action == "type") && st.Selector != "" {
			active.edited = st.Selector
		}
		if err == nil && spec.fault == "clear-on-click" && st.Action == "click" && active.edited != "" {
			var applied bool
			err = readJS(ctx, cl, fmt.Sprintf(`(()=>{const e=document.querySelector(%s); if(!e || !e.value) return false; e.value=''; e.dispatchEvent(new Event('input',{bubbles:true})); return true})()`, jsStr(active.edited)), &applied)
			res.FaultApplied = applied
		}
		res.DurationMs = time.Since(t0).Milliseconds()
		if err == errWorkflowPrecondition || err == errRecordIdentity || err == errDragUnobserved {
			res.OK = false
			res.Skipped = err.Error()
			results = append(results, res)
			break
		}
		if err == errAmbientRequests {
			res.OK = false
			res.Skipped = err.Error()
			results = append(results, res)
			continue
		}
		if err != nil {
			res.OK = false
			res.Error = err.Error()
			// Auto-capture failure screenshot for instant AI/human debugging
			if p, sErr := snapFn(fmt.Sprintf("fail-step-%d", i+1)); sErr == nil {
				res.SnapPath = p
			}
			failures = append(failures, fmt.Sprintf("step[%d] %s: %s", i, st.Action, err.Error()))
		} else if filmstrip && st.Action != "snap" && res.SnapPath == "" {
			if p, sErr := snapFn(fmt.Sprintf("film-%02d-%s", i+1, st.Action)); sErr == nil {
				res.SnapPath = p
			}
		}
		results = append(results, res)
		if err != nil {
			break // Stop flow on first failed step so cascading errors don't obscure root cause
		}
	}
	for _, active := range ordered {
		cleanup := active.cleanup
		if cleanup == nil {
			continue
		}
		err := runCleanup(ctx, active.cl, spec.URL, *cleanup)
		res := StepResult{Action: "cleanup", Target: cleanup.Selector, OK: err == nil}
		if err != nil {
			res.Error = err.Error()
			failures = append(failures, "cleanup: "+err.Error())
		}
		results = append(results, res)
	}
	return results, failures
}

func jsStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func evalStepJS(ctx context.Context, cl *cdp.Client, expr string) error {
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	})
	if err != nil {
		return err
	}
	return parseStepEvalError(raw)
}

func evalStepPromiseJS(ctx context.Context, cl *cdp.Client, expr string) error {
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	})
	if err != nil {
		return err
	}
	return parseStepEvalError(raw)
}

func parseStepEvalError(raw json.RawMessage) error {
	var wrap struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return err
	}
	if wrap.ExceptionDetails != nil {
		return fmt.Errorf("js exception: %s", wrap.ExceptionDetails.Text)
	}
	if msg := strings.TrimSpace(wrap.Result.Value); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}
