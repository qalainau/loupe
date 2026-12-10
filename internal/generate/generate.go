// Package generate turns observed form controls into replayable interaction scenarios.
package generate

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

type Target struct {
	sideEffects bool
	Rules       []string                 `json:"server_rules,omitempty"`
	Steps       map[string]manifest.Step `json:"-"`
	Observed    string                   `json:"observed,omitempty"`
	Label       string                   `json:"label,omitempty"`
	Selector    string                   `json:"selector"`
	Allowed     []string                 `json:"allowed"`
	Sample      string                   `json:"sample,omitempty"`
	Attributes  map[string]string        `json:"attributes,omitempty"`
}
type Page struct {
	RecordEvidence  []string                                  `json:"record_evidence,omitempty"`
	FieldConditions map[string]map[string]manifest.Conditions `json:"field_conditions,omitempty"`
	Paths           map[string][]manifest.Step                `json:"paths,omitempty"`
	Unsupported     []manifest.Unsupported                    `json:"unsupported,omitempty"`
	Actions         []manifest.FormAction                     `json:"actions,omitempty"`
	FormRules       map[string][]string                       `json:"declared_form_rules,omitempty"`
	Name            string                                    `json:"name"`
	Path            string                                    `json:"path"`
	Targets         map[string]Target                         `json:"targets"`
	Notes           []string                                  `json:"notes,omitempty"`
}

func (p *Page) skip(field, reason string) {
	for _, skip := range p.Unsupported {
		if skip.Field == field && skip.Reason == reason {
			return
		}
	}
	p.Unsupported = append(p.Unsupported, manifest.Unsupported{Field: field, Reason: reason})
	p.Notes = append(p.Notes, field+": "+reason)
}

type Move struct {
	Action string `json:"action"`
	Target string `json:"target"`
	Value  string `json:"value,omitempty"`
}
type Scenario struct {
	Name  string `json:"name"`
	Route string `json:"route"`
	Steps []Move `json:"steps"`
}
type Context struct {
	RecordSchema  any               `json:"record_checks_schema,omitempty"`
	SkippedRoutes []string          `json:"skipped_routes,omitempty"`
	Sources       map[string]string `json:"sources,omitempty"`
	Instructions  string            `json:"instructions"`
	Intent        string            `json:"intent,omitempty"`
	Pages         []Page            `json:"pages"`
	Rules         []Scenario        `json:"rule_scenarios"`
}
type Route struct {
	SideEffects bool                   `yaml:"side_effects,omitempty"`
	Unsupported []manifest.Unsupported `yaml:"unsupported,omitempty"`
	Name        string                 `yaml:"name"`
	Path        string                 `yaml:"path"`
	Steps       []manifest.Step        `yaml:"steps"`
}
type Config struct {
	UnsupportedPages map[string][]manifest.Unsupported `yaml:"unsupported_pages,omitempty"`
	URL              string                            `yaml:"url"`
	Dark             bool                              `yaml:"dark"`
	Mobile           bool                              `yaml:"mobile"`
	Routes           []Route                           `yaml:"routes"`
}

const instructions = `Design additional functional UI tests for this form and the user's intent. Return a JSON object {"scenarios":[{"name":"short-ascii-slug","route":"page name","steps":[{"target":"exact target key","action":"one of its allowed actions","value":"synthetic input if needed"}]}]}. Use only listed routes and targets. Read the labels, constraints, step order and existing rule_scenarios. Exercise plausible user journeys such as changing a prior answer, retrying after a boundary error, or opening and cancelling a modal midway. Include an observable assertion after each meaningful transition. Each scenario starts on a fresh visit. For independent inputs and an observed output, use remember_output, revisit, repeat the edits in a different order and assert_same_output when the supplied specification supports equivalence. Do not duplicate existing scenarios. Use only fictional data. Do not submit a form or confirm an action.`

func Build(routes []manifest.Route, intent string) Context {
	return BuildWithActionSuccess(routes, intent, false)
}

