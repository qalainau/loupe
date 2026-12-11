package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/manifest"
)

// probeServer serves the edit probe fixture (testdata/probe) and counts the writes it receives.
func probeServer(t *testing.T) *httptest.Server {
	t.Helper()
	page, err := os.ReadFile("../../testdata/probe/index.html")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("POST /save", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return httptest.NewServer(mux)
}

func runProbePage(t *testing.T, srv *httptest.Server, query string, commit bool) ShotResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
	defer cancel()
	rep, err := Run(ctx, Options{
		BaseURL: srv.URL, Routes: []string{"/" + query}, OutDir: t.TempDir(), SkipIngest: true,
		Probe: true, ProbeCommit: commit, Concurrency: 1, TimeoutSec: 110, TimeoutExplicit: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shots) != 1 {
		t.Fatalf("%d shots", len(rep.Shots))
	}
	return rep.Shots[0]
}

func failedProbeChecks(s ShotResult) []string {
	set := map[string]bool{}
	if s.Probe != nil {
		for _, c := range s.Probe.Checks {
			if c.Status == "FAIL" {
				set[c.Check] = true
			}
		}
	}
	var names []string
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func TestProbeFindsCellsAndItemsAndPassesAWellBehavedEditor(t *testing.T) {
	chromeOrSkip(t)
	srv := probeServer(t)
	defer srv.Close()
	shot := runProbePage(t, srv, "", true)
	p := shot.Probe
	if p == nil || p.Surfaces != 2 || p.Cells == 0 || p.Items == 0 {
		t.Fatalf("discovery: %+v", p)
	}
	if got := failedProbeChecks(shot); len(got) != 0 || shot.Status != "PASS" {
		t.Fatalf("a well-behaved editor must not fail: %s %v %v", shot.Status, got, shot.Issues)
	}
	seen := map[string]int{}
	var writes bool
	for _, c := range p.Checks {
		if c.Status == "PASS" {
			seen[c.Check]++
		}
		writes = writes || c.Status == "NOTE" && strings.Contains(c.Detail, "write request(s) during commit and undo: POST /save")
	}
	for _, name := range []string{"cancel typing", "drag cancel", "context menu", "commit and undo"} {
		if seen[name] == 0 {
			t.Errorf("no passing %q check: %+v", name, p.Checks)
		}
	}
	if !writes {
		t.Errorf("the commit's POST should leave a note: %+v", p.Checks)
	}
}

func TestProbeFlagsEachBrokenEditingRule(t *testing.T) {
	chromeOrSkip(t)
	srv := probeServer(t)
	defer srv.Close()
	cases := []struct {
		bug    string
		commit bool
		want   string
		detail string
	}{
		{"esc-keeps", false, "cancel typing", "Esc kept the typed text:"},
		{"drag-commits", false, "drag cancel", `Esc during a drag did not restore "Customer call": data-start 2026-12-11T16:00 -> 2026-12-11T17:00`},
		{"menu-stuck", false, "context menu", "menu stayed open after Esc"},
		{"undo-broken", true, "commit and undo", "undo did not restore:"},
		{"throws", false, "script exception", "script exception during"},
	}
	// The parent of parallel subtests returns only when they are done, so the server outlives them.
	t.Run("each", func(t *testing.T) {
		for _, tc := range cases {
			t.Run(tc.bug, func(t *testing.T) {
				t.Parallel()
				shot := runProbePage(t, srv, "?bug="+tc.bug, tc.commit)
				if got := failedProbeChecks(shot); len(got) != 1 || got[0] != tc.want {
					t.Fatalf("want only %q to fail, got %v: %+v (%s %v)", tc.want, got, shot.Probe, shot.Status, shot.Issues)
				}
				var found bool
				for _, c := range shot.Probe.Checks {
					found = found || c.Status == "FAIL" && strings.Contains(c.Detail, tc.detail)
				}
				if !found || shot.Status != "FAIL" || !strings.HasPrefix(strings.Join(shot.Issues, "\n"), "probe ") {
					t.Fatalf("detail %q not reported: %s %v", tc.detail, shot.Status, shot.Issues)
				}
			})
		}
	})
}

func TestProbeRunsOnlyOnTheFirstLightDesktopShot(t *testing.T) {
	o := Options{Probe: true, Viewports: []Viewport{{Name: "wide", Width: 1440, Height: 900}, {Name: "narrow", Width: 390, Height: 800}}}
	cases := []struct {
		name string
		spec ShotSpec
		want bool
	}{
		{"first viewport", ShotSpec{Variant: "wide"}, true},
		{"second viewport", ShotSpec{Variant: "narrow"}, false},
		{"dark", ShotSpec{Variant: "wide", Dark: true}, false},
		{"mobile", ShotSpec{Variant: "wide", Mobile: true}, false},
		{"with steps", ShotSpec{Variant: "wide", Steps: make([]manifest.Step, 1)}, false},
		{"modal", ShotSpec{Variant: "wide", Modal: "create"}, false},
		{"anchor", ShotSpec{Variant: "wide", URL: "http://x.test/orders#create"}, false},
		{"locale", ShotSpec{Variant: "wide", Lang: "ja"}, false},
	}
	for _, tc := range cases {
		if got := o.probeWanted(tc.spec); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	if !(Options{Probe: true}).probeWanted(ShotSpec{}) || (Options{}).probeWanted(ShotSpec{}) {
		t.Error("without viewports the plain shot is the first one; without --probe nothing runs")
	}
}

func TestDiffSignatureNamesTheItemAndTheFirstChangedAttribute(t *testing.T) {
	a := []probeNode{{Label: "A", Attrs: map[string]string{"data-start": "9", "style.width": "1px"}}, {Label: "B", Attrs: map[string]string{"data-start": "4"}}}
	b := []probeNode{a[0], {Label: "B", Attrs: map[string]string{"data-start": "5", "aria-grabbed": "true"}}}
	if label, change := diffSignature(a, a); label != "" || change != "" {
		t.Fatal(label, change)
	}
	if label, change := diffSignature(a, b); label != "B" || change != "aria-grabbed  -> true (+1 more)" {
		t.Fatalf("%q %q", label, change)
	}
	if _, change := diffSignature(a, a[:1]); !strings.Contains(change, "2 -> 1") {
		t.Fatal(change)
	}
}
