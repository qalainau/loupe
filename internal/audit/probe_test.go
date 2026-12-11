package audit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	return runProbePageWith(t, srv, query, commit, nil)
}

// runProbePageWith is runProbePage with a say in the options (a baseline file, for one).
func runProbePageWith(t *testing.T, srv *httptest.Server, query string, commit bool, mod func(*Options)) ShotResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
	defer cancel()
	opts := Options{
		BaseURL: srv.URL, Routes: []string{"/" + query}, OutDir: t.TempDir(), SkipIngest: true,
		Probe: true, ProbeCommit: commit, ProbeBudgetSec: 120, Concurrency: 1, TimeoutSec: 110, TimeoutExplicit: true,
	}
	if mod != nil {
		mod(&opts)
	}
	rep, err := Run(ctx, opts)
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

// The DOM pages of the fixture: a table that opens an editor on a double click, one whose cells keep their editor in a shadow
// root and open it on a click, and one whose cells take focus (a div with tabindex) and open on F2 or Enter. Each must be
// found, passed when it behaves, and failed when Esc keeps what was typed.
func TestProbeFindsDOMEditorsByTheGestureThatOpensThem(t *testing.T) {
	chromeOrSkip(t)
	srv := probeServer(t)
	defer srv.Close()
	t.Run("each", func(t *testing.T) {
		for _, tc := range []struct{ only, gesture string }{{"dbl", "dblclick"}, {"shadow", "click"}, {"div", "f2"}} {
			t.Run(tc.only, func(t *testing.T) {
				t.Parallel()
				shot := runProbePage(t, srv, "?only="+tc.only, true)
				p := shot.Probe
				if p == nil || p.Surfaces != 1 || p.Cells == 0 {
					t.Fatalf("discovery: %+v", p)
				}
				if got := failedProbeChecks(shot); len(got) != 0 || shot.Status != "PASS" {
					t.Fatalf("a well-behaved editor must not fail: %s %v %v", shot.Status, got, shot.Issues)
				}
				passed := map[string]bool{}
				for _, c := range p.Checks {
					if c.Status == "PASS" {
						passed[c.Check] = true
					}
				}
				for _, name := range []string{"cancel typing", "ime confirm", "commit and undo"} {
					if !passed[name] {
						t.Errorf("no passing %q check: %+v", name, p.Checks)
					}
				}
				bad := runProbePage(t, srv, "?only="+tc.only+"&bug=esc-keeps", false)
				if got := failedProbeChecks(bad); strings.Join(got, ",") != "cancel typing,ime confirm" {
					t.Fatalf("Esc that keeps the text must fail: %v %+v", got, bad.Probe.Checks)
				}
			})
		}
	})
}

// A sheet whose editor is a contenteditable with no width, moved to the top-left of the cell while editing, with the text
// drawn on the canvas: the focus moving to that field is what finds the cell. It must be found and pass when it behaves.
func TestProbeFindsAnEditorWithNoWidth(t *testing.T) {
	chromeOrSkip(t)
	srv := probeServer(t)
	defer srv.Close()
	shot := runProbePage(t, srv, "?only=zero", true)
	p := shot.Probe
	if p == nil || p.Surfaces != 1 || p.Cells == 0 {
		t.Fatalf("discovery: %+v", p)
	}
	if got := failedProbeChecks(shot); len(got) != 0 || shot.Status != "PASS" {
		t.Fatalf("a well-behaved editor must not fail: %s %v %v", shot.Status, got, shot.Issues)
	}
	passed := map[string]bool{}
	for _, c := range p.Checks {
		if c.Status == "PASS" {
			passed[c.Check] = true
		}
	}
	for _, name := range []string{"cancel typing", "commit and undo"} {
		if !passed[name] {
			t.Errorf("no passing %q check: %+v", name, p.Checks)
		}
	}
}

// A page that moves cards with the mouse has no surface but has items; Esc must put the dragged card back.
func TestProbeFindsDOMItemsAndChecksTheirDrag(t *testing.T) {
	chromeOrSkip(t)
	srv := probeServer(t)
	defer srv.Close()
	shot := runProbePage(t, srv, "?only=cards", false)
	p := shot.Probe
	if p == nil || p.Items == 0 {
		t.Fatalf("no cards found: %+v", p)
	}
	var passed bool
	for _, c := range p.Checks {
		passed = passed || c.Check == "drag cancel" && c.Status == "PASS"
	}
	if !passed || shot.Status != "PASS" {
		t.Fatalf("a drag that Esc cancels must pass: %s %v %+v", shot.Status, shot.Issues, p.Checks)
	}
	bad := runProbePage(t, srv, "?only=cards&bug=dom-drag-commits", false)
	if got := failedProbeChecks(bad); strings.Join(got, ",") != "drag cancel" || bad.Status != "FAIL" {
		t.Fatalf("a card that Esc does not put back must fail: %v %s %+v", got, bad.Status, bad.Probe.Checks)
	}
}

