package generate

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

func TestConditionWitnesses(t *testing.T) {
	field := manifest.FieldValidation{Field: "plan", Selector: "#plan", Control: "select", Options: []string{"1", "2", "3"}}
	for _, op := range []string{"==", "!=", "in", "not_in", ">", "<", ">=", "<="} {
		rule := manifest.Condition{Field: "plan", Op: op, Value: "2", Values: []string{"2"}}
		for _, off := range []int{-1, 0} {
			st, ok := conditionInput(field, manifest.Conditions{rule}, off)
			if !ok || !slices.Contains(field.Options, st.Value) {
				t.Fatalf("%s: no witness", op)
			}
			truth, known := matches(rule, st.Value, field.Control)
			if !known || truth != (off < 0) {
				t.Fatalf("%s %s", op, st.Value)
			}
		}
	}
	field.Control = "checkbox"
	for _, op := range []string{"truthy", "falsy"} {
		r := manifest.Condition{Field: "plan", Op: op}
		st, ok := conditionInput(field, manifest.Conditions{r}, -1)
		if !ok || (st.Action == "check") != (op == "truthy") {
			t.Fatal(st)
		}
	}
}

func TestAsakaOptionalContract(t *testing.T) {
	var route manifest.Route
	if err := json.Unmarshal([]byte(`{"name":"demo","path":"/","field_validation":[{"field":"plan","selector":"#plan","control":"select"},{"field":"note","control":"text","editable":true,"selector":"#note","visible":false}],"form":{},"asaka_form":{"contract":"asaka-form/1","fields":[{"name":"plan","options":["small","large"]},{"name":"note","visible_when":[{"field":"plan","op":"==","value":"large"}],"reveal":[{"action":"click","selector":"#details"}]}],"unsupported":[{"field":"rows","reason":"repeater"}]}}`), &route); err != nil {
		t.Fatal(err)
	}
	c := Build([]manifest.Route{route}, "")
	cfg, err := c.Compile("http://localhost", nil)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range cfg.Routes {
		if r.Name != "demo-note-visible-1" {
			continue
		}
		found = true
		if r.Steps[len(r.Steps)-1].Action != "assert_value" || len(r.Unsupported) == 0 {
			t.Fatal(r)
		}
		var nav bool
		for _, st := range r.Steps {
			if st.Selector == "#details" && st.Action == "click" {
				nav = true
			}
		}
		if !nav {
			t.Fatal("reveal path missing")
		}
	}
	if !found {
		t.Fatal(cfg)
	}
}

func TestUnsupportedPageRetainedAlongsideExecutableRoutes(t *testing.T) {
	pages := []manifest.Route{
		{Name: "editor", Path: "/editor", Form: &manifest.Form{Unsupported: []manifest.Unsupported{{Field: "cover", Reason: "canvas"}}}},
		{Name: "detail", Path: "/detail", FieldValidation: []manifest.FieldValidation{{Field: "memo", ID: "memo", Control: "text", Editable: true}}},
	}
	cfg, err := Build(pages, "").Compile("https://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 1 || len(cfg.UnsupportedPages["editor"]) != 1 || cfg.UnsupportedPages["editor"][0].Field != "cover" {
		t.Fatal(cfg)
	}
}
