package generate

import (
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

func TestWizardAndAIPlans(t *testing.T) {
	field := manifest.FieldValidation{ID: "sku", Field: "data.sku", Control: "text", Editable: true, BrowserAttributes: map[string]string{"required": "true", "maxlength": "4"}}
	page := manifest.Route{Name: "create", Path: "/create", FieldValidation: []manifest.FieldValidation{field}, Form: &manifest.Form{Wizards: []manifest.Wizard{{ID: "wizard", Start: 1, Steps: []manifest.WizardStep{{ID: "one", Fields: []string{"data.sku"}}, {ID: "two"}}}}}}
	c := Build([]manifest.Route{page}, "Revise the SKU")
	cfg, err := c.Compile("http://localhost", nil)
	if err != nil {
		t.Fatal(err)
	}
	var retry, back, boundary bool
	for _, r := range cfg.Routes {
		retry = retry || strings.Contains(r.Name, "correct-and-retry")
		back = back || strings.Contains(r.Name, "return")
		boundary = boundary || strings.Contains(r.Name, "maxlength")
	}
	if !retry || !back || !boundary {
		t.Fatal(cfg.Routes)
	}
	for _, s := range []Scenario{
		{Name: "unknown-route", Route: "missing", Steps: []Move{{"assert_value", "data.sku", "A"}}},
		{Name: "made-up-control", Route: "create", Steps: []Move{{"assert_value", "bogus", "A"}}},
		{Name: "no-oracle", Route: "create", Steps: []Move{{"fill", "data.sku", "A"}}},
		{Name: "invalid-action", Route: "create", Steps: []Move{{"eval", "data.sku", "A"}}},
	} {
		if _, err = c.Compile("http://localhost", []Scenario{s}); err == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
	if _, err = DecodePlan([]byte(`{"scenarios":[]} {}`)); err == nil {
		t.Fatal("accepted trailing JSON")
	}
}

func TestSamplesRespectServerAndBrowserRules(t *testing.T) {
	for _, tc := range []struct {
		f    manifest.FieldValidation
		want string
	}{
		{manifest.FieldValidation{Control: "email", BrowserAttributes: map[string]string{"minlength": "4", "maxlength": "5"}}, "aa@b"},
		{manifest.FieldValidation{Control: "text", Rules: []string{"integer", "min:100", "max:999"}}, "100"},
		{manifest.FieldValidation{Control: "text", Rules: []string{"email", "maxlength:4"}}, "a@b"},
	} {
		if got := sample(tc.f); got != tc.want {
			t.Errorf("%v: got %q want %q", tc.f, got, tc.want)
		}
	}
	if got := alignedMax(map[string]string{"min": "1", "max": "10", "step": "2"}); got != "9" {
		t.Errorf("maximum allowed number %s", got)
	}
}
