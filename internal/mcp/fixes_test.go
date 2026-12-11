package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectShowsValuesTablesAndSharedLabels(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	text, isErr := call(t, "loupe_inspect", `{"url":"`+srv.URL+`","route":"/list"}`)
	if isErr {
		t.Fatal(text)
	}
	for _, want := range []string{
		`Search (2 of 2; add "nth": 2) | search | no | - | - | #q`,
		`Search (1 of 2; add "nth": 1) | text | no | - | - | [aria-label="Search"]`,
		`Plan | select (listbox) | no | - | Basic | #plan`,
		"table (2 rows on the page): Name | Qty",
		"  row 1: Alpha | 3",
		"  row 2: Beta | 7",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Plan | unknown") {
		t.Errorf("the listbox trigger must be a field, not a button:\n%s", text)
	}
	if len(text) > 4096 {
		t.Fatalf("%d bytes", len(text))
	}
	only, _ := call(t, "loupe_inspect", `{"url":"`+srv.URL+`","route":"/list","section":"table"}`)
	if !strings.Contains(only, "row 1: Alpha") || strings.Contains(only, "fields (") {
		t.Fatal(only)
	}
}

func TestTryFailsOnASharedLabelAndPassesWithASelector(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	fail, _ := call(t, "loupe_try", `{"url":"`+srv.URL+`","route":"/list","steps":[{"action":"fill","label":"Search","value":"x"}]}`)
	if !strings.HasPrefix(fail, `FAIL at step 1 (fill label:Search): label "Search" matches 2 controls: `) || !strings.Contains(fail, "use selector") {
		t.Fatal(fail)
	}
	pass, _ := call(t, "loupe_try", `{"url":"`+srv.URL+`","route":"/list","steps":[{"action":"fill","selector":"#q","value":"x"},{"action":"assert_value","selector":"#q","value":"x"}]}`)
	if !strings.HasPrefix(pass, "PASS (2 steps)") {
		t.Fatal(pass)
	}
	unknown, isErr := call(t, "loupe_try", `{"url":"`+srv.URL+`","route":"/list","steps":[{"action":"fill","target":"#q","value":"x"}]}`)
	if !isErr || !strings.Contains(unknown, `unknown key "target" for fill (did you mean selector, label or text?); keys: selector | label | text, value`) {
		t.Fatal(unknown)
	}
}

func TestCheckListsScenariosAndSaveSaysWhatItSaved(t *testing.T) {
	srv := browserServer(t)
	inCleanDir(t)
	path := filepath.Join(t.TempDir(), "loupe.yaml")
	if err := os.WriteFile(path, []byte("url: "+srv.URL+"\nroutes:\n  - name: home\n    path: /\n    steps:\n      - action: snap\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saved, isErr := call(t, "loupe_save", `{"config":`+jsonString(path)+`,"route":"/form","name":"name keeps input","steps":[{"action":"fill","selector":"#name","value":"Ada"}]}`)
	if isErr || !strings.HasPrefix(saved, `saved "name-keeps-input" on /form: appended `) || !strings.HasSuffix(saved, "lines (loupe.yaml now has 2 scenarios)") {
		t.Fatalf("%v %s", isErr, saved)
	}
	check, isErr := call(t, "loupe_check", `{"config":`+jsonString(path)+`,"dark":false,"mobile":false}`)
	lines := strings.Split(check, "\n")
	if isErr || len(lines) < 3 || !strings.HasPrefix(lines[1], "PASS ") || lines[2] != "scenarios: 2 ran (2 passed)" {
		t.Fatalf("%v %s", isErr, check)
	}
	detail, _ := call(t, "loupe_check", `{"config":`+jsonString(path)+`,"detail":"scenarios","dark":false,"mobile":false}`)
	if !strings.Contains(detail, "scenarios:\nPASS  home\nPASS  name-keeps-input\n") {
		t.Fatal(detail)
	}
	bad, isErr := call(t, "loupe_check", `{"config":`+jsonString(path)+`,"detail":"all"}`)
	if !isErr || !strings.Contains(bad, `"failed"`) || !strings.Contains(bad, `"scenarios"`) {
		t.Fatal(bad)
	}
}
