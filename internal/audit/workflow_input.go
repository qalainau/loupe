package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// Force a new document, including when the path and fragment have not changed.
func revisit(ctx context.Context, cl *cdp.Client, start, path string) error {
	u, err := url.Parse(start)
	if err != nil {
		return err
	}
	if path != "" {
		v, e := u.Parse(path)
		if e != nil || u.Host != v.Host || u.Scheme != v.Scheme || v.User != nil {
			return fmt.Errorf("revisit requires a same-origin path")
		}
		u = v
	}
	if err := navigate(ctx, cl, "about:blank"); err != nil {
		return err
	}
	if err := navigate(ctx, cl, u.String()); err != nil {
		return err
	}
	return evalStepPromiseJS(ctx, cl, `new Promise(resolve=>document.readyState==='complete'?resolve(''):addEventListener('load',()=>resolve(''),{once:true}))`)
}
func runCleanup(ctx context.Context, cl *cdp.Client, start string, st manifest.Step) error {
	if st.Value != "" {
		if err := revisit(ctx, cl, start, st.Value); err != nil {
			return err
		}
	}
	if g := st.CleanupGuard; g != nil {
		if g.Absent == "" || len(g.Values) == 0 {
			return errors.New("cleanup needs an absence marker and expected values for unconfirmed saves")
		}
		raw, _ := json.Marshal(g.Values)
		var state string
		err := readJS(ctx, cl, fmt.Sprintf(`(async()=>{const end=performance.now()+3000;do{
            const absent=document.querySelector(%s);
            if(absent?.getClientRects().length && getComputedStyle(absent).visibility!=='hidden')return 'absent';
            if(Object.entries(%s).every(([s,v])=>{const el=document.querySelector(s);return el && String(el.value)===v}))return 'match';
            await new Promise(r=>setTimeout(r,50));
        }while(performance.now()<end);return 'unknown'})()`, jsStr(g.Absent), raw), &state)
		if err != nil {
			return fmt.Errorf("inspect possibly saved record before cleanup: %w", err)
		}
		if state == "absent" {
			return nil
		}
		if state != "match" {
			return errors.New("save unconfirmed and record ownership unverified; check the test record manually")
		}
	}
	p, err := elementCenter(ctx, cl, st.Selector, "", "")
	if err != nil {
		return err
	}
	if err := dispatchClick(ctx, cl, p, "click"); err != nil {
		return err
	}
	if st.ToSelector != "" {
		return evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve=>{const until=Date.now()+4000;function poll(){if(document.querySelector(%s)?.getClientRects().length)return resolve('');if(Date.now()>until)return resolve('cleanup result missing');setTimeout(poll,30)}poll()})`, jsStr(st.ToSelector)))
	}
	waitStable(ctx, cl, 80, 2000)
	return nil
}

type outputSample struct {
	value     string
	selectors []string
	inputs    string
}
type outputObservations struct {
	outputs map[string]outputSample
	edited  map[string]bool
}

func inputState(ctx context.Context, cl *cdp.Client, selectors []string) (string, error) {
	raw, err := json.Marshal(selectors)
	if err != nil {
		return "", err
	}
	var state string
	err = readJS(ctx, cl, fmt.Sprintf(`JSON.stringify((%s || []).map(s=>{const e=document.querySelector(s);if(!e)throw Error('comparison input missing');return e.matches('[type=checkbox],[type=radio]')?e.checked:e.multiple?Array.from(e.selectedOptions,o=>o.value):e.value}))`, raw), &state)
	return state, err
}

var errWorkflowPrecondition = errors.New("persistence precondition unmet: existing test data or no change to verify")

func workflowInput(ctx context.Context, cl *cdp.Client, st manifest.Step, obs *outputObservations) error {
	if st.Action == "require_new_values" {
		var fields map[string]string
		if err := json.Unmarshal([]byte(st.Value), &fields); err != nil || len(fields) == 0 {
			return errors.New("require_new_values needs expected values by selector")
		}
		raw, _ := json.Marshal(fields)
		var changed bool
		err := readJS(ctx, cl, fmt.Sprintf(`Object.entries(%s).map(([s,v])=>{const e=document.querySelector(s);if(!e)throw Error('missing preflight field');return String(e.value)!==v}).some(Boolean)`, raw), &changed)
		if err != nil {
			return err
		}
		if !changed {
			return errWorkflowPrecondition
		}
		return nil
	}
	if st.Selector == "" {
		return fmt.Errorf("%s requires selector", st.Action)
	}
	el := "const e=document.querySelector(" + jsStr(st.Selector) + ");"
	switch st.Action {
	case "require_visible":
		waitStable(ctx, cl, 80, 2000)
		var visible bool
		if err := readJS(ctx, cl, "(()=>{"+el+"return !!e?.getClientRects().length && getComputedStyle(e).visibility!=='hidden'})()", &visible); err != nil {
			return err
		}
		if !visible {
			return errWorkflowPrecondition
		}
		return nil
	case "wait_output":
		return evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve=>{const until=Date.now()+4000;function check(){%s if(e && String(e.value??e.innerText??e.textContent)===%s)return resolve('');if(Date.now()>until)return resolve('expected output did not appear');setTimeout(check,25)}check()})`, el, jsStr(st.Value)))
	case "assert_focus":
		return evalStepJS(ctx, cl, "(()=>{"+el+"return e && document.activeElement===e?'':'unexpected focused element'})()")
	case "remember_output", "assert_same_output", "assert_output":
		var v string
		if err := readJS(ctx, cl, "(()=>{"+el+"if(!e)throw Error('output missing'); return String(e.value??e.innerText??e.textContent)})()", &v); err != nil {
			return err
		}
		if st.Action == "remember_output" {
			sels := slices.Sorted(maps.Keys(obs.edited))
			state, e := inputState(ctx, cl, sels)
			if e != nil {
				return e
			}
			obs.outputs[st.Selector] = outputSample{v, sels, state}
			return nil
		}
		want := st.Value
		if st.Action == "assert_same_output" {
			ref, ok := obs.outputs[st.Selector]
			if !ok {
				return fmt.Errorf("missing remember_output")
			}
			state, err := inputState(ctx, cl, ref.selectors)
			if err != nil {
				return err
			}
			if state != ref.inputs {
				return fmt.Errorf("comparison inputs differ between visits")
			}
			want = ref.value
		}
		if st.Action == "assert_output" && st.DurationMs > 0 {
			return evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve=>{const until=performance.now()+%d;function poll(){%s if(!e)return resolve('output missing during observation');const got=String(e.value??e.innerText??e.textContent);if(got!==%s)return resolve('output mismatch: expected '+JSON.stringify(%s)+', got '+JSON.stringify(got));if(performance.now()>=until)return resolve('');setTimeout(poll,16)}poll()})`, st.DurationMs, el, jsStr(want), jsStr(want)))
		}
		if v != want {
			return fmt.Errorf("output mismatch: expected %q, got %q", want, v)
		}
		return nil
	}
	if err := evalStepJS(ctx, cl, "(()=>{"+el+"if(!e || !e.getClientRects().length || e.disabled || e.readOnly)return 'input unavailable'; e.focus(); return document.activeElement===e?'':'focus failed'})()"); err != nil {
		return err
	}
	switch st.Action {
	case "select_all":
		return evalStepJS(ctx, cl, "(()=>{"+el+"e.select(); return ''})()")
	case "paste":
		return pasteText(ctx, cl, st)
	case "ime_commit":
		if st.Value == "" {
			return fmt.Errorf("ime_commit needs text")
		}
		var doc float64
		if err := readJS(ctx, cl, "performance.timeOrigin", &doc); err != nil {
			return err
		}
		if err := evalStepJS(ctx, cl, `(()=>{window.__loupeSubmitted=false;window.__loupeCompositionEnded=false;window.addEventListener('submit',window.__loupeSubmitListener=()=>{window.__loupeSubmitted=true},true);document.addEventListener('compositionend',window.__loupeCompositionListener=()=>{window.__loupeCompositionEnded=true},true);return ''})()`); err != nil {
			return err
		}
		defer evalStepJS(ctx, cl, `window.removeEventListener('submit',window.__loupeSubmitListener,true);document.removeEventListener('compositionend',window.__loupeCompositionListener,true);delete window.__loupeSubmitListener; delete window.__loupeSubmitted; delete window.__loupeCompositionListener; delete window.__loupeCompositionEnded;''`)
		end := len(utf16.Encode([]rune(st.Value)))
		if _, err := cl.Call(ctx, "Input.imeSetComposition", map[string]any{"text": st.Value, "selectionStart": end, "selectionEnd": end}); err != nil {
			return err
		}
		// During IME confirmation Chrome exposes Enter with legacy keyCode 229.
		key := map[string]any{"type": "rawKeyDown", "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 229}
		if _, err := cl.Call(ctx, "Input.dispatchKeyEvent", key); err != nil {
			return err
		}
		// insertText commits the open composition. If Chrome already ended it (a focus change in another tab of the same
		// browser can commit a composition), the text is in the field and a second insert would type it twice.
		var ended bool
		if err := readJS(ctx, cl, "window.__loupeCompositionEnded===true", &ended); err != nil {
			return err
		}
		if !ended {
			if _, err := cl.Call(ctx, "Input.insertText", map[string]string{"text": st.Value}); err != nil {
				return err
			}
		}
		key["type"] = "keyUp"
		if _, err := cl.Call(ctx, "Input.dispatchKeyEvent", key); err != nil {
			return err
		}
		if err := observeFor(ctx, 60*time.Millisecond); err != nil {
			return err
		}
		return evalStepJS(ctx, cl, fmt.Sprintf("performance.timeOrigin===%.17g && window.__loupeSubmitted===false ? '' : 'form submitted or navigated during IME confirmation'", doc))
	}
	return fmt.Errorf("unknown input action %q", st.Action)
}

// Chrome's editing command delivers a trusted paste event with clipboardData and
// uses the current selection. Serialize users of the headless browser clipboard.
var pasteMu sync.Mutex

func pasteText(ctx context.Context, cl *cdp.Client, st manifest.Step) error {
	pasteMu.Lock()
	defer pasteMu.Unlock()
	setup := fmt.Sprintf(`(()=>{const e=document.querySelector(%s);
 window.__loupePaste=false;
 window.__loupeOnPaste=event=>{window.__loupePaste=event.isTrusted && event.target===e && event.clipboardData.getData('text/plain')===%s};
 window.addEventListener('paste',window.__loupeOnPaste,true);
 const copy=event=>{event.clipboardData.setData('text/plain',%s);event.preventDefault()};
 document.addEventListener('copy',copy,true);
 try{return document.execCommand('copy')?'':'copy unavailable'}finally{document.removeEventListener('copy',copy,true)}})()`, jsStr(st.Selector), jsStr(st.Value), jsStr(st.Value))
	defer evalStepJS(ctx, cl, "window.removeEventListener('paste',window.__loupeOnPaste,true);delete window.__loupeOnPaste;delete window.__loupePaste;''")
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": setup, "userGesture": true, "returnByValue": true})
	if err != nil {
		return err
	}
	if err = parseStepEvalError(raw); err != nil {
		return err
	}
	if _, err = cl.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "rawKeyDown", "key": "v", "code": "KeyV", "modifiers": 2, "commands": []string{"Paste"}}); err != nil {
		return err
	}
	if _, err = cl.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "v", "code": "KeyV", "modifiers": 2}); err != nil {
		return err
	}
	return evalStepJS(ctx, cl, "window.__loupePaste===true?'':'trusted paste did not reach selected control'")
}
