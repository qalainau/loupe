package mcp

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every action that the runner's switch handles must be in the cheat sheet.
func TestStepsTableListsEveryAction(t *testing.T) {
	src, err := os.ReadFile("../audit/steps.go")
	if err != nil {
		t.Fatal(err)
	}
	caseLine := regexp.MustCompile(`(?m)^\t\tcase ("[a-z_]+"(?:, "[a-z_]+")*):`)
	quoted := regexp.MustCompile(`"([a-z_]+)"`)
	found := map[string]bool{}
	for _, m := range caseLine.FindAllStringSubmatch(string(src), -1) {
		for _, q := range quoted.FindAllStringSubmatch(m[1], -1) {
			found[q[1]] = true
		}
	}
	if len(found) < 90 {
		t.Fatalf("only %d actions read from steps.go: the pattern no longer matches", len(found))
	}
	listed := map[string]bool{}
	for _, g := range groupNames() {
		table, err := StepsText(g, "")
		if err != nil {
			t.Fatal(err)
		}
		if g == "basic" && len(table) > 2560 {
			t.Errorf("the default loupe_steps is %d bytes, the limit is 2560", len(table))
		}
		if !strings.Contains(table, "more: loupe_steps ") {
			t.Errorf("group %s does not say how to get the rest", g)
		}
		for _, line := range strings.Split(table, "\n") {
			parts := strings.Split(line, " | ")
			if len(parts) < 3 || strings.HasPrefix(line, "action |") || strings.HasPrefix(line, "Name an element") || strings.HasPrefix(line, "wait_*") {
				continue
			}
			for _, a := range strings.Split(parts[0], ",") {
				listed[a] = true
			}
		}
	}
	for a := range found {
		if !listed[a] {
			t.Errorf("action %q of steps.go is missing from loupe_steps", a)
		}
	}
	for a := range listed {
		if !found[a] {
			t.Errorf("loupe_steps lists %q, which steps.go does not handle", a)
		}
	}
}

// Every action explains itself, and its example is a step that passes the check before a run.
func TestEveryActionHasAnExampleThatParses(t *testing.T) {
	for _, d := range stepDocs {
		for _, a := range d.actions {
			text, err := StepsText("", a)
			if err != nil || !strings.Contains(text, "example: ") || !strings.Contains(text, "keys: ") {
				t.Fatalf("%s: %v %q", a, err, text)
			}
			example := strings.TrimSpace(strings.SplitN(text, "example: ", 2)[1])
			example = strings.SplitN(example, "\n", 2)[0]
			steps, problems := parseSteps(json.RawMessage("[" + example + "]"))
			if len(problems) > 0 || len(steps) != 1 {
				t.Errorf("%s: example %s: %v", a, example, problems)
			}
		}
	}
	if _, err := StepsText("nope", ""); err == nil || !strings.Contains(err.Error(), "basic, forms, records, network, history") {
		t.Fatalf("%v", err)
	}
	if _, err := StepsText("", "clik"); err == nil || !strings.Contains(err.Error(), `did you mean "click"`) {
		t.Fatalf("%v", err)
	}
}

func TestStepsExplainsTargetKeysAndWaiting(t *testing.T) {
	text, _ := StepsText("", "")
	for _, want := range []string{"selector|label|text", "There is no \"target\" key", "wait_*", "assert_*", "{{unique}}", `"label":"Name"`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(strings.SplitN(text, "action | keys", 2)[1], "target") {
		t.Errorf("the table must not use target as a key name:\n%s", text)
	}
	detail, _ := StepsText("", "select")
	if !strings.Contains(detail, `"label":"Brand"`) || len(detail) > 700 {
		t.Fatal(detail)
	}
}

func TestParseStepsMessages(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"typo action", `[{"action":"fill","selector":"#a","value":"x"},{"action":"clik","selector":"#b"}]`, `step 2: unknown action "clik" (did you mean "click"?)`},
		{"missing key", `[{"action":"click"}]`, `step 1: click needs selector, label or text`},
		{"missing value", `[{"action":"select","selector":"#s"}]`, `step 1: select needs value`},
		{"unknown key", `[{"action":"click","selecter":"#x"}]`, `step 1: unknown key "selecter" for click (did you mean "selector"?); keys: selector | label | text`},
		{"target key", `[{"action":"fill","target":"#x","value":"a"}]`, `step 1: unknown key "target" for fill (did you mean selector, label or text?); keys: selector | label | text, value`},
		{"unknown key without action", `[{"target":"#x"}]`, `step 1: unknown key "target" (did you mean selector, label or text?); keys: action,`},
		{"record needed", `[{"action":"remember_records","selector":".r"}]`, `step 1: remember_records needs record:`},
		{"request needed", `[{"action":"lose_response"}]`, `step 1: lose_response needs request:`},
		{"type needs value", `[{"action":"type"}]`, `step 1: type needs value`},
		{"no action", `[{"selector":"#x"}]`, `step 1: action is missing`},
		{"not a list", `"action: click"`, `steps must be a list`},
		{"bad yaml", `"- action: [click"`, `steps are not valid YAML`},
		{"empty", `[]`, `steps is empty`},
		{"far from any action", `[{"action":"zzzzzz"}]`, `step 1: unknown action "zzzzzz"`},
	}
	for _, c := range cases {
		steps, problems := parseSteps(json.RawMessage(c.in))
		if steps != nil || len(problems) == 0 || !strings.Contains(problems[0], c.want) {
			t.Errorf("%s: steps=%v problems=%v, want %q", c.name, steps, problems, c.want)
		}
	}
	if _, problems := parseSteps(json.RawMessage(`[{"action":"zzzzzz"}]`)); strings.Contains(problems[0], "did you mean") {
		t.Errorf("no suggestion expected for a word that is far from every action: %v", problems)
	}
}

func TestParseStepsAcceptsYAMLAndJSON(t *testing.T) {
	yamlSteps, problems := parseSteps(json.RawMessage(`"- action: fill\n  selector: '#name'\n  value: Ada\n- action: assert_value\n  selector: '#name'\n  value: Ada\n"`))
	if len(problems) > 0 || len(yamlSteps) != 2 || yamlSteps[0].Value != "Ada" {
		t.Fatalf("%v %v", yamlSteps, problems)
	}
	jsonSteps, problems := parseSteps(json.RawMessage(`[{"action":"fill","selector":"#name","value":"Ada"},{"action":"snap","name":"x"},{"action":"drag","selector":"#a","dx":5}]`))
	if len(problems) > 0 || len(jsonSteps) != 3 || jsonSteps[2].DX != 5 {
		t.Fatalf("%v %v", jsonSteps, problems)
	}
	wrapped, problems := parseSteps(json.RawMessage(`"steps:\n  - action: snap\n"`))
	if len(problems) > 0 || len(wrapped) != 1 {
		t.Fatalf("%v %v", wrapped, problems)
	}
}

func TestValidateScenarioRoute(t *testing.T) {
	if _, err := validateScenario("shop", json.RawMessage(`[{"action":"snap"}]`)); err == nil || !strings.Contains(err.Error(), "must start with /") {
		t.Fatalf("%v", err)
	}
	if _, err := validateScenario("", json.RawMessage(`[{"action":"snap"}]`)); err == nil {
		t.Fatal("an empty route should be refused")
	}
}
