package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

// stepDoc documents the actions that share one set of required keys. needs holds "target" (one of selector, label or
// text), or a single step key. Actions with no needs are not checked before a run beyond their name.
type stepDoc struct {
	actions []string
	needs   []string
	meaning string
}

// stepDocs must list every action of the switch in internal/audit/steps.go (a test reads that file to be sure).
var stepDocs = []stepDoc{
	{[]string{"goto", "revisit", "slow_network", "block_network"}, []string{"value"}, "path / URL pattern"},
	{[]string{"click", "dblclick", "right_click", "check", "uncheck"}, []string{"target"}, "click / toggle"},
	{[]string{"submit"}, nil, "click submit"},
	{[]string{"fill"}, []string{"target"}, "set the value"},
	{[]string{"select"}, []string{"target", "value"}, "pick the option"},
	{[]string{"type"}, []string{"value"}, "keys (target optional)"},
	{[]string{"press"}, nil, "key combo, default Enter"},
	{[]string{"drag"}, []string{"target"}, "dx,dy or to_selector"},
	{[]string{"wheel", "scroll"}, nil, "dx,dy / value=top|bottom|px"},
	{[]string{"wait_text", "assert_text", "assert_no_text", "assert_url"}, []string{"value"}, "page text / URL part"},
	{[]string{"wait_selector", "wait_visible", "wait_hidden", "assert_selector"}, []string{"selector"}, "element state"},
	{[]string{"assert_value", "assert_valid", "assert_invalid"}, []string{"target"}, "equals value / validity"},
	{[]string{"assert_required", "assert_optional", "assert_checked", "assert_unchecked", "assert_enabled", "assert_disabled", "assert_open", "assert_closed", "assert_expanded", "assert_collapsed", "assert_selected"}, []string{"selector"}, "control state"},
	{[]string{"assert_order"}, []string{"selector", "value"}, "JSON list of children"},
	{[]string{"assert_inside"}, []string{"selector", "to_selector"}, "is inside"},
	{[]string{"eval", "assert_eval", "wait_fn", "stays"}, []string{"value"}, "JS (stays: duration_ms)"},
	{[]string{"clear_network", "assert_no_overflow", "snap", "looks"}, nil, "snap: name"},
	{[]string{"remember_value", "assert_original_value", "require_change", "view_link", "arm_cleanup"}, []string{"selector"}, "-"},
	{[]string{"open_tab"}, []string{"name"}, "then tab: name"},
	{[]string{"remember_records", "reveal_record", "assert_records", "assert_error_message", "require_record_keys", "require_unique", "assert_unique", "remember_record_order", "assert_record_order", "assert_attachments", "attach_image", "drag_cancel", "remember_form_values", "assert_form_values", "assert_form_changed", "remember_location", "assert_location", "assert_link_location", "history_back", "history_forward", "reload_page", "remember_scroll", "assert_scroll", "confirm_cleanup", "require_visible", "require_new_values", "wait_output", "remember_output", "assert_same_output", "assert_output", "assert_focus", "ime_commit", "paste", "select_all", "mark_retry", "mark_requests", "assert_request", "assert_no_request", "assert_request_count", "mark_document", "assert_reloaded", "assert_same_document", "lose_response", "assert_response_lost", "assert_response_status", "hold_record_response", "hold_response", "wait_held", "release_response"}, nil, "README"},
}

// stepKeys are the keys a step may have (the yaml tags of manifest.Step).
var stepKeys = func() []string {
	var keys []string
	t := reflect.TypeOf(manifest.Step{})
	for i := 0; i < t.NumField(); i++ {
		if tag := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]; tag != "" && tag != "-" {
			keys = append(keys, tag)
		}
	}
	return keys
}()

func knownAction(a string) bool {
	for _, d := range stepDocs {
		for _, n := range d.actions {
			if n == a {
				return true
			}
		}
	}
	return false
}

func allActions() []string {
	var all []string
	for _, d := range stepDocs {
		all = append(all, d.actions...)
	}
	return all
}

// stepsTable is the reply of loupe_steps.
func stepsTable() string {
	var b strings.Builder
	b.WriteString("action | needs | meaning (target = selector|label|text)\n")
	for _, d := range stepDocs {
		needs := "-"
		if len(d.needs) > 0 {
			needs = strings.Join(d.needs, ",")
		}
		fmt.Fprintf(&b, "%s | %s | %s\n", strings.Join(d.actions, ","), needs, d.meaning)
	}
	return b.String()
}

