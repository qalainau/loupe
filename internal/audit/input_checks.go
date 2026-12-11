package audit

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

//go:embed input_fields.js
var inputFieldsJS string

type inputField struct {
	Index                      int
	Field, Path, Type, Skipped string
	Attributes                 map[string]string
}
type inputPage struct {
	Fields []inputField
	Canvas int
}
type InputCheck struct {
	Field  string `json:"field"`
	Check  string `json:"check"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}
type InputCoverage struct {
	Discovered int          `json:"discovered"`
	Canvas     int          `json:"untested_canvases,omitempty"`
	Checks     []InputCheck `json:"checks"`
}

func checkInputs(ctx context.Context, browser *cdp.Browser, cl *cdp.Client, opts Options, shot *ShotResult, resources map[string]replayResource) {
	if !opts.AutoInputs {
		return
	}
	coverage := &InputCoverage{Checks: []InputCheck{}}
	shot.Inputs = coverage
	add := func(field, check, status, detail string) {
		coverage.Checks = append(coverage.Checks, InputCheck{field, check, status, detail})
		if status == "FAIL" || status == "WARN" {
			if shot.Status == "PASS" || status == "FAIL" {
				shot.Status = status
			}
			shot.Issues = append(shot.Issues, fmt.Sprintf("%s %s: %s", field, check, detail))
		}
	}
	page, err := inputInventory(ctx, cl)
	if err != nil {
		add("page", "inventory", "WARN", err.Error())
		return
	}
	coverage.Discovered = len(page.Fields)
	coverage.Canvas = page.Canvas
	for _, contract := range shot.Spec.FieldValidation {
		if contract.Status == "FAIL" {
			add(contract.Field, "Laravel validation", "FAIL", "unexpected validator result")
		}
		if len(contract.BrowserAttributes) == 0 {
			continue
		}
		matched := false
		for _, field := range page.Fields {
			if field.Path != contract.Field {
				continue
			}
			matched = true
			for _, attr := range []string{"type", "required", "minlength", "maxlength", "min", "max", "step"} {
				expected, ok := contract.BrowserAttributes[attr]
				if !ok {
					continue
				}
				actual := field.Attributes[attr]
				if actual != expected {
					add(field.Field, "Filament "+attr, "FAIL", fmt.Sprintf("expected %q, rendered %q", expected, actual))
				} else {
					add(field.Field, "Filament "+attr, "PASS", "")
				}
			}
		}
		if !matched {
			add(contract.Field, "Filament attributes", "SKIP", "field not visible or not bound in this view")
		}
	}
	var candidates []inputField
	for _, field := range page.Fields {
		reason := field.Skipped
		if reason == "" && len(shot.Spec.Steps) > 0 {
			reason = "configured interaction state"
		}
		if reason == "" && field.Attributes["maxlength"] == "0" {
			reason = "zero-length field"
		}
		if reason == "" && len(candidates) >= 12 {
			reason = "12-field replay limit per view"
		}
		if reason != "" {
			add(field.Field, "edit", "SKIP", reason)
			continue
		}
		candidates = append(candidates, field)
	}
	if len(candidates) == 0 {
		return
	}
	var observed []InputCheck
	notes := &replayNotes{}
	err = withInputReplay(context.WithValue(ctx, replayNotesKey{}, notes), browser, cl, shot.Spec, resources, func(replay *cdp.Client, begin func()) error {
		copy, err := inputInventory(ctx, replay)
		if err != nil {
			return err
		}
		deadline := time.Now().Add(1500 * time.Millisecond)
		for !reflect.DeepEqual(page.Fields, copy.Fields) {
			if time.Now().After(deadline) {
				return fmt.Errorf("offline inventory differs (%d live fields, %d replayed)", len(page.Fields), len(copy.Fields))
			}
			select {
			case <-time.After(75 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
			copy, err = inputInventory(ctx, replay)
			if err != nil {
				return err
			}
		}
		begin()
		for _, field := range candidates {
			if err := prepareProbe(ctx, replay, field.Index); err != nil {
				return err
			}
			for _, test := range fieldTests(field) {
				err := runInputTest(ctx, replay, test)
				result := InputCheck{Field: field.Field, Check: test.name, Status: "PASS"}
				if err != nil {
					result.Status = "FAIL"
					result.Detail = err.Error()
				}
				if err != nil && strings.Contains(err.Error(), "field did not receive focus") {
					// Listed but not focusable in this view (collapsed behind a button on a phone, inert, covered): nothing to type into.
					result.Status = "SKIP"
					result.Detail = "field could not take focus in this view"
					observed = append(observed, result)
					break
				}
				observed = append(observed, result)
				if err != nil && test.name == "edit" {
					break
				}
			}
		}
		return nil
	})
	if d := notes.detail(); d != "" {
		add("page", "offline replay", "NOTE", d)
	}
	if d := notes.typedDetail(); d != "" {
		add("page", "offline replay", "NOTE", d)
	}
	if err != nil {
		// Only an exception the app threw while a field was edited is a finding. Anything else means the offline copy
		// of the page could not be built or driven, which says nothing about the app: the input checks did not run.
		status, detail := "NOTE", "input checks not run: "+err.Error()
		if errors.Is(err, errInputException) {
			status, detail = "FAIL", err.Error()
		}
		for _, r := range observed {
			if r.Status == "FAIL" {
				add(r.Field, r.Check, r.Status, r.Detail)
			}
		}
		add("page", "offline replay", status, detail)
		return
	}
	for _, r := range observed {
		add(r.Field, r.Check, r.Status, r.Detail)
	}
}

func prepareProbe(ctx context.Context, cl *cdp.Client, index int) error {
	// Keep the node reference so a rerender cannot redirect typing to another field.
	return evalStepJS(ctx, cl, fmt.Sprintf(`(() => {
		const fields=Array.from(document.querySelectorAll('input,textarea,select,[contenteditable="true"]')).filter(e=>e.getClientRects().length && getComputedStyle(e).visibility==='visible');
		window.__loupeProbeField=fields[%d];
		return window.__loupeProbeField ? '' : 'field disappeared'
	})()`, index))
}

type inputTest struct {
	name, value, flag string
	reject            bool
}

func fieldTests(f inputField) []inputTest {
	marker := "x"
	if f.Type == "number" {
		marker = "1"
	}
	tests := []inputTest{{name: "edit", value: marker}}
	appendPair := func(name, valid, invalid, flag string) {
		tests = append(tests, inputTest{name: name + " boundary", value: valid, flag: flag}, inputTest{name: name + " outside", value: invalid, flag: flag, reject: true})
	}
	if f.Attributes["required"] == "true" {
		appendPair("required", marker, "", "valueMissing")
	}
	if f.Type == "email" {
		if hi, err := strconv.Atoi(f.Attributes["maxlength"]); err != nil || hi >= 3 {
			appendPair("email", "a@b", "x", "typeMismatch")
		}
	}
	for _, attr := range []string{"minlength", "maxlength", "min", "max"} {
		n, err := strconv.Atoi(f.Attributes[attr])
		if err != nil || n < -100000000 || n > 100000000 {
			continue
		}
		switch attr {
		case "minlength":
			if n > 1 && n <= 1024 {
				appendPair(attr, strings.Repeat(marker, n), strings.Repeat(marker, n-1), "tooShort")
			}
		case "maxlength":
			if n > 0 && n <= 1024 {
				appendPair(attr, strings.Repeat(marker, n), strings.Repeat(marker, n+1), "tooLong")
			}
		case "min":
			if f.Type == "number" {
				appendPair(attr, strconv.Itoa(n), strconv.Itoa(n-1), "rangeUnderflow")
			}
		case "max":
			if f.Type == "number" {
				appendPair(attr, strconv.Itoa(n), strconv.Itoa(n+1), "rangeOverflow")
			}
		}
	}
	return tests
}

func runInputTest(ctx context.Context, cl *cdp.Client, t inputTest) error {
	if err := evalStepJS(ctx, cl, `(() => {const e=window.__loupeProbeField; if(!e?.isConnected)return 'field replaced'; e.focus();e.select();return document.activeElement===e?'':'field did not receive focus'})()`); err != nil {
		return err
	}
	typeText := func(text string) error {
		if text == "" {
			return dispatchKeyCombo(ctx, cl, "Backspace")
		}
		_, err := cl.Call(ctx, "Input.insertText", map[string]any{"text": text})
		return err
	}
	check := func(value, flag string, reject bool) error {
		// Check after input handlers and the next task, including controlled field updates.
		expr := fmt.Sprintf(`new Promise(resolve=>setTimeout(()=>{const e=window.__loupeProbeField,v=%s,flag=%s;
			if(!e?.isConnected || document.activeElement!==e)return resolve('field replaced or lost focus');
			const truncated=flag==='tooLong' && %t && e.maxLength>=0 && e.value===v.slice(0,e.maxLength) && e.value!==v;
			if(truncated)return resolve('');
			if(e.value!==v)return resolve('unexpected field value (expected length '+v.length+', observed '+e.value.length+')');
			if(flag && e.validity[flag]!==%t)return resolve('unexpected validity.'+flag);
			resolve('')},32))`, jsStr(value), jsStr(flag), reject, reject)
		return evalStepPromiseJS(ctx, cl, expr)
	}
	if err := typeText(t.value); err != nil {
		return err
	}
	if err := check(t.value, t.flag, t.reject); err != nil {
		return fmt.Errorf("input: %w", err)
	}
	if t.name != "edit" {
		return nil
	}
	if err := dispatchKeyCombo(ctx, cl, "Backspace"); err != nil {
		return err
	}
	if err := check("", "", false); err != nil {
		return fmt.Errorf("Backspace: %w", err)
	}
	if err := typeText(t.value); err != nil {
		return err
	}
	if err := check(t.value, "", false); err != nil {
		return fmt.Errorf("retype: %w", err)
	}
	return nil
}
