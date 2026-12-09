package watch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/audit"
)

func TestRunSweepAndFaultIsolation(t *testing.T) {
	targets := []Target{
		{Name: "site-pass", Options: audit.Options{BaseURL: "https://pass.example"}},
		{Name: "site-warn", Options: audit.Options{BaseURL: "https://warn.example"}},
		{Name: "site-fail", Options: audit.Options{BaseURL: "https://fail.example"}},
		{Name: "site-err", Options: audit.Options{BaseURL: "https://down.example"}},
	}

	fakeRun := func(_ context.Context, opts audit.Options) (*audit.Report, error) {
		switch opts.BaseURL {
		case "https://pass.example":
			return &audit.Report{Summary: audit.Summary{Total: 2, Pass: 2}}, nil
		case "https://warn.example":
			return &audit.Report{Summary: audit.Summary{Total: 2, Pass: 1, Warn: 1}}, nil
		case "https://fail.example":
			return &audit.Report{Summary: audit.Summary{Total: 2, Pass: 1, Fail: 1}}, nil
		default:
			return nil, errors.New("connection refused")
		}
	}

	sweep := RunSweep(context.Background(), targets, 2, fakeRun)
	if sweep.Summary.TotalTargets != 4 || sweep.Summary.Pass != 1 || sweep.Summary.Warn != 1 || sweep.Summary.Fail != 1 || sweep.Summary.Error != 1 {
		t.Fatalf("unexpected summary: %+v", sweep.Summary)
	}
	if sweep.Targets[0].Name != "site-pass" || sweep.Targets[0].Status != "PASS" {
		t.Fatalf("unexpected target[0]: %+v", sweep.Targets[0])
	}
	if sweep.Targets[3].Name != "site-err" || sweep.Targets[3].Status != "ERROR" || !strings.Contains(sweep.Targets[3].Error, "connection refused") {
		t.Fatalf("unexpected target[3]: %+v", sweep.Targets[3])
	}
}

func TestShouldNotify(t *testing.T) {
	pass := &SweepReport{Summary: SweepSummary{Pass: 2}}
	warn := &SweepReport{Summary: SweepSummary{Pass: 1, Warn: 1}}
	fail := &SweepReport{Summary: SweepSummary{Pass: 1, Fail: 1}}
	errRep := &SweepReport{Summary: SweepSummary{Error: 1}}

	if ShouldNotify(pass, "fail") || ShouldNotify(warn, "fail") {
		t.Fatal("fail mode should not notify on pass/warn")
	}
	if !ShouldNotify(fail, "fail") || !ShouldNotify(errRep, "fail") {
		t.Fatal("fail mode should notify on fail/error")
	}
	if ShouldNotify(pass, "warn") || !ShouldNotify(warn, "warn") || !ShouldNotify(fail, "warn") {
		t.Fatal("warn mode mismatch")
	}
	if !ShouldNotify(pass, "always") {
		t.Fatal("always mode should notify even on pass")
	}
}

func TestWatchLoopAndWebhook(t *testing.T) {
	var webhookHits atomic.Int32
	var lastText string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if txt, ok := body["text"].(string); ok {
			lastText = txt
		}
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var calls atomic.Int32
	fakeRun := func(_ context.Context, opts audit.Options) (*audit.Report, error) {
		c := calls.Add(1)
		if c == 1 {
			return &audit.Report{Summary: audit.Summary{Total: 1, Pass: 1}}, nil
		}
		return &audit.Report{Summary: audit.Summary{Total: 1, Fail: 1}}, nil
	}

	var cycles int
	err := Run(context.Background(), Options{
		Targets:   []Target{{Name: "prod", Options: audit.Options{BaseURL: "https://prod.example"}}},
		Interval:  15 * time.Millisecond,
		MaxCycles: 2,
		Notify: NotifyConfig{
			Webhook:  srv.URL,
			NotifyOS: false,
			NotifyOn: "fail",
		},
		RunFn: fakeRun,
		OnCycle: func(cycle int, _ *SweepReport) {
			cycles = cycle
		},
	})
	if err != nil {
		t.Fatalf("watch.Run error: %v", err)
	}
	if cycles != 2 {
		t.Fatalf("expected 2 cycles, got %d", cycles)
	}
	if webhookHits.Load() != 1 {
		t.Fatalf("expected webhook to fire once (only on failing cycle 2), got %d", webhookHits.Load())
	}
	if !strings.Contains(lastText, "prod") || !strings.Contains(lastText, "1 FAIL") {
		t.Fatalf("unexpected webhook alert text: %q", lastText)
	}
}

func TestIncidentTransitionsByTarget(t *testing.T) {
	var state incidents
	for _, tc := range []struct {
		a, b string
		want string
	}{
		{"PASS", "PASS", ""}, {"FAIL", "PASS", "a:incident"}, {"FAIL", "WARN", "b:incident"},
		{"PASS", "WARN", "a:recovered"}, {"PASS", "PASS", "b:recovered"}, {"PASS", "PASS", ""},
	} {
		report := &SweepReport{Targets: []TargetResult{{Name: "a", Status: tc.a}, {Name: "b", Status: tc.b}}}
		changes, next := state.changes(report, "warn")
		var events []string
		for _, target := range changes.Targets {
			events = append(events, target.Name+":"+target.Event)
		}
		if strings.Join(events, ",") != tc.want {
			t.Fatalf("%s/%s: got %v want %q", tc.a, tc.b, events, tc.want)
		}
		state = next
	}
}
