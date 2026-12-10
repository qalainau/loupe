package generate

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

type recordProposal struct {
	Name     string                `json:"name"`
	Route    string                `json:"route"`
	Evidence []string              `json:"evidence"`
	Checks   manifest.RecordChecks `json:"checks"`
}

type aiPlan struct {
	Scenarios   []Scenario       `json:"scenarios"`
	RecordPlans []recordProposal `json:"record_plans"`
}

func readPlan(raw []byte) (aiPlan, error) {
	var plan aiPlan
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&plan); err != nil {
		return plan, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return plan, fmt.Errorf("expected one plan object")
	}
	if len(plan.Scenarios)+len(plan.RecordPlans) == 0 {
		return plan, fmt.Errorf("AI plan has no scenarios")
	}
	return plan, nil
}

// Include the wire shape in the context so external agents can generate typed contracts.
func recordShape(t reflect.Type) any {
	switch t.Kind() {
	case reflect.Struct:
		fields := map[string]any{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			key := strings.Split(f.Tag.Get("json"), ",")[0]
			fields[key] = recordShape(f.Type)
		}
		return fields
	case reflect.Slice:
		return []any{recordShape(t.Elem())}
	case reflect.Int:
		return "integer"
	default:
		return "string"
	}
}

func (c *Context) PlanScenarios(raw []byte, writes bool) ([]Scenario, error) {
	plan, err := readPlan(raw)
	if err != nil {
		return nil, err
	}
	if len(plan.RecordPlans) > 0 && !writes {
		return nil, fmt.Errorf("record plans require --include-action-success on disposable data")
	}
	extra := plan.Scenarios
	for _, proposal := range plan.RecordPlans {
		var p *Page
		for i := range c.Pages {
			if c.Pages[i].Name == proposal.Route {
				p = &c.Pages[i]
				break
			}
		}
		if p == nil || proposal.Name == "" || slug(proposal.Name) != proposal.Name {
			return nil, fmt.Errorf("unknown route or invalid record plan name %q", proposal.Name)
		}
		if len(proposal.Evidence) == 0 {
			return nil, fmt.Errorf("record plan requires literal source or DOM evidence")
		}
		for _, quote := range proposal.Evidence {
			found := false
			for _, src := range c.Sources {
				if strings.Contains(src, quote) {
					found = true
				}
			}
			for _, fact := range p.RecordEvidence {
				if strings.Contains(fact, quote) {
					found = true
				}
			}
			if !found || len(strings.TrimSpace(quote)) < 4 {
				return nil, fmt.Errorf("record plan %q cites unavailable evidence", proposal.Name)
			}
		}
		for _, r := range proposal.Checks.RowEdits {
			if !strings.Contains(strings.Join(proposal.Evidence, "\n"), r.Key) {
				return nil, fmt.Errorf("record plan must cite its row identity attribute %q", r.Key)
			}
		}
		before := len(extra)
		old := len(p.Notes)
		generateRecordChecks(p, &proposal.Checks, true, func(n string, m []Move) {
			extra = append(extra, Scenario{Name: slug(p.Name + "-" + proposal.Name + "-" + n), Route: p.Name, Steps: m})
		})
		if len(extra) == before || len(p.Notes) > old {
			return nil, fmt.Errorf("record plan %q has incomplete checks: %v", proposal.Name, p.Notes[old:])
		}
	}
	return extra, nil
}
