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

// waitStableJS waits until document is complete, fonts are ready, DOM mutations settle for quietMs,
// and two animation frames complete (capped at maxWaitMs). Eliminates blind fixed sleeps.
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
	Action   string `json:"action"`
	Selector string `json:"selector,omitempty"`
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	SnapPath string `json:"snap_path,omitempty"`
}

func runSteps(ctx context.Context, cl *cdp.Client, steps []manifest.Step, snapFn func(name string) (string, error)) ([]StepResult, []string) {
	var results []StepResult
	var failures []string

	for i, st := range steps {
		res := StepResult{Action: st.Action, Selector: st.Selector, OK: true}
		var err error

		switch st.Action {
		case "click":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const el = document.querySelector(%s);
				if (!el) return 'selector not found: ' + %s;
				el.scrollIntoView({ block: 'center' });
				el.click();
				return '';
			})()`, jsStr(st.Selector), jsStr(st.Selector)))
			if err == nil {
				waitStable(ctx, cl, 45, 1500)
			}

		case "fill":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const el = document.querySelector(%s);
				if (!el) return 'selector not found: ' + %s;
				const proto = el.tagName === 'TEXTAREA' ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
				const desc = Object.getOwnPropertyDescriptor(proto, 'value');
				if (desc && desc.set) desc.set.call(el, %s);
				else el.value = %s;
				el.dispatchEvent(new Event('input', { bubbles: true }));
				el.dispatchEvent(new Event('change', { bubbles: true }));
				return '';
			})()`, jsStr(st.Selector), jsStr(st.Selector), jsStr(st.Value), jsStr(st.Value)))

		case "select":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const el = document.querySelector(%s);
				if (!el) return 'selector not found: ' + %s;
				el.value = %s;
				el.dispatchEvent(new Event('change', { bubbles: true }));
				return '';
			})()`, jsStr(st.Selector), jsStr(st.Selector), jsStr(st.Value)))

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
				const deadline = Date.now() + 3000;
				const check = () => {
					const txt = (document.body && document.body.innerText) || '';
					if (txt.includes(needle)) return resolve('');
					if (Date.now() > deadline) return resolve('timed out waiting for text: ' + needle);
					setTimeout(check, 40);
				};
				check();
			})`, jsStr(st.Value)))

		case "wait_selector":
			err = evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve => {
				const sel = %s;
				const deadline = Date.now() + 3000;
				const check = () => {
					if (document.querySelector(sel)) return resolve('');
					if (Date.now() > deadline) return resolve('timed out waiting for selector: ' + sel);
					setTimeout(check, 40);
				};
				check();
			})`, jsStr(st.Selector)))

		case "assert_text":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				const txt = (document.body && document.body.innerText) || '';
				return txt.includes(%s) ? '' : ('expected text not found: ' + %s);
			})()`, jsStr(st.Value), jsStr(st.Value)))

		case "assert_selector":
			err = evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
				return document.querySelector(%s) ? '' : ('expected selector not found: ' + %s);
			})()`, jsStr(st.Selector), jsStr(st.Selector)))

		case "assert_no_overflow":
			err = evalStepJS(ctx, cl, `(() => {
				const sw = document.documentElement.scrollWidth;
				const cw = document.documentElement.clientWidth;
				return sw <= cw + 2 ? '' : ('horizontal overflow: ' + sw + 'px > ' + cw + 'px');
			})()`)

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

		if err != nil {
			res.OK = false
			res.Error = err.Error()
			failures = append(failures, fmt.Sprintf("step[%d] %s: %s", i, st.Action, err.Error()))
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
