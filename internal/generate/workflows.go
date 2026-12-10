package generate

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

func workflowScenarios(p *Page, r manifest.Route, f *manifest.Form, paths map[string][]Move, success bool, add func(string, []Move)) {
	step := func(a, sel, v string) Move { return observedMove(p, manifest.Step{Action: a, Selector: sel, Value: v}) }
	reopen := step("revisit", "", "")
	for _, sel := range f.Outputs {
		if sel != "" {
			p.Targets["output."+sel] = Target{Selector: sel, Allowed: []string{"remember_output", "assert_same_output", "assert_output"}}
		}
	}
	var imeAdded bool
	for _, fld := range r.FieldValidation {
		target, ok := p.Targets[fld.Field]
		if !ok || !fld.Editable || !slices.Contains([]string{"text", "textarea", "search"}, fld.Control) {
			continue
		}
		path, has := paths[fld.Field]
		if has && path == nil || !has && fld.Visible != nil && !*fld.Visible {
			continue
		}
		if max, e := strconv.Atoi(fld.BrowserAttributes["maxlength"]); e == nil && max < 2 {
			continue
		}
		target.Allowed = append(target.Allowed, "ime_commit", "select_all", "paste", "assert_focus")
		p.Targets[fld.Field] = target
		if imeAdded {
			continue
		}
		imeAdded = true
		steps := slices.Clone(path)
		steps = append(steps, Move{"fill", fld.Field, ""}, Move{"ime_commit", fld.Field, "漢字"}, Move{"assert_value", fld.Field, "漢字"}, Move{"select_all", fld.Field, ""}, Move{"paste", fld.Field, "かな"}, Move{"assert_value", fld.Field, "かな"})
		add("ime-and-paste", steps)
	}
	fieldMoves := func(names []string, values map[string]string) ([]Move, bool) {
		var moves []Move
		for _, name := range names {
			t, ok := p.Targets[name]
			if !ok || !slices.Contains(t.Allowed, "fill") {
				return nil, false
			}
			if prefix, has := paths[name]; has {
				if prefix == nil {
					return nil, false
				}
				moves = append(moves, prefix...)
			}
			v := t.Sample
			if value, ok := values[name]; ok {
				v = value
			}
			moves = append(moves, Move{"wait_visible", name, ""}, Move{"fill", name, v}, Move{"assert_value", name, v})
		}
		return moves, true
	}
	for i, o := range f.OrderChecks {
		names := slices.Clone(o.Fields)
		a, ok := fieldMoves(names, o.Values)
		slices.Reverse(names)
		b, _ := fieldMoves(names, o.Values)
		unique := map[string]bool{}
		for _, n := range names {
			unique[n] = true
		}
		if !ok || len(unique) < 2 || o.Output == "" {
			p.skip("order_checks", "requires two editable fields and an output")
			continue
		}
		if o.Expected != nil {
			a = append(a, step("assert_output", o.Output, *o.Expected))
		}
		a = append(a, step("remember_output", o.Output, ""), reopen)
		a = append(a, b...)
		a = append(a, step("assert_same_output", o.Output, ""))
		add(fmt.Sprintf("input-order-%d", i+1), a)
	}
	for i, v := range f.SearchRaces {
		t, ok := p.Targets[v.Field]
		if !ok || !slices.Contains(t.Allowed, "fill") || v.First == v.Latest || v.Output == "" || !strings.HasPrefix(v.HoldPath, "/") || !strings.HasPrefix(v.LatestPath, "/") || v.HoldPath == v.LatestPath {
			p.skip("search_races", "missing input, distinct queries, request path or result")
			continue
		}
		path, has := paths[v.Field]
		if has && path == nil {
			p.skip(v.Field, "race input unreachable")
			continue
		}
		moves := slices.Clone(path)
		moves = append(moves, observedMove(p, manifest.Step{Action: "hold_response", Value: v.LatestPath, Request: &manifest.RequestMatch{Method: "GET", Path: v.HoldPath}}), Move{"fill", v.Field, v.First}, step("wait_held", "", ""), Move{"fill", v.Field, v.Latest}, step("wait_output", v.Output, v.Expected), step("release_response", "", ""))
		if v.Settled != "" {
			moves = append(moves, step("wait_visible", v.Settled, ""))
		}
		ms := v.ObserveMs
		if ms <= 0 {
			ms = 1000
		}
		moves = append(moves, observedMove(p, manifest.Step{Action: "assert_output", Selector: v.Output, Value: v.Expected, DurationMs: ms}))
		add(fmt.Sprintf("response-order-%d", i+1), moves)
	}
	if len(f.TabOrder) > 1 {
		var moves []Move
		for i, sel := range f.TabOrder[1:] {
			from := ""
			if i == 0 {
				from = f.TabOrder[0]
			}
			moves = append(moves, step("press", from, "Tab"), step("assert_focus", sel, ""))
		}
		add("tab-order", moves)
	}
	for _, a := range f.Actions {
		if a.RestoreFocus && a.Selector != "" && a.Close != "" && a.Dialog != "" && (a.Cancel == nil || a.Cancel.SideEffects == nil || !*a.Cancel.SideEffects) {
			add(a.Name+"-return-focus", []Move{step("click", a.Selector, ""), step("wait_visible", a.Dialog, ""), step("click", a.Close, ""), step("wait_hidden", a.Dialog, ""), step("assert_focus", a.Selector, "")})
		}
		if a.SingleRequest != nil && success && a.Selector != "" && a.SingleRequest.Method != "" && a.SingleRequest.Path != "" {
			m := observedMove(p, manifest.Step{Action: "dblclick", Selector: a.Selector})
			t := p.Targets[m.Target]
			t.sideEffects = true
			p.Targets[m.Target] = t
			add(a.Name+"-single-request", []Move{observedMove(p, manifest.Step{Action: "mark_requests", Request: a.SingleRequest}), m, step("assert_request_count", "", "1")})
		}
	}
	generateJourneys(p, f, paths, success, add)
	if v := f.Persistence; v != nil {
		if !success {
			p.skip("persistence", "enable --include-action-success on a test instance")
			return
		}
		edits, ok := fieldMoves(v.Fields, nil)
		path, e := url.Parse(v.Reopen)
		if !ok || len(edits) == 0 || v.Save == "" || v.Saved == "" || e != nil || path.IsAbs() || path.Host != "" || !strings.HasPrefix(v.Reopen, "/") || (v.Cleanup == "") != (v.Cleaned == "") || v.Cleanup != "" && v.Absent == "" || (len(v.Order) > 0) != (v.OrderScope != "") {
			p.skip("persistence", "missing editable fields, save confirmation, same-origin reopen path or complete cleanup/order contract")
			return
		}
		preflight := v.Preflight
		if preflight == "" {
			preflight = v.Reopen
		}
		guards := []Move{step("revisit", "", preflight)}
		if v.Absent != "" {
			guards = append(guards, step("require_visible", v.Absent, ""))
		} else {
			wants := map[string]string{}
			for _, field := range v.Fields {
				t := p.Targets[field]
				wants[t.Selector] = t.Sample
			}
			raw, _ := json.Marshal(wants)
			guards = append(guards, step("require_new_values", "", string(raw)))
		}
		guards = append(guards, reopen)
		edits = append(guards, edits...)
		m := step("click", v.Save, "")
		t := p.Targets[m.Target]
		t.sideEffects = true
		p.Targets[m.Target] = t
		if v.Cleanup != "" {
			guard := &manifest.CleanupGuard{Absent: v.Absent, Values: map[string]string{}}
			for _, field := range v.Fields {
				t := p.Targets[field]
				guard.Values[t.Selector] = t.Sample
			}
			edits = append(edits, observedMove(p, manifest.Step{Action: "arm_cleanup", Selector: v.Cleanup, ToSelector: v.Cleaned, Value: v.Reopen, CleanupGuard: guard}))
		}
		edits = append(edits, m, step("wait_visible", v.Saved, ""))
		if v.Cleanup != "" {
			edits = append(edits, step("confirm_cleanup", "", ""))
		}

		edits = append(edits, step("revisit", "", v.Reopen))
		for _, name := range v.Fields {
			edits = append(edits, paths[name]...)
			edits = append(edits, Move{"wait_visible", name, ""}, Move{"assert_value", name, p.Targets[name].Sample})
		}
		if len(v.Order) > 0 {
			raw, _ := json.Marshal(v.Order)
			edits = append(edits, step("assert_order", v.OrderScope, string(raw)))
		}
		add("save-and-reopen", edits)
	}
}
