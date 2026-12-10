package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/manifest"
)

func TestMutationEvidence(t *testing.T) {
	base := audit.ShotResult{Status: "PASS", Spec: audit.ShotSpec{Steps: []manifest.Step{{Action: "click"}, {Action: "assert_value"}}}, Steps: []audit.StepResult{{OK: true}, {OK: true}, {Action: "cleanup", OK: true}}}
	for _, tc := range []struct {
		applied, failed bool
		want            string
	}{{true, true, "detected"}, {true, false, "survived"}, {false, false, "not_applied"}, {false, true, "inconclusive"}} {
		trial := base
		trial.Steps = append([]audit.StepResult(nil), base.Steps...)
		trial.Steps[0].FaultApplied = tc.applied
		trial.Steps[1] = audit.StepResult{Action: "assert_value", OK: !tc.failed}
		if tc.failed {
			trial.Steps[1].Error = "wrong value"
			trial.Status = "FAIL"
		}
		got, _ := mutationOutcome(base, trial)
		if got != tc.want {
			t.Errorf("applied=%v failed=%v: %s", tc.applied, tc.failed, got)
		}
	}
}
func TestGeneratedWorkflowReplays(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	t.Setenv("LOUPE_NO_INGEST", "1")
	temp := t.TempDir()
	good, bad := startJourneyFixtures(t, temp, "workflows")
	file := filepath.Join(temp, "journeys.yaml")
	if err := runGenerate([]string{"--url", good, "--include-action-success", "--out", file}); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Validate(file); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	opts := audit.Options{Concurrency: 2}
	cfg.ApplyToOptions(&opts, nil)
	run := func(addr, out string) *audit.Report {
		opts.BaseURL = addr
		opts.OutDir = filepath.Join(temp, out)
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		rep, err := audit.Run(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	if rep := run(good, "good"); rep.Summary.Pass != 12 {
		for _, s := range rep.Shots {
			if s.Status != "PASS" {
				t.Log(s.Spec.Name, s.Issues)
			}
		}
		t.Fatalf("healthy: %+v", rep.Summary)
	}
	failures := map[string]string{"order-ime-and-paste": "ime_commit", "order-input-order-1": "assert_same_output", "order-response-order-1": "assert_output", "order-details-return-focus": "assert_focus", "order-send-single-request": "assert_request_count", "order-save-and-reopen": "assert_value"}
	rep := run(bad, "broken")
	if rep.Summary.Fail != len(failures) {
		t.Fatalf("broken: %+v", rep.Summary)
	}
	for name, action := range failures {
		f, ok := firstFailure(rep, name)
		if !ok || f.step.Action != action {
			t.Errorf("%s: got %+v", name, f)
		}
	}
	for _, s := range rep.Shots {
		if s.Spec.Name == "order-save-and-reopen" {
			last := s.Steps[len(s.Steps)-1]
			if last.Action != "cleanup" || !last.OK {
				t.Fatal(last)
			}
		}
	}
	// An existing record matching the synthetic sample is neither evidence of persistence nor ours to delete.
	resp, err := http.PostForm(good+"/record", url.Values{"name": {"Example"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, r := range opts.RouteSpecs {
		if r.Name == "order-save-and-reopen" {
			opts.RouteSpecs = []manifest.Route{r}
			break
		}
	}
	rep = run(good, "preexisting")
	if rep.Summary.Warn != 1 || rep.Shots[0].Steps[len(rep.Shots[0].Steps)-1].Skipped == "" {
		t.Fatal(rep.Summary)
	}
	resp, err = http.Get(good + "/record")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var value string
	if err = json.NewDecoder(resp.Body).Decode(&value); err != nil || value != "Example" {
		t.Fatalf("pre-existing record: %q %v", value, err)
	}
}
func TestReducedYAMLPreservesReferences(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	raw := "url: \"${APP_URL}\"\nroutes:\n  - name: route\n    path: /\n    steps:\n      - {action: fill, value: before}\n      - {action: assert_value, value: '$$val'}\n"
	if err := os.WriteFile(src, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeReduced(src, dest, 0, []int{1}, true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dest)
	if err != nil || !strings.Contains(string(b), "${APP_URL}") || !strings.Contains(string(b), "$$val") || strings.Contains(string(b), "before") {
		t.Fatal(string(b), err)
	}
	if err := writeReduced(src, dest, 0, []int{0}, true); !os.IsExist(err) {
		t.Fatal("existing replay overwritten", err)
	}
}

func startJourneyFixtures(t *testing.T, temp, suite string) (string, string) {
	t.Helper()
	binary := filepath.Join(temp, "fixture")
	if out, err := exec.Command("go", "build", "-o", binary, "../../testdata/"+suite).CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v: %s", err, out)
	}
	start := func(broken bool) string {
		args := []string{"--listen", "127.0.0.1:0"}
		if broken {
			args = append(args, "--broken")
		}
		proc := exec.CommandContext(t.Context(), binary, args...)
		stdout, err := proc.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		proc.Stderr = os.Stderr
		if err = proc.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { proc.Process.Kill(); proc.Wait() })
		s := bufio.NewScanner(stdout)
		if !s.Scan() {
			t.Fatal("fixture failed to bind")
		}
		return s.Text()
	}
	return start(false), start(true)
}
