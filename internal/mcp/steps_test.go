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
	table := stepsTable()
	listed := map[string]bool{}
	for _, line := range strings.Split(table, "\n")[1:] {
		for _, a := range strings.Split(strings.SplitN(line, " | ", 2)[0], ",") {
			listed[a] = true
		}
	}
	for a := range found {
		if !listed[a] {
			t.Errorf("action %q of steps.go is missing from loupe_steps", a)
		}
	}
	for a := range listed {
		if a != "" && !found[a] && !strings.HasPrefix(a, "action") && !strings.HasPrefix(a, "target") {
			t.Errorf("loupe_steps lists %q, which steps.go does not handle", a)
		}
	}
	if len(table) > 2048 {
		t.Fatalf("loupe_steps is %d bytes, the limit is 2048", len(table))
	}
}

func TestParseStepsMessages(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"typo action", `[{"action":"fill","selector":"#a","value":"x"},{"action":"clik","selector":"#b"}]`, `step 2: unknown action "clik" (did you mean "click"?)`},
		{"missing key", `[{"action":"click"}]`, `step 1: click needs selector, label or text`},
		{"missing value", `[{"action":"select","selector":"#s"}]`, `step 1: select needs value`},
		{"unknown key", `[{"action":"click","selecter":"#x"}]`, `step 1: unknown key "selecter" (did you mean "selector"?)`},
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