// What is recorded in the baseline is known: it does not fail the shot, and the report says so.
func TestProbeBaselineKnowsRecordedFindings(t *testing.T) {
	chromeOrSkip(t)
	srv := probeServer(t)
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "looks-known.json")
	off := false
	with := func(update bool) func(*Options) {
		return func(o *Options) {
			o.Looks = &manifest.Looks{Baseline: file}
			o.LooksOverride = &off
			o.UpdateLooksBaseline = update
		}
	}
	for _, query := range []string{"?only=cards&bug=dom-drag-commits", "?only=dbl&bug=esc-keeps"} {
		raw, _ := os.ReadFile(file)
		first := runProbePageWith(t, srv, query, false, with(false))
		if first.Status != "FAIL" {
			t.Fatalf("without a baseline a finding fails: %s %v (%s)", first.Status, first.Issues, raw)
		}
		runProbePageWith(t, srv, query, false, with(true))
		var counts map[string]int
		raw, err := os.ReadFile(file)
		if err != nil || json.Unmarshal(raw, &counts) != nil || len(counts) == 0 {
			t.Fatalf("baseline not written: %v %s", err, raw)
		}
		again := runProbePageWith(t, srv, query, false, with(false))
		if again.Status != "PASS" || len(again.Issues) != 0 {
			t.Fatalf("recorded findings are known: %s %v", again.Status, again.Issues)
		}
		known := 0
		for _, c := range again.Probe.Checks {
			if c.Known {
				known++
				if c.Key == "" || !strings.HasPrefix(c.Key, "probe|/|") {
					t.Errorf("a known check carries its key: %+v", c)
				}
			}
		}
		if known == 0 {
			t.Fatalf("no check is known: %+v", again.Probe.Checks)
		}
	}
}

func TestProbeKeyLeavesOutQuotedTextAndDigits(t *testing.T) {
	c := ProbeCheck{Target: `cell 3 "Apple"`, Check: "cancel typing", Status: "FAIL", Detail: `Esc kept the typed text: "Apple" -> "Applez7"`}
	if got, want := probeKey("/sheet", c), `probe|/sheet|cancel typing|cell|Esc kept the typed text: "" -> ""`; got != want {
		t.Fatalf("%q != %q", got, want)
	}
	d := ProbeCheck{Target: `item "Call"`, Check: "drag cancel", Status: "FAIL", Detail: `Esc during a drag did not restore "Call": data-start 2026-12-11T16:00 -> 2026-12-11T17:00 (+2 more)`}
	if got, want := probeKey("/", d), `probe|/|drag cancel|item|Esc during a drag did not restore "": data-start --T: -> --T: (+ more)`; got != want {
		t.Fatalf("%q != %q", got, want)
	}
	e := ProbeCheck{Target: "page", Check: "script exception", Status: "FAIL", Detail: "script exception during discovery: TypeError: x is 5"}
	if got := probeKey("/", e); got != "probe|/|script exception|page|script exception during discovery" {
		t.Fatal(got)
	}
}

// Findings up to the recorded count are known; the ones above it fail.
func TestFinalizeProbeFailsOnlyAboveTheRecordedCount(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "known.json")
	check := ProbeCheck{Target: `item "A"`, Check: "drag cancel", Status: "FAIL", Detail: `Esc during a drag did not restore "A": left 1 -> 2`}
	key := probeKey("/board", check)
	seed, _ := json.Marshal(map[string]int{key: 1, "contrast|/board|en|1440|x": 3})
	if err := os.WriteFile(file, seed, 0o644); err != nil {
		t.Fatal(err)
	}
	mk := func(name string) ShotResult {
		return ShotResult{Spec: ShotSpec{Name: name, URL: "http://x.test/board"}, Status: "PASS", Probe: &ProbeReport{Checks: []ProbeCheck{check, check}}}
	}
	shots := []ShotResult{mk("a")}
	opts := Options{Looks: &manifest.Looks{Baseline: file}}
	if _, err := finalizeProbe(opts, shots); err != nil {
		t.Fatal(err)
	}
	cs := shots[0].Probe.Checks
	if !cs[0].Known || cs[1].Known || cs[0].Key != key {
		t.Fatalf("one of two is known: %+v", cs)
	}
	if shots[0].Status != "FAIL" || len(shots[0].Issues) != 1 || !strings.HasPrefix(shots[0].Issues[0], "probe drag cancel:") {
		t.Fatalf("the finding above the count fails: %s %v", shots[0].Status, shots[0].Issues)
	}
	// A run that finds fewer than the baseline lowers it (and leaves the other keys alone); --keep-looks-baseline does not.
	clean := []ShotResult{{Spec: ShotSpec{Name: "a", URL: "http://x.test/board"}, Status: "PASS", Probe: &ProbeReport{Checks: []ProbeCheck{}}}}
	opts.KeepLooksBaseline = true
	if _, err := finalizeProbe(opts, clean); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]int {
		var m map[string]int
		raw, _ := os.ReadFile(file)
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%v: %s", err, raw)
		}
		return m
	}
	if read()[key] != 1 {
		t.Fatalf("kept: %v", read())
	}
	opts.KeepLooksBaseline = false
	notes, err := finalizeProbe(opts, clean)
	got := read()
	if _, still := got[key]; err != nil || still || got["contrast|/board|en|1440|x"] != 3 || len(notes) != 1 || !strings.Contains(notes[0], "lowered 1") {
		t.Fatalf("lowered: %v %v %v", err, notes, got)
	}
}
