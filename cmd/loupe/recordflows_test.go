package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
)

func TestRecordFlowsAgainstIndependentApps(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	t.Setenv("LOUPE_NO_INGEST", "1")
	dir := t.TempDir()
	good, broken := startJourneyFixtures(t, dir, "recordflows")
	binary := filepath.Join(dir, "loupe")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v: %s", err, out)
	}
	run := func(t *testing.T, wantExit int, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if cmd.ProcessState.ExitCode() != wantExit {
			var stderr []byte
			if exit != nil {
				stderr = exit.Stderr
			}
			t.Fatalf("%v: got exit %d, expected %d\n%s\n%s", args, cmd.ProcessState.ExitCode(), wantExit, stderr, out)
		}
		return out
	}

	cfg := filepath.Join(dir, "loupe.yaml")
	run(t, 0, "generate", "--url", good, "--include-action-success", "--out", cfg)
	run(t, 0, "validate", "--config", cfg)

	faults := map[string]string{
		"inventory-row-edit-1":                  "click",
		"tasks-drag-cancel-1-escape":            "drag_cancel",
		"tasks-drag-cancel-1-outside":           "drag_cancel",
		"tasks-drag-cancel-1-autoscroll":        "drag_cancel",
		"copies-equivalent-action-1-3-keyboard": "press",
		"dispatch-validation-recovery-1":        "click",
		"drafts-autosave-switch-1":              "click",
		"files-upload-replace-1":                "attach_image",
		"files-upload-cancel-1":                 "click",
	}
	for _, tc := range []struct {
		name, url string
		broken    bool
		exit      int
	}{{"healthy", good, false, 0}, {"regressions", broken, true, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(dir, tc.name)
			run(t, tc.exit, "check", "--fresh", "--url", tc.url, "--config", cfg, "--out", out, "--concurrency", "3", "--timeout", "160")
			file := filepath.Join(out, "report.json")
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var rep audit.Report
			if err := json.Unmarshal(raw, &rep); err != nil {
				t.Fatal(err)
			}
			var evidence struct{ Operations []operationEvidence }
			if err := json.Unmarshal(run(t, 0, "coverage", "--report", file), &evidence); err != nil {
				t.Fatal(err)
			}
			n := 0
			if tc.broken {
				n = len(faults)
			}
			if rep.Summary.Total != 11 || rep.Summary.Pass != 11-n || rep.Summary.Fail != n || rep.Summary.Warn != 0 {
				t.Fatalf("unexpected results: %+v", rep.Summary)
			}
			for _, shot := range rep.Shots {
				fault, shouldFail := faults[shot.Spec.Name]
				if shot.Spec.Name == "inventory-row-edit-1" {
					if len(shot.Steps) == 0 {
						t.Fatal("record edit did not run")
					}
					last := shot.Steps[len(shot.Steps)-1]
					if last.Action != "assert_records" || last.OK == tc.broken {
						t.Errorf("full record comparison missing or incorrect: %+v", last)
					}
				}
				if tc.broken && shouldFail {
					if shot.Status != "FAIL" || !slices.ContainsFunc(evidence.Operations, func(row operationEvidence) bool {
						return row.Route == shot.Spec.Name && row.Action == fault && row.Outcome == "assertion_failed"
					}) {
						t.Errorf("%s: wrong result or missing evidence for %s: %v", shot.Spec.Name, fault, shot.Issues)
					}
				} else if shot.Status != "PASS" {
					t.Errorf("%s: %s %v", shot.Spec.Name, shot.Status, shot.Issues)
				}
			}
			verifyRecordFlowState(t, tc.url, tc.broken)
		})
	}
}

// The data store is independent of the browser's success banners and DOM state.
func verifyRecordFlowState(t *testing.T, base string, broken bool) {
	t.Helper()
	res, err := http.Get(base + "/state")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var state struct {
		Rows        map[string]string
		Copies      map[string][]string
		Validation  []struct{ Code, Memo string }
		Autosave    map[string]string
		Uploads     []string
		Attachments map[string][]string
	}
	if err := json.NewDecoder(res.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	lastRow, second := "Birch", "Draft B"
	count, keyboardCopies := 1, 1
	wantFiles := []string{"", "loupe-b.png"}
	if broken {
		lastRow, second = "Cedar", "Revised A"
		count, keyboardCopies = 2, 2
		wantFiles = []string{"loupe-a.png", "loupe-a.png"}
	}
	if state.Rows["A"] != "Cedar" || state.Rows["B"] != "Pine" || state.Rows["E"] != lastRow || state.Autosave["first"] != "Revised A" || state.Autosave["second"] != second {
		t.Errorf("records: rows %v; drafts %v", state.Rows, state.Autosave)
	}
	if len(state.Validation) != count {
		t.Errorf("expected %d validation records, got %v", count, state.Validation)
	} else {
		last := state.Validation[count-1]
		if last.Code != "QA-42" || last.Memo != "Keep note" || (broken && state.Validation[0].Code != "QA-4") {
			t.Errorf("unexpected recovered values: %v", state.Validation)
		}
	}
	for variant, expected := range map[string]int{"toolbar": 1, "menu": 1, "keyboard": keyboardCopies} {
		if copies := state.Copies[variant]; len(copies) != expected || slices.ContainsFunc(copies, func(s string) bool { return s != "Sample item" }) {
			t.Errorf("%s copies: %v", variant, copies)
		}
	}
	sort.Strings(state.Uploads)
	if !slices.Equal(state.Uploads, []string{"loupe-a.png", "loupe-a.png", "loupe-b.png"}) {
		t.Errorf("files received by the shared upload endpoint: %v", state.Uploads)
	}
	var files []string
	for _, names := range state.Attachments {
		switch len(names) {
		case 0:
			files = append(files, "")
		case 1:
			files = append(files, names[0])
		default:
			t.Errorf("unexpected attachment list: %v", names)
		}
	}
	sort.Strings(files)
	if !slices.Equal(files, wantFiles) {
		t.Errorf("persisted attachment sets: got %q, want %q", files, wantFiles)
	}
}
