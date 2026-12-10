package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/audit"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/config"
	"github.com/qalainau/loupe/internal/manifest"
)

func TestJourneyContractsAgainstIndependentApps(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	t.Setenv("LOUPE_NO_INGEST", "1")
	dir := t.TempDir()
	good, bad := startJourneyFixtures(t, dir, "journeys")
	cfgPath := filepath.Join(dir, "loupe.yaml")
	if err := runGenerate([]string{"--url", good, "--include-action-success", "--out", cfgPath}); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Validate(cfgPath); err != nil {
		t.Fatal(err)
	}
	opts, _, err := replayConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, url string
		faults    int
	}{{"good", good, 0}, {"bad", bad, 3}} {
		opts.BaseURL, opts.OutDir = tc.url, filepath.Join(dir, tc.name)
		rep, err := audit.Run(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		failed := map[string]bool{}
		for _, row := range coverage(*rep, nil) {
			if row.Outcome == "assertion_failed" {
				failed[row.Route] = true
			}
		}
		if len(failed) != tc.faults || rep.Summary.Fail != tc.faults || rep.Summary.Pass != 10-tc.faults {
			t.Fatalf("%s: %+v, linked failures %v", tc.name, rep.Summary, failed)
		}
	}
	f := filepath.Join(dir, "case.json")
	if err := runPack([]string{"--config", cfgPath, "--url", bad, "--report", filepath.Join(dir, "bad", "report.json"), "--route", "list-history-1", "--out", f}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ url, expect string }{{bad, "failure"}, {good, "pass"}} {
		if err := runReplayCase([]string{"--case", f, "--url", tc.url, "--expect", tc.expect, "--out", filepath.Join(dir, tc.expect)}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreconditionAloneDoesNotVerifyWalk(t *testing.T) {
	rep := audit.Report{Shots: []audit.ShotResult{{Spec: audit.ShotSpec{Steps: []manifest.Step{{Action: "wait_visible", Selector: "#x"}, {Action: "click", Selector: "#x"}}}, Steps: []audit.StepResult{{OK: true}, {OK: true}}}}}
	if verifiedWalk(&rep) {
		t.Fatal("unasserted click passed")
	}
}

func TestSyncPreservesLocalAnnotations(t *testing.T) {
	dir := t.TempDir()
	old := []byte("routes:\n  - name: order\n    path: /order\n    steps: [{action: fill, selector: '#n', value: '100'}]\n")
	stamped, err := stampRoutes(old, 1)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	local := write("local.yaml", []byte(strings.Replace(string(stamped), "/order", "/order # human note", 1)))
	fresh, err := stampRoutes([]byte(strings.Replace(string(old), "100", "80", 1)), 1)
	if err != nil {
		t.Fatal(err)
	}
	next := write("fresh.yaml", fresh)
	out := filepath.Join(dir, "proposal.yaml")
	if err := runSync([]string{"--config", local, "--generated", next, "--out", out}); err == nil {
		t.Fatal("missing conflict")
	}
	result, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(result), "human note") || !strings.Contains(string(result), "100") {
		t.Fatalf("lost local edit: %s %v", result, err)
	}
}

func TestPeerBrowserIsolation(t *testing.T) {
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "<title>Session</title><h1>Session for the current browser account</h1><p id=identity>%s</p>", r.Header.Get("X-Test-Identity"))
	}))
	defer app.Close()
	d := t.TempDir()
	cfg := `url: %s
headers: {X-Test-Identity: first}
peers:
  colleague:
    headers: {X-Test-Identity: second}
routes:
  - name: identities
    path: /
    steps:
      - {action: eval, value: "localStorage.setItem('primary','yes')"}
      - {action: open_tab, name: peer, identity: colleague}
      - {action: assert_eval, tab: peer, value: "document.querySelector('#identity').innerText==='second' && localStorage.getItem('primary')===null"}
      - {action: assert_eval, value: "document.querySelector('#identity').innerText==='first' && localStorage.getItem('primary')==='yes'"}
`
	file := filepath.Join(d, "loupe.yaml")
	if err := os.WriteFile(file, []byte(fmt.Sprintf(cfg, app.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	opts, _, err := replayConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	opts.OutDir = filepath.Join(d, "report")
	rep, err := audit.Run(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Summary.Pass != 1 {
		t.Fatalf("%+v: %+v", rep.Summary, rep.Shots[0].Issues)
	}
}