func needsOf(action string) ([]string, bool) {
	for _, d := range stepDocs {
		for _, n := range d.actions {
			if n == action {
				return d.needs, true
			}
		}
	}
	return nil, false
}

// parseSteps reads steps given as a JSON array, a YAML list or a YAML mapping with a steps: key, and checks them.
// problems are one line each ("step 2: ..."); steps is nil when any exist.
func parseSteps(raw json.RawMessage) (steps []manifest.Step, problems []string) {
	var generic []any
	trimmed := strings.TrimSpace(string(raw))
	switch {
	case trimmed == "" || trimmed == "null":
		return nil, []string{"steps is empty: give a JSON array or a YAML list of steps"}
	case strings.HasPrefix(trimmed, `"`):
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, []string{"steps: " + err.Error()}
		}
		var doc any
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			return nil, []string{"steps are not valid YAML: " + firstLine(err.Error())}
		}
		if m, ok := doc.(map[string]any); ok {
			doc = m["steps"]
		}
		list, ok := doc.([]any)
		if !ok {
			return nil, []string{"steps must be a list; each item needs action: (for example - action: click)"}
		}
		generic = list
	default:
		if err := json.Unmarshal(raw, &generic); err != nil {
			return nil, []string{"steps must be a JSON array of objects or a YAML string: " + firstLine(err.Error())}
		}
	}
	if len(generic) == 0 {
		return nil, []string{"steps is empty: give at least one step"}
	}
	for i, item := range generic {
		n := i + 1
		m, ok := item.(map[string]any)
		if !ok {
			problems = append(problems, fmt.Sprintf("step %d: must be an object with action:", n))
			continue
		}
		bad := false
		for _, key := range sortedKeys(m) {
			if !contains(stepKeys, key) {
				problems = append(problems, fmt.Sprintf("step %d: unknown key %q%s", n, key, didYouMean(key, stepKeys)))
				bad = true
			}
		}
		if bad {
			continue
		}
		b, _ := yaml.Marshal(m)
		var st manifest.Step
		if err := yaml.Unmarshal(b, &st); err != nil {
			problems = append(problems, fmt.Sprintf("step %d: %s", n, firstLine(err.Error())))
			continue
		}
		if p := checkStep(n, st); p != "" {
			problems = append(problems, p)
			continue
		}
		steps = append(steps, st)
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return steps, nil
}

// checkStep says what is wrong with one step before it is run ("" when nothing is).
func checkStep(n int, st manifest.Step) string {
	if st.Action == "" {
		return fmt.Sprintf("step %d: action is missing", n)
	}
	needs, ok := needsOf(st.Action)
	if !ok {
		return fmt.Sprintf("step %d: unknown action %q%s", n, st.Action, didYouMean(st.Action, allActions()))
	}
	for _, need := range needs {
		switch need {
		case "target":
			if st.Selector == "" && st.Label == "" && st.Text == "" {
				return fmt.Sprintf("step %d: %s needs selector, label or text", n, st.Action)
			}
		case "selector":
			if st.Selector == "" {
				return fmt.Sprintf("step %d: %s needs selector", n, st.Action)
			}
		case "value":
			if st.Value == "" {
				return fmt.Sprintf("step %d: %s needs value", n, st.Action)
			}
		case "to_selector":
			if st.ToSelector == "" {
				return fmt.Sprintf("step %d: %s needs to_selector", n, st.Action)
			}
		case "name":
			if st.Name == "" {
				return fmt.Sprintf("step %d: %s needs name", n, st.Action)
			}
		}
	}
	if st.Action == "drag" && st.ToSelector == "" && st.DX == 0 && st.DY == 0 {
		return fmt.Sprintf("step %d: drag needs to_selector or dx/dy", n)
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// didYouMean returns ` (did you mean "x"?)` for the closest candidate, or "".
func didYouMean(word string, candidates []string) string {
	best, bestDist := "", 1<<30
	for _, c := range candidates {
		d := editDistance(strings.ToLower(word), c)
		if d < bestDist {
			best, bestDist = c, d
		}
	}
	limit := 2
	if len(word) >= 8 {
		limit = 3
	}
	if best != "" && (bestDist <= limit || strings.HasPrefix(best, word) || strings.HasPrefix(word, best)) {
		return fmt.Sprintf(" (did you mean %q?)", best)
	}
	return ""
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
