package summary

import (
	"fmt"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
)

func TestDetailListsOnlyFailingShotsWithALimit(t *testing.T) {
	var issues []string
	for i := 0; i < 15; i++ {
		issues = append(issues, fmt.Sprintf("problem %d", i))
	}
	rep := &audit.Report{Shots: []audit.ShotResult{
		{Spec: audit.ShotSpec{Name: "ok"}, Status: "PASS", Issues: []string{"hidden"}},
		{Spec: audit.ShotSpec{Name: "bad"}, Status: "FAIL", Issues: issues},
		{Spec: audit.ShotSpec{Name: "warn"}, Status: "WARN",
			Looks:          []audit.LooksFinding{{Check: "clipped", Kind: "text", Detail: "cut off"}},
			Probe:          &audit.ProbeReport{Checks: []audit.ProbeCheck{{Target: "grid", Check: "esc cancels", Status: "FAIL", Detail: "kept"}, {Target: "grid", Check: "ok", Status: "PASS"}}},
			PageExceptions: []string{"TypeError: x"}},
	}}
	got := Detail(rep, 10)
	if strings.Contains(got, "hidden") || strings.Contains(got, "problem 10") || !strings.Contains(got, "  issue: problem 9\n  ... 5 more\n") {
		t.Fatalf("%s", got)
	}
	for _, want := range []string{"FAIL bad\n", "WARN warn\n", "  looks: clipped text: cut off\n", "  probe grid: esc cancels kept\n", "  exception: TypeError: x\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "probe grid: ok") {
		t.Fatal("passing probe checks are not findings")
	}
	if Detail(&audit.Report{Shots: []audit.ShotResult{{Status: "PASS"}}}, 10) != "" {
		t.Fatal("nothing to list")
	}
}
