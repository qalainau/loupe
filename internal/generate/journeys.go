package generate

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

// Compile declared outcomes into ordinary steps so the same journey can be minimized and replayed.
func generateJourneys(p *Page, f *manifest.Form, paths map[string][]Move, writes bool, add func(string, []Move)) {
	generateRecordChecks(p, f.RecordChecks, writes, add)
	move := func(a, sel, v, tab string) Move {
		return observedMove(p, manifest.Step{Action: a, Selector: sel, Value: v, Tab: tab})
	}
	tag := func(m Move, outcome string) Move {
		t := p.Targets[m.Target]
		st := t.Steps[m.Action]
		st.Outcome = outcome
		tagged := observedMove(p, st)
		target := p.Targets[tagged.Target]
		target.sideEffects = t.sideEffects
		p.Targets[tagged.Target] = target
		return tagged
	}
	marked := func(m Move) Move { t := p.Targets[m.Target]; t.sideEffects = true; p.Targets[m.Target] = t; return m }
	edit := func(e manifest.JourneyEdit, tab string) ([]Move, bool) {
		t, ok := p.Targets[e.Field]
		if !ok || t.Selector == "" {
			return nil, false
		}
		var result []Move
		for _, m := range paths[e.Field] {
			target := p.Targets[m.Target]
			st, ok := target.Steps[m.Action]
			if !ok {
				st = manifest.Step{Action: m.Action, Selector: target.Selector, Value: m.Value}
			}
			st.Tab = tab
			result = append(result, observedMove(p, st))
		}
		return append(result, move("wait_visible", t.Selector, "", tab), move("fill", t.Selector, e.Value, tab), move("assert_value", t.Selector, e.Value, tab)), true
	}
	for i, v := range f.RetrySaves {
		name := fmt.Sprintf("retry-save-%d", i+1)
		before, err := strconv.Atoi(v.Before)
		if !writes {
			p.skip(name, "enable --include-action-success for save retries")
			continue
		}
		if err != nil || before < 0 || len(v.Edits) == 0 || v.Save == "" || v.Error == "" || v.Retry == "" || v.Saved == "" || v.Count == "" || !strings.HasPrefix(v.Reopen, "/") || v.Request.Method == "" || v.Request.Path == "" {
			p.skip(name, "missing edit, request matcher, save/retry markers or persisted count")
			continue
		}
		steps := []Move{move("revisit", "", v.Reopen, ""), move("wait_output", v.Count, v.Before, ""), move("revisit", "", "", "")}
		ok := true
		for _, e := range v.Edits {
			a, found := edit(e, "")
			ok = ok && found
			steps = append(steps, a...)
		}
		if !ok {
			p.skip(name, "unknown edit field")
			continue
		}
		steps = append(steps, marked(observedMove(p, manifest.Step{Action: "lose_response", Request: &v.Request})), tag(marked(move("click", v.Save, "", "")), "save"), tag(move("assert_response_lost", "", "", ""), "save"), move("wait_visible", v.Error, "", ""))
		for _, e := range v.Edits {
			steps = append(steps, move("assert_value", p.Targets[e.Field].Selector, e.Value, ""))
		}
		steps = append(steps, observedMove(p, manifest.Step{Action: "mark_retry", Request: &v.Request}), tag(marked(move("click", v.Retry, "", "")), "retry"), tag(move("assert_request_count", "", "1", ""), "retry"), tag(move("wait_visible", v.Saved, "", ""), "retry"), move("revisit", "", v.Reopen, ""), tag(move("wait_output", v.Count, strconv.Itoa(before+1), ""), "retry"))
		add(name, steps)
	}
	for i, v := range f.ConcurrentEdits {
		name := fmt.Sprintf("concurrent-edit-%d", i+1)
		if !writes {
			p.skip(name, "enable --include-action-success for concurrent edits")
			continue
		}
		a, ok := edit(v.First, "")
		b, ok2 := edit(v.Second, "peer")
		if !ok || !ok2 || v.First.Field == v.Second.Field || v.Save == "" || v.Saved == "" {
			p.skip(name, "requires two distinct editable fields and a save confirmation")
			continue
		}
		steps := []Move{observedMove(p, manifest.Step{Action: "open_tab", Name: "peer", Identity: v.Peer})}
		// Read both original field values before editing; unchanged fixtures cannot prove persistence.
		steps = append(steps, move("require_change", p.Targets[v.First.Field].Selector, v.First.Value, ""), move("require_change", p.Targets[v.Second.Field].Selector, v.Second.Value, "peer"))
		if v.Conflict != "" {
			steps = append(steps, move("remember_value", p.Targets[v.Second.Field].Selector, "", ""))
		}
		steps = append(steps, b...)
		steps = append(steps, a...)
		steps = append(steps, tag(marked(move("click", v.Save, "", "")), "first-save"), tag(move("wait_visible", v.Saved, "", ""), "first-save"), tag(marked(move("click", v.Save, "", "peer")), "stale-save"))
		marker := v.Saved
		if v.Conflict != "" {
			marker = v.Conflict
		}
		steps = append(steps, tag(move("wait_visible", marker, "", "peer"), "stale-save"), move("reload_page", "", "", ""), tag(move("assert_value", p.Targets[v.First.Field].Selector, v.First.Value, ""), "stale-save"))
		if v.Conflict == "" {
			steps = append(steps, tag(move("assert_value", p.Targets[v.Second.Field].Selector, v.Second.Value, ""), "stale-save"))
		} else {
			steps = append(steps, tag(move("assert_original_value", p.Targets[v.Second.Field].Selector, "", ""), "stale-save"))
		}
		add(name, steps)
	}
	for i, v := range f.HistoryChecks {
		name := fmt.Sprintf("history-%d", i+1)
		if v.Link == "" {
			p.skip(name, "no same-tab detail link")
			continue
		}
		var steps, back []Move
		ok := true
		for _, e := range v.Edits {
			a, found := edit(e, "")
			ok = ok && found
			steps = append(steps, a...)
			if found {
				back = append(back, move("assert_value", p.Targets[e.Field].Selector, e.Value, ""))
			}
		}
		if !ok {
			p.skip(name, "unknown history filter")
			continue
		}
		// Scrolling the link into view is part of the user's navigation, before the browser saves its position.
		steps = append(steps, move("view_link", v.Link, "", ""), move("remember_location", "", "", ""))
		if v.Scroll {
			steps = append(steps, move("remember_scroll", v.ScrollSelector, "", ""))
			back = append(back, move("assert_scroll", v.ScrollSelector, "", ""))
		}
		detail := move("assert_link_location", v.Link, "", "")
		steps = append(steps, move("click", v.Link, "", ""), detail)
		if v.Detail != "" {
			steps = append(steps, move("wait_visible", v.Detail, "", ""))
		}
		steps = append(steps, tag(move("history_back", "", "", ""), "back"), tag(move("assert_location", "", "", ""), "back"), move("wait_visible", v.Link, "", ""))
		for i, m := range back {
			back[i] = tag(m, "back")
		}
		steps = append(steps, back...)
		steps = append(steps, move("history_forward", "", "", ""), detail)
		if v.Reload {
			steps = append(steps, move("reload_page", "", "", ""), detail)
		}
		if v.Detail != "" {
			steps = append(steps, move("wait_visible", v.Detail, "", ""))
		}
		add(name, steps)
	}
}