func BuildWithActionSuccess(routes []manifest.Route, intent string, includeSuccess bool) Context {
	ctx := Context{Instructions: instructions, Intent: intent}
	if includeSuccess {
		ctx.RecordSchema = recordShape(reflect.TypeOf(manifest.RecordChecks{}))
		ctx.Instructions = strings.TrimSuffix(ctx.Instructions, " Do not submit a form or confirm an action.")
		ctx.Instructions += " With --include-action-success you may additionally return record_plans: [{name,route,evidence:[literal snippets from this page record_evidence or supplied source],checks:{...}}]. Use record_checks_schema. Infer stable row identity, cancellation semantics, equivalent commands, server rejection and correction, stale autosave, upload replacement or cancellation only with evidence. Use distinct equivalent fixtures, explicit persisted observables, same-origin paths and synthetic values. Record operations support click, right_click, press, fill, select, scroll and visibility waits. Leave unsupported contracts out."
	}
	for _, r := range routes {
		if len(r.FieldValidation) == 0 && r.Form == nil && len(r.Unsupported) == 0 {
			continue
		}
		p, scenarios := buildPage(r, includeSuccess)
		ctx.Pages = append(ctx.Pages, p)
		ctx.Rules = append(ctx.Rules, scenarios...)
	}
	return ctx
}

func attrSelector(name, value string) string {
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\a ", "\r", "\\d ").Replace(value)
	return "[" + name + "=\"" + escaped + "\"]"
}
func byID(id, selector string) string {
	if selector != "" {
		return selector
	}
	if id == "" {
		return ""
	}
	return attrSelector("id", id)
}

var nonSlug = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func slug(s string) string { return strings.Trim(nonSlug.ReplaceAllString(s, "-"), "-") }
func sample(f manifest.FieldValidation) string {
	a := map[string]string{}
	for k, v := range f.BrowserAttributes {
		a[k] = v
	}
	for _, rule := range f.Rules {
		k, v, ok := strings.Cut(rule, ":")
		if ok && a[k] == "" {
			switch k {
			case "minlength", "maxlength", "min", "max", "step":
				a[k] = v
			}
		}
		switch rule {
		case "email":
			f.Control = "email"
		case "integer", "numeric":
			f.Control = "number"
		}
	}
	lo, _ := strconv.Atoi(a["minlength"])
	hi, err := strconv.Atoi(a["maxlength"])
	if lo > 1024 || err == nil && (hi < lo || hi == 0) {
		return ""
	}
	s := "Example"
	if f.Control == "email" {
		s = "a@b.test"
	}
	if f.Control == "number" {
		if a["min"] != "" {
			return a["min"]
		}
		if a["max"] != "" {
			return alignedMax(a)
		}
		return "1"
	}

	if err == nil && len(s) > hi {
		if f.Control == "email" {
			if hi < 3 {
				return ""
			}
			s = "a@b"
		} else {
			s = s[:hi]
		}
	}
	if len(s) < lo {
		s = strings.Repeat("a", lo-len(s)) + s
	}
	return s
}

// HTML number controls align steps to min (or zero when no explicit base exists).
func alignedMax(a map[string]string) string {
	high, err := strconv.ParseFloat(a["max"], 64)
	if err != nil {
		return ""
	}
	if a["step"] == "any" {
		return a["max"]
	}
	step, err := strconv.ParseFloat(a["step"], 64)
	if err != nil || step <= 0 {
		step = 1
	}
	low, _ := strconv.ParseFloat(a["min"], 64)
	value := low + math.Floor((high-low)/step+1e-10)*step
	return strconv.FormatFloat(value, 'g', 15, 64)
}

func observedMove(p *Page, st manifest.Step) Move {
	raw, _ := json.Marshal(st)
	// Stable IDs let a saved AI plan survive a second discovery with different traversal order.
	id := fmt.Sprintf("observed.%x", sha256.Sum256(raw))[:25]
	label := strings.TrimSpace(st.Action + " " + st.Selector + " " + st.Position + " " + st.ToSelector)
	p.Targets[id] = Target{Label: label, Selector: st.Selector, Observed: st.Value, Allowed: []string{st.Action}, Steps: map[string]manifest.Step{st.Action: st}}
	return Move{Action: st.Action, Target: id, Value: st.Value}
}

