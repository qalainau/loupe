package generate

import "github.com/qalainau/loupe/internal/manifest"

func generateActionSuccess(p *Page, key string, a manifest.FormAction, include bool, add func(string, []Move)) {
	v := a.Success
	if v == nil {
		return
	}
	if !include {
		p.skip(a.Name, "success requires --include-action-success")
		return
	}
	if !a.Modal && a.ConfirmSelector == "" {
		a.ConfirmSelector = a.Selector
	}
	if a.ConfirmSelector == "" {
		p.skip(a.Name, "success has no confirm_selector")
		return
	}
	if v.Flash != nil && v.FlashSelector == "" {
		p.skip(a.Name, "success has no flash_selector")
		return
	}
	var steps []Move
	if a.Modal {
		steps = append(steps, Move{"click", key, ""}, Move{"wait_visible", key + ".dialog", ""})
	} else if v.ClosesDialog != nil {
		p.skip(a.Name, "dialog expectation requires a modal")
		return
	}
	steps = append(steps, outcomeMarkers(p, v, a.FormSelector, true)...)

	if v.ClosesDialog == nil && v.Reloads == nil && v.Flash == nil && v.SendsRequest == nil && v.KeepsFormValues == nil {
		p.skip(a.Name, "success has no observable expectation")
		return
	}
	submit := key + ".confirm"
	p.Targets[submit] = Target{Selector: a.ConfirmSelector, Label: a.Label, Allowed: []string{"click"}, sideEffects: v.SideEffects == nil || *v.SideEffects}
	steps = append(steps, Move{"click", submit, ""})
	dialog := p.Targets[key+".dialog"].Selector
	steps = append(steps, outcomeAssertions(p, v, dialog, a.FormSelector)...)

	add(key+"-success", steps)
}

func outcomeMarkers(p *Page, v *manifest.ActionOutcome, form string, remember bool) []Move {
	var out []Move
	if remember && v.KeepsFormValues != nil {
		out = append(out, observedMove(p, manifest.Step{Action: "remember_form_values", Selector: form}))
	}
	if v.Flash != nil && *v.Flash {
		out = append(out, observedMove(p, manifest.Step{Action: "wait_hidden", Selector: v.FlashSelector}))
	}
	if v.Reloads != nil {
		out = append(out, observedMove(p, manifest.Step{Action: "mark_document"}))
	}
	if v.SendsRequest != nil {
		out = append(out, observedMove(p, manifest.Step{Action: "mark_requests", Request: v.Request}))
	}
	return out
}

func outcomeAssertions(p *Page, v *manifest.ActionOutcome, dialog, form string) []Move {
	var steps []Move
	check := func(want *bool, yes, no, selector string) {
		if want == nil {
			return
		}
		action := no
		if *want {
			action = yes
		}
		steps = append(steps, observedMove(p, manifest.Step{Action: action, Selector: selector}))
	}
	check(v.ClosesDialog, "wait_hidden", "wait_visible", dialog)
	check(v.Reloads, "assert_reloaded", "assert_same_document", "")
	check(v.SendsRequest, "assert_request", "assert_no_request", "")
	check(v.Flash, "wait_visible", "wait_hidden", v.FlashSelector)
	check(v.KeepsFormValues, "assert_form_values", "assert_form_changed", form)
	return steps
}
