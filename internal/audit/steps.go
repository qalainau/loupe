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
	Note         string `json:"note,omitempty"`   // the step ran, but its target was not the only match (a WARN of the shot)
	Output       string `json:"output,omitempty"` // what a read step found
	Action       string `json:"action"`
	Target       string `json:"target,omitempty"`
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	SnapPath     string `json:"snap_path,omitempty"`
	DurationMs   int64  `json:"duration_ms"`
}

// Shared JS helper to resolve an element by CSS selector, form label, or visible text. resolveEl returns
// {el, err, cands, by}: err is a reason the step cannot run, cands the elements that matched equally well (for the
// "more than one" check) and by the key they matched on. findEl keeps the older "just the element" shape.
// A step's nth (1-based, see locateJS) picks one of several matches instead of failing the step.
const locateElementJS = `
const SUBMIT_TARGET = '@@submit';
// foldText_ makes two spellings of the same text equal: Unicode hyphens become "-", no-break and thin spaces become
// a space, zero-width characters and soft hyphens vanish.
const foldText_ = s => String(s == null ? '' : s).replace(/[\u2010-\u2015\u2212]/g, '-').replace(/[\u00A0\u2000-\u200A\u202F\u205F]/g, ' ').replace(/[\u200B-\u200D\u2060\uFEFF\u00AD]/g, '');
const normT_ = s => foldText_(s).replace(/\s+/g, ' ').trim().toLowerCase();
const visibleEl_ = el => {
  const r = el.getBoundingClientRect();
  return (r.width > 0 || r.height > 0) && getComputedStyle(el).visibility !== 'hidden';
};
const chromeEl_ = el => !!el.closest('nav, aside, [role=navigation], [role=search], .fi-sidebar, .fi-topbar, .fi-global-search');
const toolbarEl_ = el => !!el.closest('[role=toolbar], .fi-fo-rich-editor, .tiptap, .ProseMirror, .trix-button-row');
const menuEl_ = el => !!el.closest('[role=menu], .fi-user-menu, .fi-dropdown-panel, [data-user-menu]');
const LOGOUT_ = /log[\s_-]?out|sign[\s_-]?out|ログアウト|サインアウト/i;
const logoutEl_ = el => [el.form && el.form.getAttribute('action'), el.getAttribute('formaction'), el.getAttribute('wire:click'), el.getAttribute('aria-label'), el.innerText || el.value].some(h => LOGOUT_.test(h || ''));
const elText_ = el => normT_(el.innerText || el.value || el.getAttribute('aria-label') || el.textContent);
const describeEl_ = el => {
  let s = '';
  for (const a of ['data-testid', 'data-test', 'data-cy']) if (!s && el.getAttribute(a)) s = '[' + a + '="' + el.getAttribute(a) + '"]';
  if (!s && el.id) s = /^[A-Za-z_][\w-]*$/.test(el.id) ? '#' + el.id : '[id="' + el.id + '"]';
  if (!s && el.getAttribute('name')) s = '[name="' + el.getAttribute('name') + '"]';
  if (!s && el.getAttribute('aria-label')) s = '[aria-label="' + el.getAttribute('aria-label') + '"]';
  if (!s) s = el.tagName.toLowerCase() + (elText_(el) ? ' "' + elText_(el).slice(0, 30) + '"' : '');
  const where = el.closest('aside, .fi-sidebar, nav, header, .fi-topbar, table, dialog, [role=dialog], form, main');
  const place = where && (where.matches('.fi-topbar') ? 'topbar' : where.matches('.fi-sidebar') ? 'sidebar' : where.tagName.toLowerCase());
  return s + (place ? ' (in ' + place + ')' : '');
};
const innermost_ = els => els.filter(a => !els.some(b => b !== a && a.contains(b)));
const BROAD_TEXT_ = '[role=option], [role=menuitem], [role=menuitemradio], [role=menuitemcheckbox], [role=tab], [role=treeitem], [role=listitem], li, td, th, label, summary';
const SHOWN_BUTTONS_ = 'button, a[href], input[type="submit"], input[type="button"], [role="button"]';
const quoteList_ = (list, max) => list.slice(0, max).map(t => '"' + t.slice(0, 40) + '"').join(', ');
const wordsOf_ = s => normT_(s).match(/[\p{L}\p{N}]{3,}/gu) || [];
// nearest_ puts the texts that share a word with the wanted one (or contain it, or sit inside it) first.
const nearest_ = (want, texts) => {
  const ws = wordsOf_(want), w = normT_(want);
  const scored = [];
  texts.forEach((t, i) => {
    const n = normT_(t);
    if (!n) return;
    let score = wordsOf_(n).filter(x => ws.includes(x)).length;
    if (w && (n.includes(w) || w.includes(n))) score += 3;
    if (score > 0) scored.push({ t, i, score });
  });
  scored.sort((a, b) => b.score - a.score || a.i - b.i);
  return scored.map(x => x.t);
};
const uniqueTexts_ = els => { const out = []; for (const e of els) { const t = (e.innerText || e.value || e.getAttribute('aria-label') || e.textContent || '').replace(/\s+/g, ' ').trim(); if (t && !out.includes(t)) out.push(t); } return out; };
const noTextTarget_ = text => {
  const shown = Array.from(document.querySelectorAll(SHOWN_BUTTONS_)).filter(visibleEl_);
  const close = nearest_(text, uniqueTexts_(shown));
  if (close.length) return 'no clickable element with text "' + text + '"; closest: ' + quoteList_(close, 5);
  const plain = shown.filter(e => !chromeEl_(e) && !toolbarEl_(e) && !logoutEl_(e) && e.tagName !== 'A');
  const names = uniqueTexts_(plain.length ? plain : shown);
  return 'no clickable element with text "' + text + '"; ' + (names.length ? 'visible buttons: ' + quoteList_(names, 8) : 'there are no visible buttons');
};
const noLabelTarget_ = label => {
  const fields = Array.from(document.querySelectorAll('input, select, textarea')).filter(e => e.type !== 'hidden' && e.type !== 'submit' && e.type !== 'button' && visibleEl_(e) && !chromeEl_(e));
  const names = [];
  for (const e of fields) {
    const t = ((e.labels && e.labels[0] ? (e.labels[0].innerText || e.labels[0].textContent) : '') || e.getAttribute('aria-label') || e.getAttribute('placeholder') || '').replace(/\*/g, '').replace(/\s+/g, ' ').trim();
    if (t && !names.includes(t)) names.push(t);
  }
  const close = nearest_(label, names);
  const ordered = close.concat(names.filter(n => !close.includes(n)));
  return 'no field with label "' + label + '"; ' + (ordered.length ? 'visible fields: ' + quoteList_(ordered, 8) : 'there are no visible fields');
};
const resolveEl = (sel, label, text) => {
  const out = { el: null, err: '', cands: [], by: '' };
  const nth = (typeof NTH_ === 'number' && NTH_ > 0) ? NTH_ : 0;
  const pick = (list, what) => {
    if (nth > list.length) { out.err = 'nth ' + nth + ' is out of range: ' + what + ' matches ' + list.length; return false; }
    out.el = list[nth - 1]; out.cands = [out.el];
    return true;
  };
  if (sel === SUBMIT_TARGET) {
    const all = Array.from(document.querySelectorAll('button[type="submit"], input[type="submit"], button:not([type])')).filter(e => e.matches('[type=submit]') || e.form);
    if (!all.length) { out.err = 'no submit button found; try {"action":"click","text":"<button text>"} (loupe_inspect lists the buttons)'; return out; }
    const cands = all.filter(e => visibleEl_(e) && !e.matches(':disabled') && !chromeEl_(e) && !menuEl_(e) && !logoutEl_(e));
    if (!cands.length) {
      const shown = Array.from(document.querySelectorAll(SHOWN_BUTTONS_)).filter(e => visibleEl_(e) && !e.matches(':disabled') && !chromeEl_(e) && !toolbarEl_(e) && !menuEl_(e) && !logoutEl_(e) && e.tagName !== 'A');
      const names = uniqueTexts_(shown);
      const off = uniqueTexts_(all.filter(e => visibleEl_(e) && e.matches(':disabled') && !chromeEl_(e) && !menuEl_(e) && !logoutEl_(e)));
      out.err = 'no visible submit button; ' + (names.length ? 'visible buttons: ' + quoteList_(names, 8) : 'there are no visible buttons') + (off.length ? '; disabled submit: ' + quoteList_(off, 3) : '');
      return out;
    }
    if (nth) { pick(cands, 'submit'); return out; }
    out.el = cands[0];
    out.cands = cands;
    out.by = 'submit';
    return out;
  }
  if (sel) {
    let all = [];
    try { all = Array.from(document.querySelectorAll(sel)); }
    catch (e) { out.err = 'selector is not valid CSS: ' + sel + '; to match by text add "text": "..."'; return out; }
    if (all.length) {
      if (!text) {
        if (nth) pick(all, 'selector ' + sel); else out.el = all[0];
        return out;
      }
      const want = normT_(text);
      let m = all.filter(e => elText_(e) === want);
      if (!m.length) m = all.filter(e => elText_(e).includes(want));
      if (!m.length) {
        const seen = uniqueTexts_(all);
        out.err = 'no ' + sel + ' with text "' + text + '"; found: ' + (seen.slice(0, 5).map(t => '"' + t.slice(0, 40) + '"').join(', ') || 'no text') + (seen.length > 5 ? ', ...' : '');
        return out;
      }
      const vm = m.filter(visibleEl_);
      const pool = vm.length ? vm : m;
      if (nth) pick(pool, 'selector ' + sel + ' with text "' + text + '"'); else out.el = pool[0];
      return out;
    }
    if (text) { out.err = 'no ' + sel + ' with text "' + text + '"; found: nothing matches the selector'; return out; }
  }
  if (label) {
    const needle = label.trim().toLowerCase();
    const ordered = [], exact = [];
    const add = (el, isExact) => {
      if (!el) return;
      if (!ordered.includes(el)) ordered.push(el);
      if (isExact && !exact.includes(el)) exact.push(el);
    };
    for (const lb of document.querySelectorAll('label')) {
      const lt = (lb.innerText || lb.textContent || '').replace(/\*/g, '').trim().toLowerCase();
      if (lt === needle || lt.includes(needle)) {
        let target = null;
        const forId = lb.getAttribute('for');
        if (forId) target = document.getElementById(forId);
        if (!target) target = lb.querySelector('input, select, textarea');
        if (!target && lb.parentElement) target = lb.parentElement.querySelector('input, select, textarea');
        add(target, lt === needle);
      }
    }
    for (const el of document.querySelectorAll('input, select, textarea')) {
      const al = (el.getAttribute('aria-label') || '').trim().toLowerCase();
      const ph = (el.getAttribute('placeholder') || '').trim().toLowerCase();
      const nm = (el.getAttribute('name') || '').trim().toLowerCase();
      if (al === needle || ph === needle || nm === needle) add(el, true);
      else if (al.includes(needle) || ph.includes(needle)) add(el, false);
    }
    if (ordered.length) {
      const pool = exact.length ? exact : ordered;
      out.by = 'label';
      if (nth) {
        const vis = pool.filter(visibleEl_);
        pick(vis.length ? vis : pool, 'label "' + label + '"');
        return out;
      }
      out.el = pool[0];
      out.cands = pool.filter(visibleEl_);
      return out;
    }
  }
  if (text) {
    const needle = normT_(text);
    const textOf = el => normT_(el.innerText || el.value || el.getAttribute('aria-label'));
    const shown = Array.from(document.querySelectorAll('button, a, input[type="submit"], input[type="button"], [role="button"]')).filter(el => { const r = el.getBoundingClientRect(); return r.width || r.height; });
    const broad = Array.from(document.querySelectorAll(BROAD_TEXT_)).filter(el => { const r = el.getBoundingClientRect(); return r.width || r.height; });
    const broadText = el => normT_(el.innerText || el.textContent);
    for (const tier of [shown.filter(el => textOf(el) === needle), shown.filter(el => textOf(el).includes(needle)),
                        broad.filter(el => broadText(el) === needle), broad.filter(el => broadText(el).includes(needle))]) {
      const c = innermost_(tier);
      if (c.length) {
        out.by = 'text';
        if (nth) { pick(c, 'text "' + text + '"'); return out; }
        out.el = c[0]; out.cands = c;
        return out;
      }
    }
  }
  if (!out.err && !sel) {
    if (text) out.err = noTextTarget_(text);
    else if (label) out.err = noLabelTarget_(label);
  }
  return out;
};
const findEl = (sel, label, text) => resolveEl(sel, label, text).el;
`