func buildPage(r manifest.Route, includeSuccess bool) (Page, []Scenario) {
	r.FieldValidation = slices.Clone(r.FieldValidation)
	if r.FormSchema != nil {
		rules := r.FormSchema.FieldRules()
		for field, extra := range r.FormRules {
			rules[field] = append(rules[field], extra...)
		}
		r.FormRules = rules
	}
	p := Page{FormRules: r.FormRules, Name: r.Name, Path: r.Path, Targets: map[string]Target{}}
	var scenarios []Scenario
	used := map[string]int{}
	add := func(name string, steps []Move) {
		base := slug(r.Name + "-" + name)
		used[base]++
		if used[base] > 1 {
			base += fmt.Sprintf("-%d", used[base])
		}
		scenarios = append(scenarios, Scenario{base, r.Name, append([]Move(nil), steps...)})
	}
	fields := map[string]manifest.FieldValidation{}
	for index, f := range r.FieldValidation {
		binding := strings.TrimSuffix(strings.ReplaceAll(f.Binding, "[", "."), "]")
		binding = strings.ReplaceAll(binding, "]", "")
		f.Rules = append(append([]string(nil), f.Rules...), r.FormRules[binding]...)
		r.FieldValidation[index] = f
		fields[f.Field] = f
		for name, cs := range map[string]manifest.Conditions{"visible_when": f.VisibleWhen, "required_when": f.RequiredWhen, "disabled_when": f.DisabledWhen} {
			if len(cs) == 0 {
				continue
			}
			if p.FieldConditions == nil {
				p.FieldConditions = make(map[string]map[string]manifest.Conditions)
			}
			if p.FieldConditions[f.Field] == nil {
				p.FieldConditions[f.Field] = make(map[string]manifest.Conditions)
			}
			p.FieldConditions[f.Field][name] = cs
		}
		sel := byID(f.ID, f.Selector)
		if !f.Editable || sel == "" || sample(f) == "" {
			p.skip(f.Field, "No automatic text edit for this control")
			continue
		}
		p.Targets[f.Field] = Target{Rules: f.Rules, Label: f.Label, Selector: sel, Sample: sample(f), Attributes: f.BrowserAttributes, Allowed: []string{"fill", "type", "backspace", "assert_value", "assert_valid", "assert_invalid", "wait_visible"}}
	}
	var modals []string
	actions := map[string]manifest.FormAction{}
	form := r.Form
	if form == nil {
		form = &manifest.Form{}
	}
	for _, u := range r.Unsupported {
		p.skip(u.Field, u.Reason)
	}
	p.RecordEvidence = form.RecordEvidence
	p.Paths = form.Paths
	p.Actions = form.Actions
	for _, u := range form.Unsupported {
		p.skip(u.Field, u.Reason)
	}
	if form.Partial {
		p.Notes = append(p.Notes, "Some dynamic components were unavailable")
	}
	for i, a := range form.Actions {
		if !a.Modal {
			generateActionSuccess(&p, fmt.Sprintf("action.%d", i+1), a, includeSuccess, add)
			if a.Success == nil && a.SingleRequest == nil {
				p.skip(a.Name, "action has no declared successful outcome")
			}
			continue
		}
		open := a.Selector
		if open == "" && a.Handler != "" {
			open = attrSelector(`wire\:click`, a.Handler)
		}
		if open == "" {
			continue
		}
		dialog, close := a.Dialog, a.Close
		if dialog == "" {
			dialog = ".fi-modal.fi-modal-open"
			close = dialog + " .fi-modal-close-btn"
		}
		key := fmt.Sprintf("action.%d", i+1)
		p.Targets[key] = Target{Label: a.Label, Selector: open, Allowed: []string{"click", "wait_visible"}}
		p.Targets[key+".dialog"] = Target{Label: a.Label, Selector: dialog, Allowed: []string{"wait_visible", "wait_hidden"}}
		if !a.CloseButton || close == "" {
			p.skip(a.Name, "no cancel control")
			generateActionSuccess(&p, key, a, includeSuccess, add)
			continue
		}
		p.Targets[key+".close"] = Target{Label: "Close " + a.Label, Selector: close, Allowed: []string{"click"}, sideEffects: a.Cancel != nil && a.Cancel.SideEffects != nil && *a.Cancel.SideEffects}
		if a.Cancel != nil && a.Cancel.Flash != nil && a.Cancel.FlashSelector == "" {
			p.skip(a.Name, "cancel has no flash_selector")
			generateActionSuccess(&p, key, a, includeSuccess, add)
			continue
		}
		actions[key] = a
		modals = append(modals, key)
	}
	roundtrip := func(key string) []Move {
		a := actions[key]
		steps := []Move{}
		expected := a.Cancel
		if expected != nil && expected.KeepsFormValues != nil {
			steps = append(steps, observedMove(&p, manifest.Step{Action: "remember_form_values", Selector: a.FormSelector}))
		}
		steps = append(steps, Move{"click", key, ""}, Move{"wait_visible", key + ".dialog", ""})
		if expected != nil {
			steps = append(steps, outcomeMarkers(&p, expected, a.FormSelector, false)...)
		}
		steps = append(steps, Move{"click", key + ".close", ""})
		if expected == nil || expected.ClosesDialog == nil {
			steps = append(steps, Move{"wait_hidden", key + ".dialog", ""})
		}
		if expected != nil {
			steps = append(steps, outcomeAssertions(&p, expected, p.Targets[key+".dialog"].Selector, a.FormSelector)...)
		}
		return steps
	}
	// A prefix brings each field to its actual step before a scenario edits it.
	prefixes := map[string][]Move{}
	for i, w := range form.Wizards {
		key := fmt.Sprintf("wizard.%d", i+1)
		scope := byID(w.ID, "")
		next, prev := w.Next, w.Previous
		if next == "" && scope != "" {
			next = scope + " > .fi-sc-wizard-footer > div:nth-child(3) button"
			prev = scope + " > .fi-sc-wizard-footer > div:first-child button"
		}
		if next == "" || prev == "" || w.Start < 1 || w.Start > len(w.Steps) {
			continue
		}
		p.Targets[key+".next"] = Target{Label: "Next", Selector: next, Allowed: []string{"click"}}
		p.Targets[key+".back"] = Target{Label: "Previous", Selector: prev, Allowed: []string{"click"}}
		active := func(j int) string { return fmt.Sprintf("%s.step.%d", key, j+1) }
		for j, st := range w.Steps {
			for _, f := range st.Fields {
				prefixes[f] = nil
			}
			sel := byID(st.ID, st.Selector)
			if sel != "" {
				p.Targets[active(j)] = Target{Label: st.Label, Selector: sel, Allowed: []string{"wait_visible", "wait_hidden"}}
			}
		}
		var prefix []Move
		for j := w.Start - 1; j < len(w.Steps); j++ {
			st := w.Steps[j]
			if _, ok := p.Targets[active(j)]; !ok {
				break
			}
			prefix = append(prefix, Move{"wait_visible", active(j), ""})
			for _, f := range st.Fields {
				prefixes[f] = append([]Move{}, prefix...)
			}
			if j+1 == len(w.Steps) {
				break
			}
			canAdvance := true
			var filled []Move
			for _, id := range st.Fields {
				if t, ok := p.Targets[id]; ok {
					filled = append(filled, Move{"fill", id, t.Sample})
				} else if fields[id].BrowserAttributes["required"] != "" {
					canAdvance = false
				}
			}
			if !canAdvance {
				p.Notes = append(p.Notes, "Missing required sample for "+st.Label)
				break
			}
			if _, ok := p.Targets[active(j+1)]; !ok {
				break
			}
			if w.Next == "" {
				for _, m := range filled {
					f := fields[m.Target]
					if f.ID == "" || f.BrowserAttributes["required"] == "" {
						continue
					}
					errorKey := key + "." + m.Target + ".error"
					p.Targets[errorKey] = Target{Label: f.Label + " error", Selector: byID(f.ID+"-error", ""), Allowed: []string{"wait_visible", "wait_hidden"}}
					retry := append(append([]Move{}, prefix...), filled...)
					retry = append(retry, Move{"fill", m.Target, ""}, Move{"click", key + ".next", ""}, Move{"wait_visible", errorKey, ""}, Move{"wait_visible", active(j), ""}, Move{"fill", m.Target, m.Value}, Move{"click", key + ".next", ""}, Move{"wait_visible", active(j + 1), ""})
					add(fmt.Sprintf("%s-step-%d-correct-and-retry", key, j+1), retry)
					break
				}
			}
			prefix = append(prefix, filled...)
			prefix = append(prefix, Move{"click", key + ".next", ""}, Move{"wait_visible", active(j + 1), ""})
			back := append([]Move{}, prefix...)
			back = append(back, Move{"click", key + ".back", ""}, Move{"wait_visible", active(j), ""})
			for _, m := range filled {
				back = append(back, Move{"assert_value", m.Target, m.Value})
			}
			back = append(back, Move{"click", key + ".next", ""}, Move{"wait_visible", active(j + 1), ""})
			add(fmt.Sprintf("%s-step-%d-return", key, j+1), back)
		}
	}
	wizardPrefixes := maps.Clone(prefixes)
	if graph := form.Exploration; graph != nil {
		p.Notes = append(p.Notes, graph.Notes...)
		for id, path := range graph.Paths {
			if _, already := prefixes[id]; already {
				continue
			}
			for _, st := range path {
				prefixes[id] = append(prefixes[id], observedMove(&p, st))
			}
		}
		for _, observed := range graph.Scenarios {
			var steps []Move
			for _, st := range observed.Steps {
				steps = append(steps, observedMove(&p, st))
			}
			add(observed.Name, steps)
		}
	}
	for field, path := range form.Paths {
		moves, ok := pathMoves(&p, path)
		if !ok {
			prefixes[field] = nil
			p.skip(field, "unsupported reveal path")
			continue
		}
		// Adapter paths may include a tab inside a wizard. Use the wizard's
		// validated field-filling prefix before the remaining navigation.
		if previous := wizardPrefixes[field]; len(previous) > 0 {
			var tail []Move
			for i, step := range path {
				next := false
				for _, w := range form.Wizards {
					if w.Next != "" && step.Selector == w.Next && step.Action == "click" {
						next = true
						break
					}
				}
				if !next {
					tail = append(tail, moves[i])
				}
			}
			moves = append(append([]Move{}, previous...), tail...)
		}
		if len(moves) > 0 {
			prefixes[field] = moves
		}
	}
	conditionalScenarios(&p, r.FieldValidation, fields, prefixes, add)

	for i, f := range r.FieldValidation {
		t, ok := p.Targets[f.Field]
		if !ok {
			continue
		}
		prefix, inWizard := prefixes[f.Field]
		if inWizard && prefix == nil || !inWizard && f.Visible != nil && !*f.Visible {
			p.skip(f.Field, "No observed path to "+f.Field)
			continue
		}
		marker := t.Sample
		if f.Control == "number" {
			marker = "12"
		}
		base := append([]Move{}, prefix...)
		s := append(base, Move{"wait_visible", f.Field, ""}, Move{"fill", f.Field, ""}, Move{"type", f.Field, marker}, Move{"assert_value", f.Field, marker}, Move{"backspace", f.Field, ""}, Move{"assert_value", f.Field, marker[:len(marker)-1]}, Move{"type", f.Field, marker[len(marker)-1:]}, Move{"assert_value", f.Field, marker})
		add(fmt.Sprintf("edit-%d", i+1), s)
		for _, attr := range []string{"minlength", "maxlength", "min", "max"} {
			pair, ok := boundarySteps(f, attr)
			if ok {
				add(fmt.Sprintf("%s-%d", attr, i+1), append(append([]Move{}, prefix...), pair...))
			}
		}
		if t.Attributes["required"] != "" || f.Control == "email" {
			invalid := ""
			if f.Control == "email" {
				invalid = "invalid"
			}
			s = append(append([]Move{}, prefix...), Move{"fill", f.Field, invalid}, Move{"assert_invalid", f.Field, ""}, Move{"fill", f.Field, t.Sample}, Move{"assert_valid", f.Field, ""})
			add(fmt.Sprintf("correct-%d", i+1), s)
		}
	}
	for _, key := range modals {
		steps := roundtrip(key)
		for _, f := range r.FieldValidation {
			t, ok := p.Targets[f.Field]
			if !ok || f.Visible != nil && !*f.Visible {
				continue
			}
			if pre, found := prefixes[f.Field]; found && (pre == nil || len(pre) > 1) {
				continue
			}
			steps = append([]Move{{"wait_visible", f.Field, ""}, {"fill", f.Field, t.Sample}}, steps...)
			if actions[key].Cancel == nil || actions[key].Cancel.KeepsFormValues == nil || *actions[key].Cancel.KeepsFormValues {
				steps = append(steps, Move{"assert_value", f.Field, t.Sample})
			}
			break
		}
		add(key+"-cancel", steps)
		generateActionSuccess(&p, key, actions[key], includeSuccess, add)
	}
	workflowScenarios(&p, r, form, prefixes, includeSuccess, add)
	return p, scenarios
}

