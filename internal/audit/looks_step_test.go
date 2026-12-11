package audit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

// A button reveals a clipped label and a chip whose text is fine in light mode and pale in dark mode. The page
// settled after load has neither (the script closes the panel again), so only a `looks` step in between can measure them.
func stepsServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, looksHead, `html.dark body{background:#222;color:#eee}.chip{color:#555;background:#fff;padding:4px}html.dark .chip{background:#444}.cut{width:80px;overflow:hidden;white-space:nowrap}`)
		fmt.Fprint(w, `<main id="app"><button id="reveal" onclick="const m=document.getElementById('more');m.hidden=!m.hidden">Reveal</button>
<div id="more" hidden><div class="cut">a label that is far too long for its box</div><span class="chip">pale in dark</span></div></main></body></html>`)
	}))
}

func stepsOptions(srv *httptest.Server, baseline string, steps []manifest.Step) Options {
	return Options{
		BaseURL:    srv.URL,
		RouteSpecs: []manifest.Route{{Name: "steps", Path: "/steps", Steps: steps}},
		Looks:      &manifest.Looks{Scope: "#app", DarkClass: "dark", Baseline: baseline},
	}
}

func TestLooksStepMeasuresTheStateAfterAnInteractionThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := stepsServer()
	defer srv.Close()
	baseline := filepath.Join(t.TempDir(), "looks-known.json")

	toggle := []manifest.Step{{Action: "click", Selector: "#reveal"}}
	plain := runLooksPages(t, stepsOptions(srv, baseline, append(append([]manifest.Step{}, toggle...), toggle...)))
	if shot := shotOf(t, plain, "steps"); len(shot.Looks) != 0 || shot.Status != "PASS" {
		t.Fatalf("without the step the revealed state is never measured: %s %v %v", shot.Status, shot.Looks, shot.Issues)
	}

	steps := []manifest.Step{toggle[0], {Action: "looks", Name: "revealed"}, toggle[0]}
	rep := runLooksPages(t, stepsOptions(srv, baseline, steps))
	shot := shotOf(t, rep, "steps")
	var clipped, darkContrast, lightContrast int
	for _, f := range shot.Looks {
		if f.Step != "revealed" {
			t.Fatalf("every finding belongs to the step: %+v", f)
		}
		switch {
		case f.Check == "clipped":
			clipped++
			if want := fmt.Sprintf("clipped|/steps@revealed|en|%d|", shot.Spec.Width); !strings.HasPrefix(f.Key, want) {
				t.Fatalf("clipped key %q does not start with %q", f.Key, want)
			}
		case f.Check == "contrast" && f.Kind == "color-contrast@dark":
			darkContrast++
			if want := fmt.Sprintf("contrast|/steps@revealed|en|%d|color-contrast@dark", shot.Spec.Width); f.Key != want || f.Variant != "step-dark" {
				t.Fatalf("dark contrast key %q variant %q, want %q", f.Key, f.Variant, want)
			}
		case f.Check == "contrast":
			lightContrast++
		}
	}
	if clipped != 1 || darkContrast != 1 || lightContrast != 0 {
		t.Fatalf("clipped %d, dark contrast %d, light contrast %d: %+v", clipped, darkContrast, lightContrast, shot.Looks)
	}
	if shot.Status != "FAIL" {
		t.Fatalf("findings above an empty baseline fail the shot: %s", shot.Status)
	}

	// The page is restored: no dark class is left behind by the measuring.
	if strings.Contains(strings.Join(shot.Issues, "\n"), "light-box") {
		t.Fatalf("%v", shot.Issues)
	}

	// Baseline at the found counts passes; the keys are in the unified baseline file.
	update := stepsOptions(srv, baseline, steps)
	update.UpdateLooksBaseline = true
	runLooksPages(t, update)
	raw, err := os.ReadFile(baseline)
	if err != nil {
		t.Fatal(err)
	}
	var counts map[string]int
	if err := json.Unmarshal(raw, &counts); err != nil {
		t.Fatal(err)
	}
	for key, n := range counts {
		if !strings.Contains(key, "|/steps@revealed|") || n != 1 {
			t.Fatalf("unexpected baseline entry %q: %d", key, n)
		}
	}
	if len(counts) != 2 {
		t.Fatalf("the clipped and the dark contrast key: %v", counts)
	}
	again := runLooksPages(t, stepsOptions(srv, baseline, steps))
	if shot := shotOf(t, again, "steps"); shot.Status != "PASS" || again.Summary.Looks["clipped"].New != 0 || again.Summary.Looks["contrast"].New != 0 {
		t.Fatalf("baseline at the found counts passes: %s %v %+v", shot.Status, shot.Issues, again.Summary.Looks)
	}
}

