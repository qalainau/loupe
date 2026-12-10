package manifest

// AttachRenderedForm connects legacy field contracts with selectors and navigation
// paths from Chrome. A framework field keeps its name throughout the generated YAML.
func (r *Route) AttachRenderedForm(actual Route) {
	r.Path = actual.Path
	// Preserve declared workflow contracts while supplementing missing metadata from HTML.
	if r.Form != nil && actual.Form != nil {
		r.Form.RecordEvidence = append(r.Form.RecordEvidence, actual.Form.RecordEvidence...)
		if r.Form.RecordChecks == nil {
			r.Form.RecordChecks = actual.Form.RecordChecks
		}
		for _, u := range actual.Form.Unsupported {
			if u.Field == "record identity" {
				r.Form.Unsupported = append(r.Form.Unsupported, u)
			}
		}
		if r.Form.HistoryChecks == nil {
			r.Form.HistoryChecks = actual.Form.HistoryChecks
		}
		if r.Form.Outputs == nil {
			r.Form.Outputs = actual.Form.Outputs
		}
		if r.Form.TabOrder == nil {
			r.Form.TabOrder = actual.Form.TabOrder
		}
		if r.Form.OrderChecks == nil {
			names := map[string]string{}
			for _, dom := range actual.FieldValidation {
				for _, field := range r.FieldValidation {
					if dom.Selector != "" && dom.Selector == field.Selector || dom.Binding != "" && (dom.Binding == field.Binding || dom.Binding == field.Field || dom.Binding == field.ID) {
						names[dom.Field] = field.Field
						break
					}
				}
			}
			for _, check := range actual.Form.OrderChecks {
				check.Fields = append([]string(nil), check.Fields...)
				for i, n := range check.Fields {
					if field, ok := names[n]; ok {
						check.Fields[i] = field
					}
				}
				r.Form.OrderChecks = append(r.Form.OrderChecks, check)
			}
		}
	}
	if r.Form != nil && len(r.FieldValidation) > 0 {
		if actual.Form != nil {
			r.Form.Exploration = actual.Form.Exploration
		}
		return
	}
	if r.Form == nil {
		r.Form = actual.Form
	} else if actual.Form != nil {
		r.Form.Exploration = actual.Form.Exploration
		if r.Form.Wizards == nil {
			r.Form.Wizards = actual.Form.Wizards
		}
		if r.Form.Actions == nil {
			r.Form.Actions = actual.Form.Actions
		}
	}
	if r.Form != nil {
		for _, dom := range actual.FieldValidation {
			if dom.Binding == "" {
				continue
			}
			if path, ok := r.Form.Paths[dom.Binding]; ok {
				if _, set := r.Form.Paths[dom.Field]; !set {
					r.Form.Paths[dom.Field] = path
				}
			}
		}
	}
	if len(r.FieldValidation) == 0 {
		r.FieldValidation = actual.FieldValidation
		return
	}
	for _, dom := range actual.FieldValidation {
		matched := false
		for i := range r.FieldValidation {
			f := &r.FieldValidation[i]
			if !(f.Selector != "" && f.Selector == dom.Selector || dom.Binding != "" && (dom.Binding == f.Binding || dom.Binding == f.Field || dom.Binding == f.ID) || f.Field == dom.Field) {
				continue
			}
			matched = true
			if f.Selector == "" {
				f.Selector = dom.Selector
			}
			if f.Control == "" {
				f.Control = dom.Control
			}
			if f.Binding == "" {
				f.Binding = dom.Binding
			}
			if f.Visible == nil {
				f.Visible = dom.Visible
			}
			if f.BrowserAttributes == nil {
				f.BrowserAttributes = dom.BrowserAttributes
			}
			if f.Options == nil {
				f.Options = dom.Options
			}
			if f.Label == "" {
				f.Label = dom.Label
			}
			if r.Form != nil && dom.Field != f.Field {
				if g := r.Form.Exploration; g != nil {
					if path, ok := g.Paths[dom.Field]; ok {
						g.Paths[f.Field] = path
						delete(g.Paths, dom.Field)
					}
				}
				for _, w := range r.Form.Wizards {
					for _, step := range w.Steps {
						for j, name := range step.Fields {
							if name == dom.Field {
								step.Fields[j] = f.Field
							}
						}
					}
				}
			}
			break
		}
		if !matched {
			r.FieldValidation = append(r.FieldValidation, dom)
		}
	}
}