// Exercise one limit at a time. Native typing is essential for length validity and truncation.
func boundarySteps(f manifest.FieldValidation, attr string) ([]Move, bool) {
	n, err := strconv.Atoi(f.BrowserAttributes[attr])
	if err != nil {
		return nil, false
	}
	id := f.Field
	var inside, outside string
	if attr == "minlength" || attr == "maxlength" {
		if n < 1 || n > 1024 || f.Control == "email" || f.Control == "number" {
			return nil, false
		}
		inside = strings.Repeat("a", n)
		if attr == "maxlength" {
			return []Move{{"wait_visible", id, ""}, {"fill", id, ""}, {"type", id, inside + "a"}, {"assert_value", id, inside}, {"assert_valid", id, ""}}, true
		}
		if n == 1 {
			return nil, false
		}
		outside = inside[:n-1]
	} else {
		if f.Control != "number" || n < -100000000 || n > 100000000 {
			return nil, false
		}
		inside = strconv.Itoa(n)
		if attr == "min" {
			outside = strconv.Itoa(n - 1)
		} else {
			outside = strconv.Itoa(n + 1)
			inside = alignedMax(f.BrowserAttributes)
		}
	}
	return []Move{{"wait_visible", id, ""}, {"fill", id, ""}, {"type", id, outside}, {"assert_invalid", id, ""}, {"fill", id, ""}, {"type", id, inside}, {"assert_valid", id, ""}}, true
}