// locateJS is locateElementJS for a step that names the nth match (nth 0: the first, or the only one).
func locateJS(nth int) string {
	return fmt.Sprintf("const NTH_ = %d;\n", nth) + locateElementJS
}

// pageProblemsJS defines scopeText_ (the visible text of the elements a selector names, or of the whole page) and
// pageProblems_(), what the page says is wrong right now, for the failure text of text assertions: the field the
// browser's own validation stopped on (only when it has the focus, so a pristine form says nothing) and up to 3
// messages the app drew (aria-invalid fields, messages beside a field, [role=alert]). It needs locateElementJS.
const pageProblemsJS = `
const scopeText_ = sel => {
  if (!sel) return { txt: (document.body && document.body.innerText) || '' };
  let els = [];
  try { els = Array.from(document.querySelectorAll(sel)); } catch (e) { return { err: 'selector is not valid CSS: ' + sel }; }
  if (!els.length) return { err: 'selector matches nothing: ' + sel };
  return { txt: els.filter(e => e.getClientRects().length).map(e => e.innerText || '').join('\n') };
};
const pageProblems_ = () => {
  const clean = s => (s || '').replace(/\s+/g, ' ').trim().slice(0, 90);
  const name = e => clean((e.labels && e.labels[0] ? (e.labels[0].innerText || e.labels[0].textContent) : e.getAttribute('aria-label') || e.name || e.id || '').replace(/\*/g, ''));
  const shown = e => e.type !== 'hidden' && e.getClientRects().length > 0;
  let out = '';
  const a = document.activeElement;
  if (a && a.matches && a.matches('input, select, textarea') && shown(a) && a.matches(':invalid') && a.validationMessage) {
    out += '; browser validation stopped the submit at "' + name(a) + '": ' + clean(a.validationMessage);
  }
  const errs = [];
  const add = s => { s = clean(s); if (s && !errs.includes(s) && errs.length < 3) errs.push(s); };
  const NEAR = '[data-validation-error], .fi-fo-field-wrp-error-message, .invalid-feedback, .field-error, .error-message, .help-block, [class*="error-message"], [class*="validation-error"], p.text-danger-600, p.text-red-600, .text-danger';
  for (const e of document.querySelectorAll('input, select, textarea')) {
    if (errs.length >= 3) break;
    if (!shown(e)) continue;
    if (e.getAttribute('aria-invalid') === 'true') {
      const d = (e.getAttribute('aria-describedby') || e.getAttribute('aria-errormessage') || '').split(/\s+/).map(i => document.getElementById(i)).filter(Boolean).map(x => x.innerText || x.textContent).join(' ');
      if (clean(d)) { add(name(e) + ': ' + d); continue; }
    }
    const box = e.closest('.fi-fo-field-wrp, .form-group, .field, fieldset') || e.parentElement;
    const msg = box && Array.from(box.querySelectorAll(NEAR)).find(x => x.getClientRects().length && clean(x.innerText || x.textContent));
    if (msg) add(name(e) + ': ' + (msg.innerText || msg.textContent));
  }
  for (const al of document.querySelectorAll('[role=alert]')) if (al.getClientRects().length) add(al.innerText || al.textContent);
  return out + (errs.length ? '; page errors: ' + errs.map(m => '"' + m + '"').join(', ') : '');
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

	unique := newUniqueValue()
	for i, st := range spec.Steps {
		t0 := time.Now()
		st.Value = strings.ReplaceAll(st.Value, uniqueToken, unique)
		st.Text = strings.ReplaceAll(st.Text, uniqueToken, unique)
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
		var targetErr error
		if stepHasTarget(st) {
			res.Note, targetErr = checkStepTarget(ctx, cl, st, spec.strict)
		}
		dispatch := st.Action
		if targetErr != nil {
			dispatch = ""
		}
		switch dispatch {
		case "":
			err = targetErr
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
				sel = submitTarget
			}
			var pt point
			pt, err = elementPointNth(ctx, cl, sel, st.Label, st.Text, st.Position, st.Nth)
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
			})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), jsStr(st.Value), jsStr(st.Value)))
			if err == nil {
				settleInput(ctx, cl, st, inflightCount, netIntercept)
			}

		case "select":
			var kind, why string
			if kind, why, err = selectKind(ctx, cl, st); err == nil && kind == "listbox" {
				err = selectListbox(ctx, cl, st)
				if err == nil {
					time.Sleep(40 * time.Millisecond)
					settle()
				}
				break
			}
			if err == nil && kind == "other" {
				err = fmt.Errorf("select target is not a <select> or a listbox: %s", why)
				break
			}
			if err != nil {
				break
			}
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
			})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), jsStr(st.Value)))
			if err == nil {
				settleInput(ctx, cl, st, inflightCount, netIntercept)
			}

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
			})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), want))
			if err == nil {
				settleInput(ctx, cl, st, inflightCount, netIntercept)
			}

		case "drag":
			from, pErr := elementPointNth(ctx, cl, st.Selector, st.Label, st.Text, "", st.Nth)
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
				pt, err = elementPointNth(ctx, cl, st.Selector, st.Label, st.Text, "", st.Nth)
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
				})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st))))
			}
			if err == nil {
				_, err = cl.Call(ctx, "Input.insertText", map[string]any{"text": st.Value})
			}
			if err == nil {
				settleInput(ctx, cl, st, inflightCount, netIntercept)
			}

		case "press":
			if st.Selector != "" || st.Label != "" || st.Text != "" {
				err = evalStepJS(ctx, cl, fmt.Sprintf(`(()=>{%s;const el=findEl(%s,%s,%s);if(!el)return 'key target unavailable';el.focus();return document.activeElement===el?'':'key target not focused'})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text)))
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
				let v;
				try { v = await (%s); } catch (e) { return 'assert_eval threw ' + String(e).slice(0, 120) + ': ' + %s; }
				if (v) return '';
				let shown;
				try { shown = JSON.stringify(v); } catch (_) { shown = String(v); }
				return 'assert_eval failed: ' + %s + ' -> ' + String(shown === undefined ? 'undefined' : shown).slice(0, 120);
			})()`, st.Value, jsStr(st.Value), jsStr(st.Value)))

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
                %s
                const action=%s;
                const e=(action==='assert_order'||action==='assert_inside')?document.querySelector(%s):findEl(%s,%s,%s);
                if(!e)return 'assertion target missing: '+%s;
                const order=%s;
                if(action==='assert_order'){
                    const sels=JSON.parse(order),nodes=sels.map(s=>document.querySelector(s));
                    if(nodes.every((n,i)=>n && n.parentElement===e && (!i || (nodes[i-1].compareDocumentPosition(n)&4))))return '';
                    const label=(s,n)=>!n?s+' (missing)':n.parentElement!==e?s+' (not a direct child)':s;
                    const present=sels.map((s,i)=>({s,n:nodes[i]})).filter(x=>x.n);
                    present.sort((a,b)=>a.n.compareDocumentPosition(b.n)&4?-1:1);
                    const actual=present.map(x=>label(x.s,x.n)).concat(sels.filter((s,i)=>!nodes[i]).map(s=>label(s,null)));
                    return ('unexpected item order: expected '+sels.join(', ')+'; got '+actual.join(', ')).slice(0,300);
                }
                if(action==='assert_inside'){
                    const box=document.querySelector(%s);
                    if(!box)return 'container not found: '+%s;
                    return box.contains(e)?'':'unexpected drop location: expected inside '+%s+', got inside '+(e.parentElement?describeEl_(e.parentElement):'nothing');
                }
                const required=e.required===true || e.getAttribute('aria-required')==='true';
                const dis=e.matches(':disabled,[aria-disabled=true]');
                const exp=e.getAttribute('aria-expanded');
                const states={
                    assert_required:[required,'required',required?'required':'optional'],
                    assert_optional:[!required,'optional',required?'required':'optional'],
                    assert_checked:[e.checked===true,'checked',e.checked===true?'checked':e.checked===false?'unchecked':'not a checkbox'],
                    assert_unchecked:[e.checked===false,'unchecked',e.checked===true?'checked':e.checked===false?'unchecked':'not a checkbox'],
                    assert_enabled:[!dis,'enabled',dis?'disabled':'enabled'],
                    assert_disabled:[dis,'disabled',dis?'disabled':'enabled'],
                    assert_open:[e.open===true,'open',e.open===true?'open':e.open===false?'closed':'no open state (not <details> or <dialog>)'],
                    assert_closed:[e.open===false,'closed',e.open===true?'open':e.open===false?'closed':'no open state (not <details> or <dialog>)'],
                    assert_expanded:[exp==='true','expanded',exp==='true'?'expanded':exp==='false'?'collapsed':'no aria-expanded'],
                    assert_collapsed:[exp==='false','collapsed',exp==='true'?'expanded':exp==='false'?'collapsed':'no aria-expanded'],
                    assert_selected:[e.getAttribute('aria-selected')==='true','selected',e.getAttribute('aria-selected')==='true'?'selected':'not selected']
                };
                const st=states[action];
                return st[0]?'':'expected '+st[1]+', got '+st[2]
            })()`, locateJS(st.Nth), jsStr(st.Action), jsStr(st.Selector), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), jsStr(st.Value), jsStr(st.ToSelector), jsStr(st.ToSelector), jsStr(st.ToSelector)))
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
			})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), wantValid, wantValid))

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
				%s
				%s
				const needle = foldText_(%s), sel = %s;
				const deadline = Date.now() + 4000;
				const check = () => {
					const sc = scopeText_(sel);
					if (!sc.err && foldText_(sc.txt).includes(needle)) return resolve('');
					if (Date.now() > deadline) return resolve((sc.err ? sc.err + '; ' : '') + 'timed out waiting for text: ' + %s + (sel ? ' in ' + sel : '') + pageProblems_());
					setTimeout(check, 35);
				};
				check();
			})`, locateJS(0), pageProblemsJS, jsStr(st.Value), jsStr(st.Selector), jsStr(st.Value)))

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
				%s
				%s
				const sel = %s, sc = scopeText_(sel);
				if (sc.err) return sc.err;
				return foldText_(sc.txt).includes(foldText_(%s)) ? '' : ('text ' + JSON.stringify(%s) + ' not found' + (sel ? ' in ' + sel : '') + pageProblems_());
			})()`, locateJS(0), pageProblemsJS, jsStr(st.Selector), jsStr(st.Value), jsStr(st.Value)))

		case "assert_no_text":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				%s
				%s
				const sel = %s, sc = scopeText_(sel);
				if (sc.err) return sc.err;
				return !foldText_(sc.txt).includes(foldText_(%s)) ? '' : ('unexpected text still present: ' + %s + (sel ? ' in ' + sel : ''));
			})()`, locateJS(0), pageProblemsJS, jsStr(st.Selector), jsStr(st.Value), jsStr(st.Value)))

		case "assert_count":
			err = evalStepJS(ctx, cl, assertCountJS(st))

		case "assert_visible", "assert_hidden":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				%s
				const el = findEl(%s, %s, %s);
				const shown = !!el && el.getClientRects().length > 0 && getComputedStyle(el).visibility !== 'hidden';
				if (%t) return shown ? '' : ((el ? 'expected visible, but it is hidden: ' : 'expected visible, but nothing matches: ') + %s);
				return shown ? 'expected hidden, but it is visible: ' + %s : '';
			})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), st.Action == "assert_visible", jsStr(stepTargetSummary(st)), jsStr(stepTargetSummary(st))))

		case "read":
			res.Output, err = readStep(ctx, cl, st)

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
			})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(stepTargetSummary(st)), jsStr(st.Value)))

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
