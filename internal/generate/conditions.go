package generate

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

// Only promote navigation operations from an adapter into executable YAML.
func pathMoves(p *Page, path []manifest.Step) ([]Move, bool) {
	var out []Move
	for _, s := range path {
		switch s.Action {
		case "click", "wait_visible", "wait_hidden", "select", "fill", "check", "uncheck":
		default:
			return nil, false
		}
		if s.Selector == "" {
			return nil, false
		}
		out = append(out, observedMove(p, manifest.Step{Action: s.Action, Selector: s.Selector, Value: s.Value}))
	}
	return out, true
}

func matches(c manifest.Condition, v, control string) (bool, bool) {
	switch c.Op {
	case "==":
		return v == c.Value, true
	case "!=":
		return v != c.Value, true
	case "in", "not_in":
		return slices.Contains(c.Values, v) == (c.Op == "in"), true
	case "truthy", "falsy":
		truth := v != ""
		switch control {
		case "number":
			n, _ := strconv.ParseFloat(v, 64)
			truth = n != 0
		case "checkbox", "toggle":
			truth = v == "true"
		}
		return truth == (c.Op == "truthy"), true
	case "<", "<=", ">", ">=":
		a, err := strconv.ParseFloat(v, 64)
		if v == "" {
			a = 0
			err = nil
		}
		b, e := strconv.ParseFloat(c.Value, 64)
		if err != nil || e != nil {
			return false, false
		}
		switch c.Op {
		case "<":
			return a < b, true
		case "<=":
			return a <= b, true
		case ">":
			return a > b, true
		default:
			return a >= b, true
		}
	}
	return false, false
}

func conditionInput(f manifest.FieldValidation, rules manifest.Conditions, negate int) (manifest.Step, bool) {
	sel := byID(f.ID, f.Selector)
	if sel == "" || f.ReadOnly {
		return manifest.Step{}, false
	}
	var candidates []string
	action := "fill"
	switch f.Control {
	case "select":
		action = "select"
		candidates = append(candidates, f.Options...)
	case "checkbox", "toggle":
		candidates = []string{"true", "false"}
	case "text", "email", "number", "textarea", "Textarea", "tel", "url":
		if !f.Editable {
			return manifest.Step{}, false
		}
		for _, c := range rules {
			candidates = append(candidates, c.Value)
			candidates = append(candidates, c.Values...)
			if n, e := strconv.ParseFloat(c.Value, 64); e == nil && !math.IsInf(n, 0) {
				for _, v := range []float64{n - 1, n + 1} {
					candidates = append(candidates, strconv.FormatFloat(v, 'g', -1, 64))
				}
			}
		}
		candidates = append(candidates, sample(f), "", "0", "1", "other")
	default:
		return manifest.Step{}, false
	}
	for _, v := range candidates {
		if f.Control == "number" && v != "" {
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				continue
			}
		}
		good := true
		for i, c := range rules {
			ok, known := matches(c, v, f.Control)
			if !known || ok != (i != negate) {
				good = false
				break
			}
		}
		if good {
			step := manifest.Step{Selector: sel, Action: action, Value: v}
			if f.Control == "checkbox" || f.Control == "toggle" {
				step.Value = ""
				step.Action = "uncheck"
				if v == "true" {
					step.Action = "check"
				}
			}
			return step, true
		}
	}
	return manifest.Step{}, false
}

// Build both sides of each condition while holding its other AND clauses true.
// Controllers referenced more than once receive one value satisfying all their clauses.
func conditionSetup(p *Page, cs manifest.Conditions, negate int, fields map[string]manifest.FieldValidation, paths map[string][]Move) ([]Move, bool) {
	seen := map[string]bool{}
	var out []Move
	for _, c := range cs {
		if seen[c.Field] {
			continue
		}
		seen[c.Field] = true
		var group manifest.Conditions
		off := -1
		for i, s := range cs {
			if s.Field == c.Field {
				if i == negate {
					off = len(group)
				}
				group = append(group, s)
			}
		}
		f, ok := fields[c.Field]
		if !ok {
			return nil, false
		}
		path, known := paths[c.Field]
		if known && path == nil || !known && f.Visible != nil && !*f.Visible {
			return nil, false
		}
		st, ok := conditionInput(f, group, off)
		if !ok {
			return nil, false
		}
		out = append(out, path...)
		out = append(out, observedMove(p, manifest.Step{Action: "wait_visible", Selector: st.Selector}), observedMove(p, st))
	}
	return out, true
}