func DecodePlan(raw []byte) ([]Scenario, error) {
	p, err := readPlan(raw)
	if err != nil {
		return nil, err
	}
	if len(p.RecordPlans) > 0 {
		return nil, fmt.Errorf("record plans need the generation context")
	}
	return p.Scenarios, nil
}

func (c Context) Compile(url string, extra []Scenario) (Config, error) {
	cfg := Config{URL: url}
	used := map[string]bool{}
	pages := map[string]Page{}
	for _, p := range c.Pages {
		pages[p.Name] = p
	}
	for _, s := range append(append([]Scenario{}, c.Rules...), extra...) {
		page, ok := pages[s.Route]
		if !ok || s.Name == "" || slug(s.Name) != s.Name || used[s.Name] {
			return cfg, fmt.Errorf("unknown route or invalid/duplicate scenario name %q on %q", s.Name, s.Route)
		}
		used[s.Name] = true
		route := Route{Name: s.Name, Path: page.Path, Unsupported: page.Unsupported}
		observed := false
		for _, m := range s.Steps {
			t, ok := page.Targets[m.Target]
			route.SideEffects = route.SideEffects || t.sideEffects
			allowed := false
			for _, a := range t.Allowed {
				if a == m.Action {
					allowed = true
				}
			}
			if !ok || !allowed {
				return cfg, fmt.Errorf("%s: unsupported action %q on %q", s.Name, m.Action, m.Target)
			}
			step := manifest.Step{Action: m.Action, Selector: t.Selector, Value: m.Value}
			if template, ok := t.Steps[m.Action]; ok {
				if m.Value != template.Value {
					return cfg, fmt.Errorf("%s: observed action expects its catalog value", s.Name)
				}
				step = template
			}
			if step.Action == "backspace" {
				step.Action = "press"
				step.Value = "Backspace"
			}
			observed = observed || strings.HasPrefix(m.Action, "assert_") || strings.HasPrefix(m.Action, "wait_")
			route.Steps = append(route.Steps, step)
		}
		if !observed || len(route.Steps) == 0 {
			return cfg, fmt.Errorf("%s needs an observable expectation", s.Name)
		}
		last := s.Steps[len(s.Steps)-1].Action
		if !strings.HasPrefix(last, "assert_") && !strings.HasPrefix(last, "wait_") {
			return cfg, fmt.Errorf("%s must end with an observable expectation", s.Name)
		}
		cfg.Routes = append(cfg.Routes, route)
	}
	covered := map[string]bool{}
	for _, s := range c.Rules {
		covered[s.Route] = true
	}
	for _, s := range extra {
		covered[s.Route] = true
	}
	for _, p := range c.Pages {
		if covered[p.Name] || len(p.Unsupported) == 0 {
			continue
		}
		if cfg.UnsupportedPages == nil {
			cfg.UnsupportedPages = map[string][]manifest.Unsupported{}
		}
		cfg.UnsupportedPages[p.Name] = p.Unsupported
	}
	if len(cfg.Routes) == 0 {
		return cfg, fmt.Errorf("no executable scenarios discovered; inspect --context for coverage")
	}
	return cfg, nil
}
