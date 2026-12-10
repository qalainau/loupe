package audit

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// ---- pure parts ----------------------------------------------------------------------------------------------------

func modalPlan() *looksPlan {
	return &looksPlan{defaultLang: "en", locales: []string{"ja", "fr", "de"}, checks: map[string]bool{"modals": true},
		cfg: manifest.Looks{LocaleParam: "lang", Modals: &manifest.LooksModals{Param: "action", Scope: ".modal"}}}
}

func TestModalRoutesAreSplitAndGetTheirOwnVariants(t *testing.T) {
	p := modalPlan()
	specs := []ShotSpec{
		{Name: "orders", URL: "http://x.test/orders", Width: 1440},
		{Name: "orders-create", URL: "http://x.test/orders#create", Width: 1440},
		{Name: "orders-create-dark", URL: "http://x.test/orders#create", Width: 1440, Dark: true},
		{Name: "anchor", URL: "http://x.test/docs#some section", Width: 1440},
	}
	plain, modal, notes := p.splitModalRoutes(specs)
	if len(plain) != 2 || len(modal) != 1 || len(notes) != 0 {
		t.Fatalf("%d plain, %d modal, %v", len(plain), len(modal), notes)
	}
	m := modal[0]
	if m.Modal != "create" || m.URL != "http://x.test/orders?action=create" || m.Dark || m.Width != 1440 {
		t.Fatalf("%+v", m)
	}
	if looksPageOf(m) != "/orders#create" {
		t.Fatal(looksPageOf(m))
	}
	got, _ := p.modalVariants(modal, []Viewport{{Name: "light", Width: 1280, Height: 800}, {Name: "night", Width: 1500, Height: 900, Dark: true}, {Name: "narrow", Width: 390, Height: 800, Mobile: true}})
	// dark viewport + ja and de (fr is a looks locale but not a default modal locale) at the narrowest viewport
	if len(got) != 3 || got[0].Name != "orders-create-night" || !got[0].Dark || got[0].Width != 1500 || got[0].Variant != "night" || got[0].Lang != "" {
		t.Fatalf("%+v", got)
	}
	if got[1].Lang != "ja" || got[2].Lang != "de" || got[1].Width != 390 || got[1].Modal != "create" || !strings.Contains(got[1].URL, "action=create") || !strings.Contains(got[1].URL, "lang=ja") {
		t.Fatalf("%+v", got[1:])
	}
	// Without param and scope modal routes are dropped with a note; with the check off they stay plain.
	bad := modalPlan()
	bad.cfg.Modals = nil
	if plain, modal, notes := bad.splitModalRoutes(specs); len(modal) != 0 || len(plain) != 2 || len(notes) != 1 {
		t.Fatalf("%d %d %v", len(plain), len(modal), notes)
	}
	off := modalPlan()
	off.checks = map[string]bool{}
	if plain, _, _ := off.splitModalRoutes(specs); len(plain) != len(specs) {
		t.Fatal("modals off leaves the routes alone")
	}
}

func TestModalAllowEntryOfThePageCoversItsModals(t *testing.T) {
	p := modalPlan()
	p.cfg.Allow = []manifest.LooksAllow{{Page: "/orders", Check: "clipped", Selector: ".a", Reason: "r"}, {Page: "/orders#create", Check: "clipped", Selector: ".b", Reason: "r"}}
	if got := p.allowFor("/orders"); len(got) != 1 || got[0].Selector != ".a" {
		t.Fatalf("a page does not take a modal's entry: %+v", got)
	}
	if got := p.allowFor("/orders#create"); len(got) != 2 {
		t.Fatalf("a modal takes the page's and its own: %+v", got)
	}
}

