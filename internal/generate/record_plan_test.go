package generate

import (
	"github.com/qalainau/loupe/internal/manifest"
	"testing"
)

func TestSourceInferredRecordPlan(t *testing.T) {
	c := BuildWithActionSuccess([]manifest.Route{{Name: "stock", Path: "/stock", Form: &manifest.Form{RecordEvidence: []string{"tr data-record-id=A"}}}}, "edit after sort", true)
	raw := []byte(`{"record_plans":[{"route":"stock","name":"sort","evidence":["data-record-id=A"],"checks":{"row_edits":[{"rows":"tr","key":"data-record-id","field":"input","target":"A","neighbor":"B","value":"80","before_edit":[{"action":"click","selector":"#sort"}],"save":"#save","saved":"#saved","reopen":"/stock"}]}}]}`)
	if _, err := c.PlanScenarios(raw, false); err == nil {
		t.Fatal("accepted writes without opt-in")
	}
	flows, err := c.PlanScenarios(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := c.Compile("http://localhost", flows)
	if err != nil {
		t.Fatal(err)
	}
	r := cfg.Routes[len(cfg.Routes)-1]
	if !r.SideEffects || r.Steps[len(r.Steps)-1].Action != "assert_records" {
		t.Fatal(r)
	}
	c.Pages[0].RecordEvidence = nil
	if _, err := c.PlanScenarios(raw, true); err == nil {
		t.Fatal("accepted missing evidence")
	}
}
