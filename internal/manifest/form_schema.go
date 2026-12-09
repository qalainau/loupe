package manifest

import (
	"encoding/json"
	"fmt"
)

// ObjectSchema captures literal JSON Schema field constraints used to choose synthetic inputs.
// Unrepresented combinators and application-specific validation still require a runtime test.
type ObjectSchema struct {
	Type       json.RawMessage         `json:"type,omitempty"`
	Properties map[string]ObjectSchema `json:"properties,omitempty"`
	Required   []string                `json:"required,omitempty"`
	Format     string                  `json:"format,omitempty"`
	MinLength  *int                    `json:"minLength,omitempty"`
	MaxLength  *int                    `json:"maxLength,omitempty"`
	Minimum    *json.Number            `json:"minimum,omitempty"`
	Maximum    *json.Number            `json:"maximum,omitempty"`
}

// Boolean schemas contain no field-level samples. Keep decoding sibling properties.
func (s *ObjectSchema) UnmarshalJSON(b []byte) error {
	if string(b) == "true" || string(b) == "false" {
		*s = ObjectSchema{}
		return nil
	}
	type plain ObjectSchema
	return json.Unmarshal(b, (*plain)(s))
}

func (s ObjectSchema) FieldRules() map[string][]string {
	rules := map[string][]string{}
	s.collect("", rules)
	return rules
}
func (s ObjectSchema) collect(prefix string, rules map[string][]string) {
	for key, f := range s.Properties {
		name := prefix + key
		var hints []string
		for _, k := range s.Required {
			if k == key {
				hints = append(hints, "required")
				break
			}
		}
		switch string(f.Type) {
		case `"integer"`:
			hints = append(hints, "integer")
		case `"number"`:
			hints = append(hints, "numeric")
		}
		if f.Format == "email" {
			hints = append(hints, "email")
		}
		if f.MinLength != nil {
			hints = append(hints, fmt.Sprintf("minlength:%d", *f.MinLength))
		}
		if f.MaxLength != nil {
			hints = append(hints, fmt.Sprintf("maxlength:%d", *f.MaxLength))
		}
		if f.Minimum != nil {
			hints = append(hints, "min:"+f.Minimum.String())
		}
		if f.Maximum != nil {
			hints = append(hints, "max:"+f.Maximum.String())
		}
		if len(hints) > 0 {
			rules[name] = hints
		}
		f.collect(name+".", rules)
	}
}
