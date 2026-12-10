package manifest

import (
	"bytes"
	"encoding/json"
)

type Unsupported struct {
	Field  string `json:"field,omitempty" yaml:"field,omitempty"`
	Reason string `json:"reason" yaml:"reason"`
}

type Condition struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
}

type Conditions []Condition

// One condition and an AND-list have the same meaning across form adapters.
func (cs *Conditions) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '{' {
		var c Condition
		if err := json.Unmarshal(b, &c); err != nil {
			return err
		}
		*cs = Conditions{c}
		return nil
	}
	return json.Unmarshal(b, (*[]Condition)(cs))
}

type RequestMatch struct {
	Method string `json:"method,omitempty" yaml:"method,omitempty"`
	Path   string `json:"path,omitempty" yaml:"path,omitempty"`
}

type ActionOutcome struct {
	Request         *RequestMatch `json:"request,omitempty"`
	ClosesDialog    *bool         `json:"closes_dialog,omitempty"`
	SendsRequest    *bool         `json:"sends_request,omitempty"`
	KeepsFormValues *bool         `json:"keeps_form_values,omitempty"`
	Reloads         *bool         `json:"reloads,omitempty"`
	Flash           *bool         `json:"flash,omitempty"`
	FlashSelector   string        `json:"flash_selector,omitempty"`
	SideEffects     *bool         `json:"side_effects,omitempty"`
}

// Read the first Asaka contract as well as the framework-independent form keys.
// Explicit common keys take precedence when both are present.
func (r *Route) UnmarshalJSON(b []byte) error {
	type plain Route
	var wire struct {
		plain
		Asaka *struct {
			Contract string `json:"contract"`
			Fields   []struct {
				Name         string     `json:"name"`
				VisibleWhen  Conditions `json:"visible_when"`
				RequiredWhen Conditions `json:"required_when"`
				DisabledWhen Conditions `json:"disabled_when"`
				Options      []string   `json:"options"`
				Reveal       []Step     `json:"reveal"`
				NotEditable  bool       `json:"not_editable"`
				Required     bool       `json:"required"`
			} `json:"fields"`
			Actions     []FormAction  `json:"actions"`
			Unsupported []Unsupported `json:"unsupported"`
		} `json:"asaka_form"`
	}
	if err := json.Unmarshal(b, &wire); err != nil {
		return err
	}
	*r = Route(wire.plain)
	a := wire.Asaka
	if a == nil || a.Contract != "asaka-form/1" {
		return nil
	}
	if r.Form == nil {
		r.Form = &Form{}
	}
	if r.Form.Unsupported == nil {
		r.Form.Unsupported = a.Unsupported
	}
	if r.Form.Paths == nil {
		r.Form.Paths = map[string][]Step{}
	}
	for _, f := range a.Fields {
		if _, ok := r.Form.Paths[f.Name]; !ok && len(f.Reveal) > 0 {
			r.Form.Paths[f.Name] = f.Reveal
		}
		for i := range r.FieldValidation {
			v := &r.FieldValidation[i]
			if v.Field != f.Name {
				continue
			}
			if v.VisibleWhen == nil {
				v.VisibleWhen = f.VisibleWhen
			}
			if v.RequiredWhen == nil {
				v.RequiredWhen = f.RequiredWhen
			}
			if v.DisabledWhen == nil {
				v.DisabledWhen = f.DisabledWhen
			}
			if v.Options == nil {
				v.Options = f.Options
			}
			v.ReadOnly = v.ReadOnly || f.NotEditable
			v.AlwaysRequired = v.AlwaysRequired || f.Required
		}
	}
	for _, a := range a.Actions {
		for i := range r.Form.Actions {
			v := &r.Form.Actions[i]
			if v.Name == a.Name {
				if v.Cancel == nil {
					v.Cancel = a.Cancel
				}
				if v.Success == nil {
					v.Success = a.Success
				}
			}
		}
	}
	return nil
}