func TestLooksStepColorsAndValidation(t *testing.T) {
	labels := map[string]bool{}
	if err := ValidateLooksStep(manifest.Step{Action: "looks", Name: "a"}, labels); err != nil {
		t.Fatal(err)
	}
	for _, st := range []manifest.Step{{Action: "looks"}, {Action: "looks", Name: "a"}, {Action: "looks", Name: "b|c"}, {Action: "looks", Name: "d", Colors: []string{" "}}} {
		if ValidateLooksStep(st, labels) == nil {
			t.Fatalf("%+v should be refused", st)
		}
	}
	p := &looksPlan{scope: ".plugin", cfg: manifest.Looks{Contrast: &manifest.LooksContrast{Recolor: manifest.LooksRecolors{{Name: "amber", Vars: map[string]string{"--a": "#fff"}}}}}}
	modes, _, err := p.stepModes(manifest.Step{Name: "x"})
	if err != nil || strings.Join(modes, ",") != "as-is,dark,amber" {
		t.Fatalf("%v %v", modes, err)
	}
	if _, _, err := p.stepModes(manifest.Step{Name: "x", Colors: []string{"sepia"}}); err == nil {
		t.Fatal("an unknown colour mode is an error")
	}
}

func TestRecolorAcceptsOneObjectOrAListAndMerges(t *testing.T) {
	var one, many manifest.LooksContrast
	if err := json.Unmarshal([]byte(`{"recolor":{"name":"amber","vars":{"--a":"1"}}}`), &one); err != nil || len(one.Recolor) != 1 {
		t.Fatalf("%v %+v", err, one)
	}
	if err := json.Unmarshal([]byte(`{"recolor":[{"name":"amber","vars":{"--a":"1"}},{"name":"yellow","vars":{"--a":"2"}}]}`), &many); err != nil || len(many.Recolor) != 2 {
		t.Fatalf("%v %+v", err, many)
	}
	merged := manifest.MergeLooks(&manifest.Looks{Contrast: &many}, &manifest.Looks{Contrast: &manifest.LooksContrast{Min: 2}})
	if len(merged.Contrast.Recolor) != 2 || merged.Contrast.Min != 2 {
		t.Fatalf("%+v", merged.Contrast)
	}
	over := manifest.MergeLooks(&manifest.Looks{Contrast: &many}, &manifest.Looks{Contrast: &one})
	if len(over.Contrast.Recolor) != 1 {
		t.Fatalf("the override replaces the list: %+v", over.Contrast)
	}
	if err := ValidateLooks(&manifest.Looks{Contrast: &manifest.LooksContrast{Recolor: manifest.LooksRecolors{{Name: "a", Vars: map[string]string{"--x": "1"}}, {Name: "a", Vars: map[string]string{"--x": "1"}}}}}, nil); err == nil {
		t.Fatal("duplicate palette names are refused")
	}
}

func TestSeveralRecolorPalettesEachRunTheirOwnPassThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL:    srv.URL,
		RouteSpecs: []manifest.Route{{Name: "contrast", Path: "/contrast"}},
		Viewports:  []Viewport{{Name: "desktop", Width: 1280, Height: 800}},
		Looks: &manifest.Looks{
			Scope: "#app", Checks: []string{"contrast"}, Baseline: filepath.Join(t.TempDir(), "none.json"),
			Contrast: &manifest.LooksContrast{Exclude: []string{".skip"}, Recolor: manifest.LooksRecolors{
				{Name: "pale", Vars: map[string]string{"--c": "#ccc"}},
				{Name: "ok", Vars: map[string]string{"--c": "#000"}},
			}},
		},
	})
	c := countsOf(rep, "contrast-desktop")
	if c["contrast|color-contrast@pale"] != 2 || c["contrast|color-contrast@ok"] != 1 {
		t.Fatalf("each palette is its own pass: %v", c)
	}
	variants := map[string]bool{}
	for _, f := range shotOf(t, rep, "contrast-desktop").Looks {
		variants[f.Variant] = true
	}
	if !variants["desktop-pale"] || !variants["desktop-ok"] {
		t.Fatalf("%v", variants)
	}
}

func TestRecolorNeedsAScope(t *testing.T) {
	cfg := manifest.Looks{Contrast: &manifest.LooksContrast{Recolor: manifest.LooksRecolors{{Name: "amber", Vars: map[string]string{"--a": "#fff"}}}}}
	whole := &looksPlan{scope: "body", cfg: cfg}
	if !whole.recolorNeedsScope() || len(whole.recolorPalettes()) != 0 {
		t.Fatal("without looks.scope the recolor passes must be skipped")
	}
	_, notes, err := finalizeLooks(whole, nil)
	if err != nil || len(notes) == 0 || !strings.Contains(notes[0], "contrast.recolor was skipped") {
		t.Fatalf("expected a note, got %v %v", notes, err)
	}
	scoped := &looksPlan{scope: ".plugin", cfg: cfg}
	if scoped.recolorNeedsScope() || len(scoped.recolorPalettes()) != 1 {
		t.Fatal("with looks.scope the recolor passes run")
	}
}