func conditionalScenarios(p *Page, list []manifest.FieldValidation, fields map[string]manifest.FieldValidation, paths map[string][]Move, add func(string, []Move)) {
	for _, f := range list {
		sel := byID(f.ID, f.Selector)
		path := slices.Clone(paths[f.Field])
		for _, kind := range []string{"visible", "required", "disabled"} {
			cs := f.VisibleWhen
			on, off := "wait_visible", "wait_hidden"
			if kind == "required" {
				cs = f.RequiredWhen
				on, off = "assert_required", "assert_optional"
			}
			if kind == "disabled" {
				cs = f.DisabledWhen
				on, off = "assert_disabled", "assert_enabled"
			}
			if len(cs) == 0 {
				continue
			}
			reason := func(msg string) { p.skip(f.Field, kind+" condition: "+msg) }
			if sel == "" {
				reason("no control selector")
				continue
			}
			if kind == "required" && f.AlwaysRequired {
				reason("field is unconditionally required")
				continue
			}
			// VisibleWhen predicates remain true while testing required/disabled.
			var combined manifest.Conditions
			if kind != "visible" {
				combined = append(combined, f.VisibleWhen...)
			}
			offset := len(combined)
			combined = append(combined, cs...)
			yes, ok := conditionSetup(p, combined, -1, fields, paths)
			if !ok {
				if kind == "visible" {
					paths[f.Field] = nil
				}
				reason("no reachable input combination")
				continue
			}
			enable := append(slices.Clone(yes), path...)
			if kind == "visible" {
				paths[f.Field] = slices.Clone(enable)
			}
			for i := range cs {
				no, ok := conditionSetup(p, combined, offset+i, fields, paths)
				if !ok {
					reason("cannot independently reverse " + cs[i].Field)
					continue
				}
				// A path opening a tab may hide the driving field. Replaying a
				// one-way wizard next from inside the same wizard is ambiguous.
				if len(path) > 0 && len(no) > 0 && strings.Contains(path[0].Target, "wizard.") {
					reason("no return path to controller")
					continue
				}
				steps := append(slices.Clone(enable), observedMove(p, manifest.Step{Action: on, Selector: sel}))
				val := sample(f)
				retain := kind == "visible" && f.Editable && !f.ReadOnly && len(f.DisabledWhen) == 0 && val != ""
				if retain {
					steps = append(steps, observedMove(p, manifest.Step{Action: "fill", Selector: sel, Value: val}))
				}
				steps = append(steps, no...)
				steps = append(steps, path...)
				steps = append(steps, observedMove(p, manifest.Step{Action: off, Selector: sel}))
				steps = append(steps, enable...)
				steps = append(steps, observedMove(p, manifest.Step{Action: on, Selector: sel}))
				if retain {
					steps = append(steps, observedMove(p, manifest.Step{Action: "assert_value", Selector: sel, Value: val}))
				}
				add(fmt.Sprintf("%s-%s-%d", slug(f.Field), kind, i+1), steps)
			}
		}
		if len(f.DisabledWhen) > 0 && f.Editable {
			cs := append(slices.Clone(f.VisibleWhen), f.DisabledWhen...)
			// One false clause enables a conditionally disabled field.
			paths[f.Field] = nil
			for i := range f.DisabledWhen {
				setup, ok := conditionSetup(p, cs, len(f.VisibleWhen)+i, fields, paths)
				if ok {
					paths[f.Field] = append(setup, path...)
					break
				}
			}
		}

	}
}
