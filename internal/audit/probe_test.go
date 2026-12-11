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
	mux.HandleFunc("POST /save", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond) // a server that answers after a moment
		w.WriteHeader(http.StatusNoContent)
	})
	return httptest.NewServer(mux)
}

func runProbePage(t *testing.T, srv *httptest.Server, query string, commit bool) ShotResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
	defer cancel()
	rep, err := Run(ctx, Options{
		BaseURL: srv.URL, Routes: []string{"/" + query}, OutDir: t.TempDir(), SkipIngest: true,
		Probe: true, ProbeCommit: commit, ProbeBudgetSec: 120, Concurrency: 1, TimeoutSec: 110, TimeoutExplicit: true,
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
	if p == nil || p.Surfaces != 3 || p.Cells == 0 || p.Items == 0 {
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
	for _, name := range []string{"cancel typing", "ime confirm", "drag cancel", "context menu", "open and cancel", "create and cancel", "drag create cancel", "arrow keys", "commit and undo", "tab moves", "delete and undo", "click away", "paste and undo"} {
		if seen[name] == 0 {
			t.Errorf("no passing %q check: %+v", name, p.Checks)
		}
	}
	for _, c := range p.Checks {
		// The filter box lies over the sheet and takes focus when clicked, but its edit field is not a cell's editor.
		if strings.HasPrefix(c.Target, "cell ") && !strings.Contains(c.Target, `"`) {
			t.Errorf("a cell without a value is the filter box: %+v", c)
		}
		switch c.Check {
		case "open and cancel", "create and cancel", "drag create cancel", "arrow keys", "click away", "paste and undo":
			if c.Status != "PASS" {
				t.Errorf("a well-behaved page must pass %q, not %s: %+v", c.Check, c.Status, c)
			}
		}
		if c.Check == "drag cancel" && c.Status != "PASS" || c.Status == "WARN" {
			t.Errorf("a drag drawn on the canvas only must pass, not be skipped: %+v", c)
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
	const dragDetail = `Esc during a drag did not restore "Customer call": data-start 2026-12-11T16:00 -> 2026-12-11T17:00`
	cases := []struct {
		query  string
		commit bool
		want   []string // the checks that fail
		detail string
	}{
		{"?bug=esc-keeps", false, []string{"cancel typing", "ime confirm"}, // Esc is also what ends the IME check
			"Esc kept the typed text:"},
		{"?bug=drag-commits", false, []string{"drag cancel"}, dragDetail},
		{"?bug=drag-commits-late", false, []string{"drag cancel"}, dragDetail},
		{"?bug=drag-commits&drag=live", false, []string{"drag cancel"}, dragDetail},
		{"?bug=menu-stuck", false, []string{"context menu"}, "stayed open after Esc"},
		{"?bug=undo-broken", true, []string{"commit and undo", "delete and undo", "paste and undo"}, "undo did not restore after Delete:"},
		{"?bug=throws", false, []string{"script exception"}, "script exception during"},
		{"?bug=ime-enter-commits", false, []string{"ime confirm"}, "the Enter that confirms an IME conversion committed the cell"},
		{"?bug=dialog-stuck", false, []string{"open and cancel"}, "stayed open after Esc"},
		{"?bug=dialog-mutates", false, []string{"open and cancel"}, `opening and cancelling the dialog changed "Customer call": data-start`},
		{"?bug=create-on-cancel", false, []string{"create and cancel"}, "a cancelled double click created an item: 3 -> 4 items"},
		{"?bug=drag-create-commits", false, []string{"drag create cancel"}, "a drag cancelled with Esc created an item: 3 -> 4 items"},
		{"?bug=arrow-edits", false, []string{"arrow keys"}, "arrow keys changed the value:"},
		{"?bug=editor-stuck", true, []string{"click away"}, "the editor stayed open after a click outside"},
		{"?bug=paste-undo-broken", true, []string{"paste and undo"}, "undo did not restore after paste:"},
		{"?drag=live", false, nil, ""},
	}
	// The parent of parallel subtests returns only when they are done, so the server outlives them.
	t.Run("each", func(t *testing.T) {
		for _, tc := range cases {
			t.Run(strings.TrimPrefix(tc.query, "?"), func(t *testing.T) {
				t.Parallel()
				shot := runProbePage(t, srv, tc.query, tc.commit)
				if got := failedProbeChecks(shot); strings.Join(got, ",") != strings.Join(tc.want, ",") {
					t.Fatalf("want %v to fail, got %v: %+v (%s %v)", tc.want, got, shot.Probe, shot.Status, shot.Issues)
				}
				if tc.want == nil {
					// A live drag changes the layer while dragging, which is the evidence the drag began.
					for _, c := range shot.Probe.Checks {
						if c.Check == "drag cancel" && c.Status != "PASS" {
							t.Fatalf("%+v", c)
						}
					}
					return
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

// A grid of plain inputs that are always visible is a form, not a sheet: Esc does not restore them, so the probe must not
// find a cell there or call a focused input a stuck editor.
func TestProbeIgnoresAGridOfPlainInputs(t *testing.T) {
	chromeOrSkip(t)
	srv := probeServer(t)
	defer srv.Close()
	shot := runProbePage(t, srv, "?only=form", true)
	p := shot.Probe
	if p == nil || p.Surfaces != 1 || p.Cells != 0 {
		t.Fatalf("a form table has no cells: %+v", p)
	}
	if got := failedProbeChecks(shot); len(got) != 0 || shot.Status != "PASS" {
		t.Fatalf("a form table must not fail: %s %v %v", shot.Status, got, shot.Issues)
	}
}
