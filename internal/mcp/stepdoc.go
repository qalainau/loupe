package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
	"gopkg.in/yaml.v3"
)

// stepDoc documents the actions that share one set of keys. keys is what to write (selector|label|text means give
// one of the three); needs is checked before a run. example has %s where the action goes.
type stepDoc struct {
	group   string
	actions []string
	keys    string
	needs   []string
	meaning string
	example string
}

// stepGroups are the groups of loupe_steps in the order they are offered; the first is the default.
var stepGroups = []struct{ name, about string }{
	{"basic", "typing, clicking, waiting, everyday assertions"},
	{"forms", "remembered values, outputs, cleanup, paste"},
	{"records", "record lists, order, attachments"},
	{"network", "slow/blocked/held requests"},
	{"history", "back, reload, scroll, second tab"},
}

const (
	exTarget = `{"action":"%s","label":"Name"}`
	exValue  = `{"action":"%s","value":"..."}`
	exSel    = `{"action":"%s","selector":"#id"}`
)

// stepDocs must list every action of the switch in internal/audit/steps.go (a test reads that file to be sure).
var stepDocs = []stepDoc{
	{"basic", []string{"goto", "revisit"}, "value", []string{"value"}, "path or URL (revisit: reopen it in a fresh page)", `{"action":"%s","value":"/shop/products"}`},
	{"basic", []string{"click", "dblclick", "right_click", "check", "uncheck"}, "selector|label|text", []string{"target"}, "click / toggle", `{"action":"%s","text":"Create"}`},
	{"basic", []string{"submit"}, "(none) or selector|label|text", nil, "press the page's submit button", `{"action":"%s"}`},
	{"basic", []string{"fill"}, "selector|label|text, value", []string{"target"}, "set the value", `{"action":"fill","label":"Name","value":"Blue widget"}`},
	{"basic", []string{"select"}, "selector|label|text, value", []string{"target", "value"}, "pick the option by text or value (<select>, or a button/combobox that opens a list)", `{"action":"%s","label":"Brand","value":"DuBuque Ltd"}`},
	{"basic", []string{"type", "press"}, "value (+ selector|label|text)", nil, "type: keys into the focused/named field; press: key combo, default Enter", `{"action":"press","value":"Tab"}`},
	{"basic", []string{"wait_text", "assert_text", "assert_no_text"}, "value (+ selector)", []string{"value"}, "page text; with selector only the text inside it: {\"action\":\"assert_no_text\",\"selector\":\"tbody\",\"value\":\"Cancelled\"}", `{"action":"%s","value":"Saved"}`},
	{"basic", []string{"assert_url"}, "value", []string{"value"}, "part of the URL", `{"action":"%s","value":"/orders"}`},
	{"basic", []string{"assert_count"}, "selector, value (+ text)", []string{"selector", "value"}, "visible matches of selector (containing text); value 10, 0, >=1: {\"action\":\"assert_count\",\"selector\":\"tbody tr\",\"text\":\"Shipped\",\"value\":\"10\"}", `{"action":"%s","selector":"tbody tr","value":">=1"}`},
	{"basic", []string{"read"}, "value, selector or text", nil, "checks nothing, shows in the reply: value = JS expression, selector = count + first texts, text = buttons containing it", `{"action":"%s","selector":"tbody tr"}`},
	{"basic", []string{"wait_selector", "wait_visible", "wait_hidden", "assert_selector"}, "selector", []string{"selector"}, "element exists / is shown / is hidden", exSel},
	{"basic", []string{"assert_visible", "assert_hidden"}, "selector|label|text", []string{"target"}, "shown / not shown now", `{"action":"%s","label":"Name"}`},
	{"basic", []string{"assert_value"}, "selector|label|text, value", []string{"target"}, "field equals value", `{"action":"%s","label":"Slug","value":"blue-widget"}`},
	{"basic", []string{"assert_valid", "assert_invalid"}, "selector|label|text", []string{"target"}, "passes / fails browser validation", `{"action":"%s","label":"Price"}`},
	{"basic", []string{"assert_required", "assert_optional", "assert_checked", "assert_unchecked", "assert_enabled", "assert_disabled", "assert_open", "assert_closed", "assert_expanded", "assert_collapsed", "assert_selected"}, "selector|label|text", []string{"target"}, "control state", `{"action":"%s","label":"Laravel"}`},
	{"basic", []string{"eval", "assert_eval", "wait_fn", "stays"}, "value (stays: + duration_ms)", []string{"value"}, "JS; assert_eval / wait_fn need it truthy, stays: truthy for duration_ms", `{"action":"assert_eval","value":"document.title.includes('Orders')"}`},
	{"basic", []string{"snap", "looks"}, "name (optional)", nil, "screenshot / looks checks at this point", `{"action":"%s","name":"after-save"}`},

	{"forms", []string{"remember_value", "assert_original_value"}, "selector", []string{"selector"}, "remember a field's value / assert it is unchanged", exSel},
	{"forms", []string{"require_change"}, "selector, value", []string{"selector", "value"}, "SKIPPED unless the field's value differs from value", `{"action":"%s","selector":"#qty","value":"5"}`},
	{"forms", []string{"remember_form_values", "assert_form_values", "assert_form_changed"}, "(selector = the form, optional)", nil, "remember the form's values / assert they are the same / assert they differ", `{"action":"%s","selector":"form"}`},
	{"forms", []string{"require_new_values"}, "value", []string{"value"}, "value is JSON {\"selector\":\"current value\"}; SKIPPED unless one differs", `{"action":"%s","value":"{\"#name\":\"Old name\"}"}`},
	{"forms", []string{"require_visible"}, "selector", []string{"selector"}, "SKIPPED unless the element is shown", exSel},
	{"forms", []string{"wait_output", "assert_output"}, "selector, value (assert_output: + duration_ms)", []string{"selector", "value"}, "an output's text equals value (wait_output waits up to 4 s; assert_output with duration_ms keeps checking)", `{"action":"%s","selector":"#total","value":"120"}`},
	{"forms", []string{"remember_output", "assert_same_output"}, "selector", []string{"selector"}, "remember an output; later assert it is the same for the same inputs", exSel},
	{"forms", []string{"assert_focus", "select_all"}, "selector", []string{"selector"}, "the element has the focus / select its text", exSel},
	{"forms", []string{"paste", "ime_commit"}, "selector, value", []string{"selector", "value"}, "paste value / type value as an IME composition then press Enter", `{"action":"%s","selector":"#note","value":"hello"}`},
	{"forms", []string{"arm_cleanup"}, "selector (+ value, to_selector, cleanup_guard)", []string{"selector"}, "after the run open path value (optional) and click selector, e.g. a delete button; cleanup_guard {absent, values} checks it is the test record", `{"action":"%s","selector":"#delete","value":"/orders/5/edit"}`},
	{"forms", []string{"confirm_cleanup"}, "(none)", nil, "the cleanup guard is satisfied", `{"action":"%s"}`},

	{"records", []string{"drag"}, "selector|label|text, to_selector or dx,dy", []string{"target"}, "drag it onto to_selector, or by dx,dy pixels", `{"action":"%s","selector":"#a","to_selector":"#b"}`},
	{"records", []string{"assert_order"}, "selector (the parent), value", []string{"selector", "value"}, "children appear in this order; value is a JSON list of selectors", `{"action":"%s","selector":"ul#items","value":"[\"#a\",\"#b\"]"}`},
	{"records", []string{"assert_inside"}, "selector, to_selector", []string{"selector", "to_selector"}, "selector is inside to_selector", `{"action":"%s","selector":"#card","to_selector":"#column-2"}`},
	{"records", []string{"assert_no_overflow"}, "(none)", nil, "no horizontal scrollbar", `{"action":"%s"}`},
	{"records", []string{"remember_records", "reveal_record", "assert_records"}, "selector (a row), record, value", []string{"selector", "record"}, "record: {key, field, target, neighbor, viewport?}. remember_records stores every row's field; assert_records expects target's field = value and the others unchanged; reveal_record scrolls target into view", `{"action":"%s","selector":".row","record":{"key":"data-id","field":"input","target":"3","neighbor":"4"},"value":"New"}`},
	{"records", []string{"remember_record_order", "assert_record_order"}, "selector, value (attribute, optional)", []string{"selector"}, "remember the order of the records (value = attribute naming each one, else its text) / assert it is the same", `{"action":"%s","selector":".row","value":"data-id"}`},
	{"records", []string{"require_unique", "assert_unique"}, "selector", []string{"selector"}, "exactly one element matches", exSel},
	{"records", []string{"require_record_keys"}, "selector, name, text (+ value)", []string{"selector", "name", "text"}, "records named name and text exist; value = attribute holding the key", `{"action":"%s","selector":".row","name":"3","text":"4","value":"data-id"}`},
	{"records", []string{"assert_error_message"}, "selector (+ value)", []string{"selector"}, "a visible validation message (containing value) appears at selector", `{"action":"%s","selector":".error","value":"required"}`},
	{"records", []string{"assert_attachments"}, "selector, name, value", []string{"selector", "name", "value"}, "value = JSON list of the attribute name of each attachment", `{"action":"%s","selector":".file","name":"data-name","value":"[\"loupe-a.png\"]"}`},
	{"records", []string{"attach_image"}, "selector, value", []string{"selector", "value"}, "put a test image (loupe-a.png or loupe-b.png) in the file input selector", `{"action":"%s","selector":"input[type=file]","value":"loupe-a.png"}`},
	{"records", []string{"drag_cancel"}, "selector, position, (value, name)", []string{"selector", "position"}, "start a drag and cancel it; position = escape | outside (value = selector outside) | autoscroll (value = the scroll container); name = selector shown while dragging", `{"action":"%s","selector":".row","position":"escape"}`},

	{"network", []string{"slow_network", "block_network"}, "value (+ duration_ms)", []string{"value"}, "delay (duration_ms, default 500) / block the requests whose URL contains value", `{"action":"%s","value":"/api/search"}`},
	{"network", []string{"clear_network"}, "(none)", nil, "remove slow/block rules", `{"action":"%s"}`},
	{"network", []string{"mark_requests"}, "(request optional)", nil, "start counting requests (request {method, path} narrows them)", `{"action":"%s","request":{"method":"POST","path":"/save"}}`},
	{"network", []string{"mark_retry"}, "request", []string{"request"}, "start counting; request {method, path} is required", `{"action":"%s","request":{"method":"POST","path":"/save"}}`},
	{"network", []string{"assert_request", "assert_no_request"}, "(duration_ms)", nil, "after mark_*: there was / was no new matching request within duration_ms (default 500)", `{"action":"%s"}`},
	{"network", []string{"assert_request_count"}, "value (+ duration_ms)", []string{"value"}, "after mark_*: exactly value matching requests", `{"action":"%s","value":"1"}`},
	{"network", []string{"lose_response"}, "request", []string{"request"}, "the next successful response to request {method, path with query} is dropped", `{"action":"%s","request":{"method":"POST","path":"/save"}}`},
	{"network", []string{"assert_response_lost"}, "(none)", nil, "the response set by lose_response was dropped (waits up to 4 s)", `{"action":"%s"}`},
	{"network", []string{"hold_response", "hold_record_response"}, "request (+ value)", []string{"request"}, "hold the response to request {path, method default GET}; value = path of a newer request that must answer first", `{"action":"%s","request":{"path":"/search?q=a"},"value":"/search?q=ab"}`},
	{"network", []string{"wait_held"}, "(none)", nil, "the held response has arrived (waits up to 4 s)", `{"action":"%s"}`},
	{"network", []string{"release_response"}, "(none)", nil, "let the held response through", `{"action":"%s"}`},
	{"network", []string{"assert_response_status"}, "value", []string{"value"}, "the held response status is value (a code or 2xx)", `{"action":"%s","value":"2xx"}`},

	{"history", []string{"history_back", "history_forward", "reload_page"}, "(none)", nil, "browser back / forward / reload", `{"action":"%s"}`},
	{"history", []string{"remember_location", "assert_location"}, "(none)", nil, "remember the URL / assert the page is on it again", `{"action":"%s"}`},
	{"history", []string{"view_link", "assert_link_location"}, "selector (view_link only)", nil, "view_link: remember where the same-origin link selector goes; assert_link_location: the page is there", `{"action":"%s","selector":"a.next"}`},
	{"history", []string{"mark_document", "assert_reloaded", "assert_same_document"}, "(none)", nil, "mark the loaded document / assert it was reloaded / is the same one", `{"action":"%s"}`},
	{"history", []string{"open_tab"}, "name, value (+ identity)", []string{"name"}, "open value in a second tab called name; later steps take tab: name", `{"action":"%s","name":"b","value":"/orders"}`},
	{"history", []string{"wheel", "scroll"}, "dx,dy / value=top|bottom|px (+ selector)", nil, "scroll", `{"action":"scroll","value":"bottom"}`},
	{"history", []string{"remember_scroll", "assert_scroll"}, "(selector optional)", nil, "remember the scroll position / assert it is unchanged", `{"action":"%s","selector":".list"}`},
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

func docOf(action string) (stepDoc, bool) {
	for _, d := range stepDocs {
		for _, n := range d.actions {
			if n == action {
				return d, true
			}
		}
	}
	return stepDoc{}, false
}

func groupExists(g string) bool {
	for _, sg := range stepGroups {
		if sg.name == g {
			return true
		}
	}
	return false
}

func groupNames() []string {
	var names []string
	for _, sg := range stepGroups {
		names = append(names, sg.name)
	}
	return names
}

// stepsIntro is the top of every group listing: how to name an element, how long steps wait, {{unique}}.
const stepsIntro = `Steps are objects like {"action":"fill","label":"Name","value":"Blue widget"}.
Name an element with ONE of selector (CSS) | label (field label, aria-label, placeholder or name) | text (button, link or option text). There is no "target" key. A label or text that matches several elements fails the step: use selector, or "nth":2 for the 2nd match.
wait_* wait up to 4 s until true. assert_* check once, now. goto, click, submit, press, fill, select, check wait for the page to settle.
{{unique}} in value or text is one random string per run: "value":"probe-{{unique}}@example.com".
`

// StepsText is the reply of loupe_steps: a group of actions (default basic) or one action in detail.
func StepsText(group, action string) (string, error) {
	if action != "" {
		d, ok := docOf(action)
		if !ok {
			return "", fmt.Errorf("unknown action %q%s", action, didYouMean(action, allActions()))
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s (group %s)\nkeys: %s\n%s\nexample: %s\n", action, d.group, d.keys, d.meaning, strings.ReplaceAll(d.example, "%s", action))
		if waits := waitNote(action); waits != "" {
			b.WriteString(waits + "\n")
		}
		if len(d.actions) > 1 {
			b.WriteString("same keys: " + strings.Join(d.actions, ", ") + "\n")
		}
		return b.String(), nil
	}
	if group == "" {
		group = "basic"
	}
	if !groupExists(group) {
		return "", fmt.Errorf("group must be one of: %s", strings.Join(groupNames(), ", "))
	}
	var b strings.Builder
	b.WriteString(stepsIntro)
	b.WriteString("action | keys | meaning\n")
	for _, d := range stepDocs {
		if d.group == group {
			fmt.Fprintf(&b, "%s | %s | %s\n", strings.Join(d.actions, ","), d.keys, d.meaning)
		}
	}
	var more []string
	for _, sg := range stepGroups {
		if sg.name != group {
			more = append(more, fmt.Sprintf(`{"group":%q}`, sg.name))
		}
	}
	b.WriteString("more: loupe_steps " + strings.Join(more, " ") + `; {"action":"select"} for one action in detail` + "\n")
	return b.String(), nil
}

func waitNote(action string) string {
	switch {
	case strings.HasPrefix(action, "wait_"):
		return "waits up to 4 s for the condition, then fails"
	case strings.HasPrefix(action, "assert_"):
		return "checks once, right now (it does not wait; put a wait_* step before it when the page is still changing)"
	}
	return ""
}

// keysHint lists the keys of an action for an "unknown key" message ("selector | label | text, value").
func keysHint(action string) string {
	if d, ok := docOf(action); ok {
		return strings.ReplaceAll(d.keys, "|", " | ")
	}
	return "action, selector | label | text, value, to_selector, name, dx, dy, duration_ms"
}

func needsOf(action string) ([]string, bool) {
	d, ok := docOf(action)
	return d.needs, ok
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
		action, _ := m["action"].(string)
		for _, key := range sortedKeys(m) {
			if !contains(stepKeys, key) {
				problems = append(problems, unknownKey(n, key, action))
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

// targetWords are keys that people (and models) write for "the element", which are selector, label or text here.
var targetWords = []string{"target", "element", "locator", "field", "button", "css", "query", "xpath"}

// unknownKey is the message for a key that steps do not have, with the keys the action does take.
func unknownKey(n int, key, action string) string {
	msg := fmt.Sprintf("step %d: unknown key %q", n, key)
	if action != "" {
		msg += " for " + action
	}
	switch {
	case contains(targetWords, strings.ToLower(key)):
		msg += " (did you mean selector, label or text?)"
	default:
		msg += didYouMean(key, stepKeys)
	}
	return msg + "; keys: " + keysHint(action)
}

// nthSuffix is the Playwright way to say "the 2nd match" (`.row >> nth=1`); Loupe has the nth key instead.
var nthSuffix = regexp.MustCompile(`\s*>>\s*nth=(\d+)`)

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
		case "text":
			if st.Text == "" {
				return fmt.Sprintf("step %d: %s needs text", n, st.Action)
			}
		case "position":
			if st.Position == "" {
				return fmt.Sprintf("step %d: %s needs position (escape, outside or autoscroll)", n, st.Action)
			}
		case "record":
			if st.Record == nil || st.Record.Key == "" || st.Record.Field == "" || st.Record.Target == "" || st.Record.Neighbor == "" {
				return fmt.Sprintf("step %d: %s needs record: {key, field, target, neighbor} (see loupe_steps {\"action\":%q})", n, st.Action, st.Action)
			}
		case "request":
			if st.Request == nil || st.Request.Path == "" {
				return fmt.Sprintf("step %d: %s needs request: {method, path}", n, st.Action)
			}
		}
	}
	for _, v := range []string{st.Selector, st.Label, st.Text} {
		if m := nthSuffix.FindStringSubmatch(v); m != nil {
			return fmt.Sprintf(`step %d: %q is not supported; use the "nth" key, which counts from 1: {"action":%q,"selector":"...","nth":2} takes the 2nd match`, n, strings.TrimSpace(m[0]), st.Action)
		}
	}
	if st.Nth < 0 {
		return fmt.Sprintf("step %d: nth counts from 1", n)
	}
	if st.Action == "read" && st.Value == "" && st.Selector == "" && st.Text == "" {
		return fmt.Sprintf("step %d: read needs value (a JS expression), selector or text", n)
	}
	if st.Action == "type" && st.Value == "" {
		return fmt.Sprintf("step %d: type needs value", n)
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
