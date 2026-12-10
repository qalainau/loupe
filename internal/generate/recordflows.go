package generate

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

var recordAttribute = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_:-]*$`)

func stableKey(key string) bool {
	switch strings.ToLower(key) {
	case "class", "style", "name", "aria-rowindex", "data-index", "data-row-index", "data-position":
		return false
	}
	return recordAttribute.MatchString(key)
}
func recordPath(path string) bool {
	u, err := url.Parse(path)
	return err == nil && strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && !strings.Contains(path, "\\") && u.Host == "" && !u.IsAbs()
}

func recordRequest(r manifest.RequestMatch) bool {
	return recordPath(r.Path) && slices.Contains([]string{"POST", "PATCH", "PUT"}, strings.ToUpper(r.Method))
}

func recordSteps(ops []manifest.RecordOperation) ([]manifest.Step, bool) {
	if len(ops) == 0 {
		return nil, false
	}
	var steps []manifest.Step
	for _, op := range ops {
		if !slices.Contains([]string{"click", "right_click", "press", "fill", "select", "scroll", "wait_visible", "wait_hidden"}, op.Action) || op.Selector == "" && op.Action != "press" && op.Action != "scroll" {
			return nil, false
		}
		steps = append(steps, manifest.Step{Action: op.Action, Selector: op.Selector, Value: op.Value})
	}
	return steps, true
}

func recordStep(action, selector, value string) manifest.Step {
	return manifest.Step{Action: action, Selector: selector, Value: value}
}
func holdRecord(r manifest.RequestMatch, latest string) manifest.Step {
	return manifest.Step{Action: "hold_record_response", Request: &r, Value: latest}
}
func withOutcome(st manifest.Step, name string) manifest.Step { st.Outcome = name; return st }

func generateRecordChecks(p *Page, c *manifest.RecordChecks, writes bool, add func(string, []Move)) {
	if c == nil {
		return
	}
	emit := func(name string, steps []manifest.Step) {
		if !writes {
			p.skip(name, "enable --include-action-success on disposable data")
			return
		}
		if len(steps) == 0 {
			p.skip(name, "incomplete record identity, interaction, or persisted outcome contract")
			return
		}
		var moves []Move
		for _, st := range steps {
			m := observedMove(p, st)
			// An action copied out of this catalog into an AI plan keeps its write classification.
			if slices.Contains([]string{"fill", "type", "select", "press", "click", "right_click", "drag_cancel", "attach_image"}, st.Action) {
				t := p.Targets[m.Target]
				t.sideEffects = true
				p.Targets[m.Target] = t
			}
			moves = append(moves, m)
		}
		add(name, moves)
	}
	for i, x := range c.RowEdits {
		emit(fmt.Sprintf("row-edit-%d", i+1), rowEditSteps(x))
	}
	for i, x := range c.DragCancels {
		for _, mode := range []string{"escape", "outside", "autoscroll"} {
			if mode == "outside" && x.Outside == "" || mode == "autoscroll" && x.ScrollContainer == "" {
				continue
			}
			emit(fmt.Sprintf("drag-cancel-%d-%s", i+1, mode), dragCancelSteps(x, mode))
		}
	}
	for i, x := range c.EquivalentActions {
		if len(x.Variants) < 2 {
			emit(fmt.Sprintf("equivalent-action-%d", i+1), nil)
			continue
		}
		seen := map[string]bool{}
		for j, v := range x.Variants {
			name := fmt.Sprintf("equivalent-action-%d-%d-%s", i+1, j+1, slug(v.Name))
			ops, ok := recordSteps(v.Steps)
			changed := false
			var steps, checks []manifest.Step
			if !recordPath(v.Start) || seen[v.Start] || v.Name == "" {
				ok = false
			}
			seen[v.Start] = true
			steps = append(steps, recordStep("revisit", "", v.Start))
			for _, out := range x.Outputs {
				if out.Selector == "" {
					ok = false
				}
				changed = changed || out.Before != out.After
				steps = append(steps, recordStep("wait_output", out.Selector, out.Before))
				checks = append(checks, withOutcome(recordStep("wait_output", out.Selector, out.After), "command"))
			}
			if !ok || !changed {
				emit(name, nil)
				continue
			}
			for _, op := range ops {
				steps = append(steps, withOutcome(op, "command"))
			}
			steps = append(steps, checks...)
			steps = append(steps, recordStep("reload_page", "", ""))
			emit(name, append(steps, checks...))
		}
	}
	for i, x := range c.ValidationRecoveries {
		emit(fmt.Sprintf("validation-recovery-%d", i+1), validationSteps(x))
	}
	for i, x := range c.AutosaveSwitches {
		emit(fmt.Sprintf("autosave-switch-%d", i+1), autosaveSteps(x))
	}
	for i, x := range c.UploadRaces {
		emit(fmt.Sprintf("upload-replace-%d", i+1), uploadSteps(x, false))
		if x.Cancel != "" {
			emit(fmt.Sprintf("upload-cancel-%d", i+1), uploadSteps(x, true))
		}
	}
}

func rowEditSteps(x manifest.RowEdit) []manifest.Step {
	ops, ok := recordSteps(x.BeforeEdit)
	if !ok || !stableKey(x.Key) || x.Target == "" || x.Neighbor == "" || x.Neighbor == x.Target || x.Rows == "" || x.Field == "" || x.Save == "" || x.Saved == "" || !recordPath(x.Reopen) {
		return nil
	}
	field := func(id string) string {
		return ":is(" + x.Rows + ")" + attrSelector(strings.ReplaceAll(x.Key, ":", `\:`), id) + " :is(" + x.Field + ")"
	}
	target := field(x.Target)
	rec := &manifest.RecordSelection{Key: x.Key, Field: x.Field, Target: x.Target, Neighbor: x.Neighbor, Viewport: x.Viewport}
	s := []manifest.Step{{Action: "remember_records", Selector: x.Rows, Record: rec, Value: x.Value}}
	s = append(s, ops...)
	return append(s, manifest.Step{Action: "reveal_record", Selector: x.Rows, Record: rec}, recordStep("require_unique", target, ""), recordStep("fill", target, x.Value), recordStep("assert_value", target, x.Value), recordStep("wait_hidden", x.Saved, ""), withOutcome(recordStep("click", x.Save, ""), "save-record"), recordStep("wait_visible", x.Saved, ""), recordStep("revisit", "", x.Reopen), withOutcome(manifest.Step{Action: "assert_records", Selector: x.Rows, Record: rec, Value: x.Value}, "save-record"))
}

func dragCancelSteps(x manifest.DragCancel, mode string) []manifest.Step {
	if x.From == "" || x.To == "" || x.From == x.To || x.Rows == "" || !stableKey(x.Key) || x.Probe == "" || x.ProbeResult == "" {
		return nil
	}
	end := ""
	if mode == "outside" {
		end = x.Outside
	}
	if mode == "autoscroll" {
		end = x.ScrollContainer
	}
	return []manifest.Step{recordStep("remember_record_order", x.Rows, x.Key), recordStep("wait_hidden", x.ProbeResult, ""), {Action: "drag_cancel", Name: x.Active, Selector: x.From, ToSelector: x.To, Position: mode, Value: end, Outcome: "cancel"}, withOutcome(recordStep("assert_record_order", x.Rows, x.Key), "cancel"), withOutcome(recordStep("click", x.Probe, ""), "probe"), withOutcome(recordStep("wait_visible", x.ProbeResult, ""), "probe"), withOutcome(recordStep("assert_record_order", x.Rows, x.Key), "probe")}
}

func validationSteps(x manifest.ValidationRecovery) []manifest.Step {
	if x.Field == "" || x.Valid == x.Invalid || x.Error == "" || x.Save == "" || x.Saved == "" || !recordRequest(x.Request) || x.ErrorStatus < 100 || x.ErrorStatus > 599 || len(x.Keep) == 0 || !recordPath(x.Reopen) || x.Record == "" || x.Count == "" || x.Before < 0 {
		return nil
	}
	s := []manifest.Step{recordStep("revisit", "", x.Reopen), recordStep("wait_output", x.Count, strconv.Itoa(x.Before)), recordStep("revisit", "", ""), recordStep("wait_hidden", x.Error, ""), recordStep("fill", x.Field, x.Invalid)}
	for _, f := range x.Keep {
		if f.Selector == "" || f.Selector == x.Field {
			return nil
		}
		s = append(s, recordStep("fill", f.Selector, f.Value))
	}
	s = append(s, holdRecord(x.Request, ""), withOutcome(recordStep("click", x.Save, ""), "reject"), withOutcome(recordStep("assert_response_status", "", strconv.Itoa(x.ErrorStatus)), "reject"), withOutcome(recordStep("assert_error_message", x.Error, x.ErrorText), "reject"), recordStep("assert_value", x.Field, x.Invalid))
	for _, f := range x.Keep {
		s = append(s, withOutcome(recordStep("assert_value", f.Selector, f.Value), "reject"))
	}
	if strings.HasPrefix(x.Valid, x.Invalid) && len(x.Invalid) > 0 {
		s = append(s, recordStep("press", x.Field, "End"), recordStep("type", x.Field, strings.TrimPrefix(x.Valid, x.Invalid)))
	} else {
		s = append(s, recordStep("fill", x.Field, x.Valid))
	}
	return append(s, recordStep("assert_value", x.Field, x.Valid), holdRecord(x.Request, ""), withOutcome(recordStep("click", x.Save, ""), "correct"), withOutcome(recordStep("assert_response_status", "", "2xx"), "correct"), withOutcome(recordStep("wait_hidden", x.Error, ""), "correct"), withOutcome(recordStep("wait_visible", x.Saved, ""), "correct"), recordStep("revisit", "", x.Reopen), withOutcome(recordStep("wait_output", x.Count, strconv.Itoa(x.Before+1)), "correct"), withOutcome(recordStep("wait_output", x.Record, x.Valid), "correct"))
}
func autosaveSteps(x manifest.AutosaveSwitch) []manifest.Step {
	if x.Field == "" || x.Switch == "" || x.OtherMarker == "" || x.Value == x.OtherValue || !recordRequest(x.Request) || !recordPath(x.First) || !recordPath(x.Second) || x.First == x.Second {
		return nil
	}
	return []manifest.Step{recordStep("revisit", "", x.Second), recordStep("wait_visible", x.OtherMarker, ""), recordStep("assert_value", x.Field, x.OtherValue), recordStep("revisit", "", x.First), recordStep("wait_hidden", x.OtherMarker, ""), recordStep("require_change", x.Field, x.Value), holdRecord(x.Request, ""), withOutcome(recordStep("fill", x.Field, x.Value), "autosave"), recordStep("wait_held", "", ""), withOutcome(recordStep("click", x.Switch, ""), "switch"), recordStep("wait_visible", x.OtherMarker, ""), recordStep("assert_value", x.Field, x.OtherValue), recordStep("assert_response_status", "", "2xx"), withOutcome(manifest.Step{Action: "assert_output", Selector: x.Field, Value: x.OtherValue, DurationMs: 500}, "switch"), recordStep("revisit", "", x.First), withOutcome(recordStep("assert_value", x.Field, x.Value), "autosave"), recordStep("revisit", "", x.Second), withOutcome(recordStep("assert_value", x.Field, x.OtherValue), "switch")}
}
func uploadSteps(x manifest.UploadRace, cancel bool) []manifest.Step {
	if !recordRequest(x.Request) || x.Input == "" || x.Save == "" || x.Saved == "" || !recordPath(x.Reopen) || x.Attachments == "" || x.ReplacementRequest != "" && !recordPath(x.ReplacementRequest) {
		return nil
	}
	latest := x.Request.Path
	expected := []string{"loupe-b.png"}
	if x.ReplacementRequest != "" {
		latest = x.ReplacementRequest
	}
	op := recordStep("attach_image", x.Input, "loupe-b.png")
	if cancel {
		latest = ""
		expected = []string{}
		op = recordStep("click", x.Cancel, "")
	}
	list := func(names []string) manifest.Step {
		b, _ := json.Marshal(names)
		return manifest.Step{Action: "assert_attachments", Selector: x.Attachments, Name: x.NameAttribute, Value: string(b), Outcome: "upload"}
	}
	steps := []manifest.Step{recordStep("revisit", "", x.Reopen), list([]string{}), recordStep("revisit", "", ""), holdRecord(x.Request, latest), recordStep("attach_image", x.Input, "loupe-a.png"), recordStep("wait_held", "", ""), withOutcome(op, "upload"), recordStep("release_response", "", "")}
	if x.Settled != "" {
		steps = append(steps, withOutcome(recordStep("wait_visible", x.Settled, ""), "upload"))
	}
	return append(steps, withOutcome(recordStep("click", x.Save, ""), "upload"), recordStep("wait_visible", x.Saved, ""), recordStep("revisit", "", x.Reopen), list(expected))
}