func TestAxeBaselineFileIsComparedByVariantName(t *testing.T) {
	dir := t.TempDir()
	axePath := filepath.Join(dir, "looks-axe.json")
	if err := os.WriteFile(axePath, []byte(`{"dark /p": {"color-contrast": 2}, "desktop-amber /p": {"color-contrast": 1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &looksPlan{defaultLang: "en", baselinePath: filepath.Join(dir, "known.json"), checks: map[string]bool{}, cfg: manifest.Looks{Contrast: &manifest.LooksContrast{AxeBaseline: axePath}}}
	node := func(variant, kind string) LooksFinding {
		return LooksFinding{Check: "contrast", Kind: kind, Sample: "p", Variant: variant}
	}
	shot := ShotResult{Spec: ShotSpec{URL: "http://x.test/p", Width: 1440, Dark: true}, Status: "PASS", looksRan: true, contrastRan: []string{"dark"},
		Looks: []LooksFinding{node("dark", "color-contrast"), node("dark", "color-contrast")}}
	desktop := ShotResult{Spec: ShotSpec{URL: "http://x.test/p", Width: 1280}, Status: "PASS", looksRan: true, contrastRan: []string{"desktop", "desktop-amber"},
		Looks: []LooksFinding{node("desktop-amber", "color-contrast@amber"), node("desktop-amber", "color-contrast@amber")}}
	shots := []ShotResult{shot, desktop}
	if _, _, err := finalizeLooks(p, shots); err != nil {
		t.Fatal(err)
	}
	if shots[0].Status != "PASS" || shots[1].Status != "FAIL" {
		t.Fatalf("dark equals the recorded 2; desktop-amber has 2 against a recorded 1: %s %s %v", shots[0].Status, shots[1].Status, shots[1].Issues)
	}
	if shots[0].Looks[0].Key != "contrast|/p|en|dark|color-contrast" || shots[1].Looks[0].Key != "contrast|/p|en|desktop-amber|color-contrast" {
		t.Fatalf("%s %s", shots[0].Looks[0].Key, shots[1].Looks[0].Key)
	}
}

func TestScaledTimeoutAndSkippedClassification(t *testing.T) {
	if scaledTimeout(200, 8) != 75 || scaledTimeout(10, 8) != 4 || scaledTimeout(10, 0) != 30 {
		t.Fatal(scaledTimeout(200, 8), scaledTimeout(10, 8))
	}
	if !onlyCaptureErrors([]string{"capture error: dial tcp: connection refused"}) || onlyCaptureErrors([]string{"capture error: x", "1 console error(s)"}) || onlyCaptureErrors(nil) {
		t.Fatal("only runs whose every issue is a capture failure count as not run")
	}
	if !mentionsCancel([]string{"looks inspection failed: context canceled"}) {
		t.Fatal("cancel")
	}
}

func TestMediaChecksFollowTheEmulatedFeature(t *testing.T) {
	p := &looksPlan{checks: map[string]bool{"motion": true, "forced-focus": true, "forced-selected": true}}
	if got := p.mediaChecks(ShotSpec{Media: map[string]string{"prefers-reduced-motion": "reduce"}}); strings.Join(got, ",") != "motion" {
		t.Fatal(got)
	}
	if got := p.mediaChecks(ShotSpec{Media: map[string]string{"forced-colors": "active"}}); strings.Join(got, ",") != "forced-focus,forced-selected" {
		t.Fatal(got)
	}
	if got := p.mediaChecks(ShotSpec{}); len(got) != 0 {
		t.Fatal("no media, no media checks")
	}
	f := emulatedFeatures(false, map[string]string{"forced-colors": "active", "prefers-contrast": "more"})
	if len(f) != 3 || f[1]["name"] != "forced-colors" || f[2]["name"] != "prefers-contrast" {
		t.Fatal(f)
	}
}

// ---- through Chrome ------------------------------------------------------------------------------------------------

const looksHead = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>t</title><style>body{margin:0;font:16px sans-serif;background:#fff;color:#000}%s</style></head><body>
<h1>A page with a heading that is long enough to count as content</h1>`

func extraServer() *httptest.Server {
	mux := http.NewServeMux()
	page := func(path, style, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			lang := r.URL.Query().Get("lang")
			if lang == "" {
				lang = "en"
			}
			fmt.Fprintf(w, strings.Replace(looksHead, `lang="en"`, `lang="`+lang+`"`, 1), style)
			fmt.Fprint(w, body)
			fmt.Fprint(w, `</body></html>`)
		})
	}
	page("/contrast", `.var{color:var(--c,#000)}`, `<main id="app"><p style="color:#bbb">low contrast in scope</p><p class="skip" style="color:#bbb">excluded by selector</p><p class="var">colour from a variable</p><p style="color:#000">fine text</p></main><p style="color:#bbb">low contrast out of scope</p>`)
	page("/orders", `.modal{position:fixed;top:40px;left:40px;width:300px;background:#fff;border:1px solid #888;padding:8px}.cut{width:80px;overflow:hidden;white-space:nowrap}`,
		`<p>The orders page behind the modal.</p><div class="cut">orders page clipped text that is long</div>
<script>
const action = new URLSearchParams(location.search).get('action');
if (action === 'create') setTimeout(() => document.body.insertAdjacentHTML('beforeend', '<div class="modal"><p style="color:#bbb">pale text in the modal</p><div class="cut">modal clipped text that is long</div></div>'), 150);
</script>`)
	page("/menu", `.modal{position:fixed;top:40px;left:40px;width:300px;background:#fff;border:1px solid #888;padding:8px}`,
		`<button data-action="create">Create</button><button data-action="export">Export</button><button>Plain</button>
<script>
const action = new URLSearchParams(location.search).get('action');
if (action === 'create') document.body.insertAdjacentHTML('beforeend', '<div class="modal"><button data-action="nested">inside</button><p>The create dialog</p></div>');
</script>`)
	page("/motion", `.slide{transition:transform 300ms}.calm{transition:none}`, `<div class="slide">slides</div><div class="calm">still</div><div class="anim">animated by script</div>
<script>document.querySelector('.anim').animate([{opacity:0},{opacity:1}],{duration:500})</script>`)
	page("/forced", `button{border:0;background:#eee;padding:6px;margin:4px;font:inherit}
.ring:focus-visible{outline:none;box-shadow:0 0 0 3px #06f}.line:focus-visible{outline:2px solid #c00}
.tab[aria-selected="true"]{background:#cdf;box-shadow:inset 0 -3px #06f}`,
		`<button class="ring">ring only</button><button class="line">outline</button>
<div role="tablist"><button role="tab" class="tab" aria-selected="true">One</button><button role="tab" class="tab" aria-selected="false">Two</button></div>`)
	// A tiny client-side router: go(url) swaps the body without a page load. Some pages break when reached that way.
	spa := func(path string) {
		page(path, ``, `<nav><a href="/a">a</a> <a href="/b">b</a> <a href="/c">c</a> <a href="/d">d</a></nav><div class="part">part of `+path+`</div>`+map[string]string{
			"/b": `<div class="part" id="same">second part</div>`,
			"/c": `<div class="part">second part</div><canvas width="50" height="50" style="width:50px;height:50px"></canvas>`,
		}[path]+`<script>
window.go = async (url) => {
  const html = await (await fetch(url)).text();
  const doc = new DOMParser().parseFromString(html, 'text/html');
  document.body.innerHTML = doc.body.innerHTML;
  history.pushState({}, '', url);
  if (url === '/b') document.body.insertAdjacentHTML('beforeend', '<div class="part" id="same">again</div>');
  if (url === '/c') { document.querySelector('canvas').remove(); document.querySelectorAll('.part')[1].remove(); }
  if (url === '/d') setTimeout(() => { throw new Error('boom after navigation'); }, 10);
};
</script>`)
	}
	for _, path := range []string{"/a", "/b", "/c", "/d"} {
		spa(path)
	}
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><body><h1>A slow page with enough text to be a page</h1></body></html>`)
	})
	return httptest.NewServer(mux)
}

func countsOf(rep *Report, name string) map[string]int {
	out := map[string]int{}
	for _, s := range rep.Shots {
		if s.Spec.Name == name {
			for _, f := range s.Looks {
				out[f.Check+"|"+f.Kind]++
			}
		}
	}
	return out
}

func shotOf(t *testing.T, rep *Report, name string) ShotResult {
	t.Helper()
	for _, s := range rep.Shots {
		if s.Spec.Name == name {
			return s
		}
	}
	t.Fatalf("no shot %q in %d shots", name, len(rep.Shots))
	return ShotResult{}
}

func TestContrastScopeExcludeAndRecolorThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL:    srv.URL,
		RouteSpecs: []manifest.Route{{Name: "contrast", Path: "/contrast"}},
		Viewports:  []Viewport{{Name: "desktop", Width: 1280, Height: 800}, {Name: "dark", Width: 1440, Height: 900, Dark: true}, {Name: "narrow", Width: 390, Height: 844, Mobile: true}},
		Looks: &manifest.Looks{
			Scope: "#app", Checks: []string{"contrast"}, Baseline: filepath.Join(t.TempDir(), "none.json"),
			Contrast: &manifest.LooksContrast{Exclude: []string{".skip"}, Recolor: manifest.LooksRecolors{{Name: "pale", Vars: map[string]string{"--c": "#ccc"}}}},
		},
	})
	for _, name := range []string{"contrast-desktop", "contrast-dark", "contrast-narrow"} {
		c := countsOf(rep, name)
		if c["contrast|color-contrast"] != 1 {
			t.Fatalf("%s: only the low text in scope counts (not the excluded or outside one): %v", name, c)
		}
	}
	desktop := countsOf(rep, "contrast-desktop")
	if desktop["contrast|color-contrast@pale"] != 2 {
		t.Fatalf("the recolor pass sees the variable text too: %v", desktop)
	}
	if c := countsOf(rep, "contrast-dark"); c["contrast|color-contrast@pale"] != 0 {
		t.Fatalf("recolor runs at desktop only: %v", c)
	}
	var recolored bool
	for _, f := range shotOf(t, rep, "contrast-desktop").Looks {
		recolored = recolored || f.Variant == "desktop-pale"
	}
	if !recolored {
		t.Fatal("recolor findings are recorded under desktop-<name>")
	}
	if rep.Summary.Looks["contrast"].New == 0 {
		t.Fatalf("%+v", rep.Summary.Looks)
	}
}

func TestContrastSkippedWhenScopeIsMissing(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "contrast", Path: "/contrast"}},
		Looks: &manifest.Looks{Scope: "#nothing-here", Checks: []string{"contrast"}, Baseline: filepath.Join(t.TempDir(), "none.json")},
	})
	if len(countsOf(rep, "contrast")) != 0 {
		t.Fatal("no scope on the page, no axe run")
	}
}

func TestModalRoutesOpenOrFailThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL:    srv.URL,
		RouteSpecs: []manifest.Route{{Name: "orders-create", Path: "/orders#create"}, {Name: "orders-ghost", Path: "/orders#ghost"}},
		Looks: &manifest.Looks{
			Checks: []string{"modals", "clipped", "contrast", "lang"}, LocaleParam: "lang", Baseline: filepath.Join(t.TempDir(), "none.json"),
			Modals: &manifest.LooksModals{Param: "action", Scope: ".modal", Locales: []string{"ja"}},
		},
	})
	dark := shotOf(t, rep, "orders-create-dark")
	if dark.Spec.Modal != "create" || !strings.HasSuffix(dark.Spec.URL, "/orders?action=create") || !dark.Spec.Dark {
		t.Fatalf("%+v", dark.Spec)
	}
	c := countsOf(rep, "orders-create-dark")
	if c["clipped|div.cut"] != 1 || c["contrast|color-contrast"] != 1 {
		t.Fatalf("the modal is inspected (its clipped text and pale text), not the page behind it: %v", c)
	}
	for _, f := range dark.Looks {
		if f.Key != "" && !strings.Contains(f.Key, "|/orders#create|") {
			t.Fatalf("the finding key page is path#action: %s", f.Key)
		}
	}
	ja := shotOf(t, rep, "orders-create-ja")
	if ja.Spec.Lang != "ja" || ja.Spec.Width != 390 || !ja.looksRan || len(countsOf(rep, "orders-create-ja")) == 0 {
		t.Fatalf("modal locale variant: %+v %v", ja.Spec, ja.Issues)
	}
	if c := countsOf(rep, "orders-create-ja"); c["contrast|color-contrast"] != 0 {
		t.Fatalf("modal contrast runs in the dark variant only: %v", c)
	}
	ghost := shotOf(t, rep, "orders-ghost-dark")
	if ghost.Status != "FAIL" || !strings.Contains(strings.Join(ghost.Issues, "|"), "modal action ghost did not open") || ghost.looksRan {
		t.Fatalf("a modal that never opens is a FAIL: %s %v", ghost.Status, ghost.Issues)
	}
}

func TestSPAWalkFindsBrokenNavigationThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	routes := []manifest.Route{{Name: "a", Path: "/a"}, {Name: "b", Path: "/b"}, {Name: "c", Path: "/c"}, {Name: "d", Path: "/d"}}
	opts := Options{
		BaseURL: srv.URL, RouteSpecs: routes, Dark: true,
		Looks: &manifest.Looks{Scope: ".part", Checks: []string{"spa"}, Baseline: filepath.Join(t.TempDir(), "none.json"),
			SPA: &manifest.LooksSPA{Detect: "typeof window.go === 'function'", Navigate: "go({url})"}},
	}
	rep := runLooksPages(t, opts)
	if c := countsOf(rep, "spa-b"); c["spa|duplicate-id"] != 1 {
		t.Fatalf("duplicate id after navigation: %v", c)
	}
	if c := countsOf(rep, "spa-c"); c["spa|missing"] != 1 || c["spa|canvas"] != 1 {
		t.Fatalf("a component that disappeared: %v", c)
	}
	if c := countsOf(rep, "spa-d"); c["spa|errors"] != 1 {
		t.Fatalf("a JS error after navigation: %v", c)
	}
	if c := countsOf(rep, "spa-a-back"); len(c) != 0 {
		t.Fatalf("the way back to the first page is clean: %v", c)
	}
	if shotOf(t, rep, "spa-b").Status != "FAIL" {
		t.Fatal("spa findings fail like the others")
	}

	// Not an SPA: a note, no shots.
	opts.Looks.SPA = &manifest.LooksSPA{Detect: "false", Navigate: "go({url})"}
	rep = runLooksPages(t, opts)
	if !strings.Contains(strings.Join(rep.LooksNotes, "|"), "spa skipped") {
		t.Fatalf("%v", rep.LooksNotes)
	}
	for _, s := range rep.Shots {
		if strings.HasPrefix(s.Spec.Name, "spa-") {
			t.Fatalf("no spa shots when detect is false: %s", s.Spec.Name)
		}
	}
}

func TestReducedMotionLeavesMotionBehind(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "motion", Path: "/motion"}},
		Viewports: []Viewport{{Name: "a11y", Width: 1366, Height: 900, Media: map[string]string{"prefers-reduced-motion": "reduce"}}, {Name: "plain", Width: 1280, Height: 800}},
		Looks:     &manifest.Looks{Checks: []string{"motion"}, Baseline: filepath.Join(t.TempDir(), "none.json")},
	})
	c := countsOf(rep, "motion-a11y")
	if c["motion|div.slide"] != 1 || c["motion|div.anim"] != 1 || c["motion|div.calm"] != 0 {
		t.Fatalf("a lingering transition and an element.animate() call are found, a stopped one is not: %v", c)
	}
	if got := countsOf(rep, "motion-plain"); len(got) != 0 {
		t.Fatalf("motion is judged on reduced-motion variants only: %v", got)
	}
}

func TestForcedColorsFocusAndSelectedThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "forced", Path: "/forced"}},
		Viewports: []Viewport{{Name: "forced", Width: 1280, Height: 800, Media: map[string]string{"forced-colors": "active"}}, {Name: "plain", Width: 1280, Height: 800}},
		Looks:     &manifest.Looks{Checks: []string{"forced-focus", "forced-selected"}, Baseline: filepath.Join(t.TempDir(), "none.json")},
	})
	c := countsOf(rep, "forced-forced")
	if c["forced-focus|button.ring"] != 1 || c["forced-focus|button.line"] != 0 {
		t.Fatalf("a focus ring made of box-shadow only vanishes in forced colours, an outline stays: %v", c)
	}
	if c["forced-selected|button.tab"] != 1 {
		t.Fatalf("a selected tab marked by background and shadow only: %v", c)
	}
	if got := countsOf(rep, "forced-plain"); len(got) != 0 {
		t.Fatalf("forced-* run on forced-colors variants only: %v", got)
	}
}

func TestOverallTimeoutSkipsTheRestWithOneNote(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	routes := []manifest.Route{{Name: "s1", Path: "/slow"}, {Name: "s2", Path: "/slow?2"}, {Name: "s3", Path: "/slow?3"}, {Name: "s4", Path: "/slow?4"}}
	rep := runLooksPages(t, Options{BaseURL: srv.URL, RouteSpecs: routes, Concurrency: 1, TimeoutSec: 2, TimeoutExplicit: true, Looks: &manifest.Looks{Checks: []string{"clipped"}}})
	if !strings.Contains(rep.Incomplete, "not run: --timeout 2 s reached") || rep.Summary.Skipped < 3 {
		t.Fatalf("%q %+v", rep.Incomplete, rep.Summary)
	}
	for _, s := range rep.Shots {
		if strings.Contains(strings.Join(s.Issues, "|"), "connection refused") || (s.Status == "FAIL" && onlyCaptureErrors(s.Issues)) {
			t.Fatalf("%s: shots that were not reached are skipped, not failed: %v", s.Spec.Name, s.Issues)
		}
	}
}

// An inspection that runs before the navigated document is there must report a timing problem, not a looks finding.
func TestWaitReadyDistinguishesBlankFromLoadedDocument(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	browser, err := cdp.Launch(ctx, "")
	if err != nil {
		t.Skip(err)
	}
	defer browser.Close()
	tab, err := browser.NewTabInContext("")
	if err != nil {
		t.Fatal(err)
	}
	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	_, _ = cl.Call(ctx, "Page.enable", nil)
	_, _ = cl.Call(ctx, "Runtime.enable", nil)
	quick := ShotSpec{WaitMs: -4800} // a 200 ms budget
	if why := waitReady(ctx, cl, quick); !strings.Contains(why, "about:blank") {
		t.Fatalf("a blank tab is not a navigated document: %q", why)
	}
	if err := navigate(ctx, cl, srv.URL+"/contrast"); err != nil {
		t.Fatal(err)
	}
	if why := waitReady(ctx, cl, ShotSpec{}); why != "" {
		t.Fatalf("a loaded page is ready: %q", why)
	}
}

func TestDiscoveredModalActionsRunInASecondBatch(t *testing.T) {
	chromeOrSkip(t)
	srv := extraServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "menu", Path: "/menu"}},
		Looks: &manifest.Looks{Checks: []string{"modals", "clipped"}, Baseline: filepath.Join(t.TempDir(), "none.json"),
			Modals: &manifest.LooksModals{Param: "action", Scope: ".modal", Locales: []string{}, Discover: "button[data-action]"}},
	})
	create := shotOf(t, rep, "menu-create-dark")
	if create.Spec.Modal != "create" || create.Status == "FAIL" {
		t.Fatalf("a discovered action that opens: %s %v", create.Status, create.Issues)
	}
	export := shotOf(t, rep, "menu-export-dark")
	if export.Status != "FAIL" || !strings.Contains(strings.Join(export.Issues, "|"), "modal action export did not open") {
		t.Fatalf("a discovered action that does not open fails: %s %v", export.Status, export.Issues)
	}
	for _, s := range rep.Shots {
		if s.Spec.Modal == "nested" {
			t.Fatal("elements inside an open modal are not discovered")
		}
	}
}
