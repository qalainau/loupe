package manifest

import "testing"

func TestRenderedFieldRetainsContractAndNavigation(t *testing.T) {
	r := Route{FieldValidation: []FieldValidation{{Field: "plan", Editable: false, VisibleWhen: Conditions{{Field: "paid", Op: "truthy"}}}}}
	r.AttachRenderedForm(Route{Path: "/order", FieldValidation: []FieldValidation{{Field: "#plan", Binding: "plan", Selector: "#plan", Control: "select", Options: []string{"basic", "pro"}}}, Form: &Form{Wizards: []Wizard{{Steps: []WizardStep{{Fields: []string{"#plan"}}}}}, Exploration: &Exploration{Paths: map[string][]Step{"#plan": {{Action: "click", Selector: "#tab"}}}}}})
	if len(r.FieldValidation) != 1 || r.FieldValidation[0].VisibleWhen[0].Field != "paid" || r.FieldValidation[0].Selector != "#plan" || r.FieldValidation[0].Editable || len(r.FieldValidation[0].Options) != 2 {
		t.Fatal(r.FieldValidation)
	}
	if r.Form.Wizards[0].Steps[0].Fields[0] != "plan" || len(r.Form.Exploration.Paths["plan"]) != 1 {
		t.Fatal(r.Form)
	}
}
