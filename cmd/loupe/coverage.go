package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/manifest"
)

type operationEvidence struct {
	Route      string   `json:"route"`
	Step       int      `json:"step"`
	Action     string   `json:"action"`
	Target     string   `json:"target,omitempty"`
	Executed   bool     `json:"executed"`
	Outcome    string   `json:"outcome"`
	Assertions []int    `json:"assertions,omitempty"`
	Detected   []string `json:"detected_faults,omitempty"`
}

func interaction(action string) bool {
	switch action {
	case "drag_cancel", "attach_image", "click", "right_click", "dblclick", "drag", "wheel", "scroll", "submit", "press", "fill", "type", "select", "check", "uncheck", "paste", "ime_commit", "history_back", "history_forward", "reload_page", "goto", "revisit", "select_all":
		return true
	}
	return false
}
func assertion(a string) bool {
	return strings.HasPrefix(a, "assert_") || strings.HasPrefix(a, "wait_") || a == "stays"
}
func related(op, check manifest.Step) bool {
	if op.Outcome != "" || check.Outcome != "" {
		return op.Outcome != "" && op.Outcome == check.Outcome
	}
	if op.Tab != check.Tab {
		return false
	}
	switch op.Action {
	case "fill", "type", "ime_commit", "paste", "select", "press":
		return op.Selector != "" && op.Selector == check.Selector && slices.Contains([]string{"assert_value", "assert_valid", "assert_invalid", "assert_focus"}, check.Action)
	case "check", "uncheck":
		return op.Selector != "" && op.Selector == check.Selector && (check.Action == "assert_checked" || check.Action == "assert_unchecked")
	case "history_back", "history_forward", "reload_page":
		return check.Action == "assert_location" || check.Action == "assert_link_location" || check.Action == "assert_scroll"
	}
	return false
}
func coverage(rep audit.Report, mut []mutationResult) []operationEvidence {
	rows := []operationEvidence{}
	for _, shot := range rep.Shots {
		for i, op := range shot.Spec.Steps {
			if !interaction(op.Action) {
				continue
			}
			row := operationEvidence{Route: shot.Spec.Name, Step: i + 1, Action: op.Action, Target: op.Selector, Outcome: "not_executed"}
			if i < len(shot.Steps) {
				step := shot.Steps[i]
				row.Executed = step.OK && step.Skipped == ""
				if row.Executed {
					row.Outcome = "unspecified"
				} else if step.Error != "" {
					row.Outcome = "operation_failed"
				}
			}
			if row.Executed {
				for j := i + 1; j < len(shot.Spec.Steps) && j < len(shot.Steps); j++ {
					c := shot.Spec.Steps[j]
					if c.Tab != op.Tab && op.Outcome == "" {
						continue
					}
					if interaction(c.Action) && op.Outcome == "" {
						break
					}
					if !assertion(c.Action) || shot.Steps[j].Skipped != "" {
						continue
					}
					if related(op, c) {
						row.Assertions = append(row.Assertions, j+1)
						if !shot.Steps[j].OK {
							row.Outcome = "assertion_failed"
							break
						}
						row.Outcome = "verified"
					} else if row.Outcome == "unspecified" {
						row.Outcome = "unlinked_assertion"
					}
				}
				for _, r := range mut {
					if r.Scenario == shot.Spec.Name && r.Status == "detected" && len(r.AppliedSteps) == 1 && r.AppliedSteps[0] == i+1 {
						row.Detected = append(row.Detected, r.Fault)
					}
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}
func runCoverage(args []string) error {
	fs := flag.NewFlagSet("coverage", flag.ContinueOnError)
	path := fs.String("report", "", "check report.json")
	m := fs.String("mutations", "", "mutations.json for this baseline")
	if e := fs.Parse(args); e != nil {
		return e
	}
	var rep audit.Report
	if e := readJSON(*path, &rep); e != nil {
		return e
	}
	if rep.RunID == "" {
		return fmt.Errorf("missing report run_id")
	}
	var data struct {
		BaselineRunID string           `json:"baseline_run_id"`
		Cases         []mutationResult `json:"cases"`
	}
	if *m != "" {
		if e := readJSON(*m, &data); e != nil {
			return e
		}
		if rep.RunID != data.BaselineRunID {
			return fmt.Errorf("mutations belong to a different baseline run")
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		Operations []operationEvidence    `json:"operations"`
		Skipped    []manifest.Unsupported `json:"skipped_routes,omitempty"`
	}{coverage(rep, data.Cases), rep.SkippedRoutes})
}
