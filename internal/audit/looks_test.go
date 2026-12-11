package audit

import (
	"context"
	"encoding/json"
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

func ptr[T any](v T) *T { return &v }

func TestLooksKeyMatchesKnownFileShape(t *testing.T) {
	got := looksKey("clipped", "/quicklook/demo/table-examples", "en", 390, "div.fi-ta-ctn")
	if got != "clipped|/quicklook/demo/table-examples|en|390|div.fi-ta-ctn" {
		t.Fatal(got)
	}
	if looksPage("http://x.test/a/b?lang=ja#frag") != "/a/b" || looksPage("http://x.test") != "/" {
		t.Fatal("page is the route path without query")
	}
	if keyVariant(got) != "/quicklook/demo/table-examples|en|390" {
		t.Fatal(keyVariant(got))
	}
}

func TestResolveLooksMergesYamlOverManifestDefaults(t *testing.T) {
	m := &manifest.Manifest{Locales: []string{"en", "ja", "de"}, Looks: &manifest.Looks{Scope: "main", LocaleParam: "lang", DarkClass: "dark", Checks: []string{"clipped"}}}
	if resolveLooks(Options{}, &manifest.Manifest{}) != nil {
		t.Fatal("no looks section anywhere must leave looks off")
	}
	p := resolveLooks(Options{Looks: &manifest.Looks{Scope: "#app", Checks: []string{"key", "clipped"}}}, m)
	if p == nil || p.scope != "#app" || p.cfg.LocaleParam != "lang" || p.cfg.DarkClass != "dark" {
		t.Fatalf("yaml must win field by field: %+v", p)
	}
	if !p.on("keys") || !p.on("clipped") || p.on("offscreen") {
		t.Fatalf("checks: %v", p.checkList())
	}
	if p.defaultLang != "en" || strings.Join(p.locales, ",") != "ja,de" {
		t.Fatalf("locales default to the manifest's minus the first: %q %v", p.defaultLang, p.locales)
	}
	p = resolveLooks(Options{Looks: &manifest.Looks{Locales: []string{"fr"}}}, m)
	if strings.Join(p.locales, ",") != "fr" {
		t.Fatalf("configured locales win: %v", p.locales)
	}
	if resolveLooks(Options{LooksOverride: ptr(false)}, m) != nil {
		t.Fatal("--looks=false turns looks off even when the manifest provides defaults")
	}
	if resolveLooks(Options{Looks: &manifest.Looks{Enabled: ptr(false)}}, nil) != nil {
		t.Fatal("enabled: false")
	}
	if p := resolveLooks(Options{UpdateLooksBaseline: true}, nil); p == nil || len(p.checkList()) != len(looksAllChecks) || p.baselinePath != looksDefaultBaseline {
		t.Fatalf("--update-looks-baseline implies looks with every check: %+v", p)
	}
}

func TestLooksAllowNeedsReason(t *testing.T) {
	p := resolveLooks(Options{Looks: &manifest.Looks{Allow: []manifest.LooksAllow{
		{Page: "/x", Check: "clipped", Selector: ".a", Reason: "deliberate"},
		{Page: "/x", Check: "clipped", Selector: ".b"},
		{Page: "/y", Check: "light", Reason: "paper is white"},
	}}}, nil)
	got := p.allowFor("/x")
	if len(got) != 1 || got[0].Selector != ".a" {
		t.Fatalf("an allow entry without a reason is ignored: %+v", got)
	}
	if got := p.allowFor("/y"); len(got) != 1 || got[0].Check != "light-box" {
		t.Fatalf("old check names are mapped: %+v", got)
	}
}

func TestLooksVerdictIncreaseFailsDecreaseNotes(t *testing.T) {
	baseline := map[string]int{"clipped|/a|en|390|div.x": 2, "clipped|/b|en|390|div.y": 3, "clipped|/c|en|1440|div.z": 5}
	counts := map[string]int{"clipped|/a|en|390|div.x": 3, "clipped|/b|en|390|div.y": 1, "keys|/a|en|390|span.": 1}
	ran := map[string]bool{"/a|en|390": true, "/b|en|390": true}
	over, lower := looksVerdict(counts, baseline, ran)
	if !over["clipped|/a|en|390|div.x"] || !over["keys|/a|en|390|span."] || over["clipped|/b|en|390|div.y"] {
		t.Fatalf("above the baseline fails, below does not: %v", over)
	}
	if lower != 1 {
		t.Fatalf("only a lower count among variants that ran is a note, got %d", lower)
	}
	merged := looksMergeBaseline(baseline, counts, ran)
	if merged["clipped|/c|en|1440|div.z"] != 5 || merged["clipped|/a|en|390|div.x"] != 3 || merged["clipped|/b|en|390|div.y"] != 1 {
		t.Fatalf("update keeps variants that did not run and replaces the others: %v", merged)
	}
	if _, ok := looksMergeBaseline(map[string]int{"clipped|/b|en|390|div.gone": 1}, nil, ran)["clipped|/b|en|390|div.gone"]; ok {
		t.Fatal("a finding that disappeared from a variant that ran must leave the baseline")
	}
}

func looksShot(url string, width int, kinds ...string) ShotResult {
	r := ShotResult{Spec: ShotSpec{URL: url, Width: width}, Status: "PASS", looksRan: true}
	for _, k := range kinds {
		r.Looks = append(r.Looks, LooksFinding{Check: "clipped", Kind: k, Sample: k + ` "text"`, Detail: "scrollWidth 800 > 390"})
	}
	return r
}

func TestFinalizeLooksAgainstBaselineFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known.json")
	plan := &looksPlan{defaultLang: "en", baselinePath: path, checks: map[string]bool{}}

	// No baseline file: findings fail, like looks with an empty known file.
	shots := []ShotResult{looksShot("http://x.test/a", 390, "div.x", "div.x"), looksShot("http://x.test/b", 390)}
	totals, _, err := finalizeLooks(plan, shots)
	if err != nil || shots[0].Status != "FAIL" || shots[1].Status != "PASS" || totals["clipped"].New != 2 {
		t.Fatalf("%v %+v %+v", err, shots[0].Status, totals)
	}
	if !strings.Contains(shots[0].Issues[0], `looks clipped div.x "text" (scrollWidth 800 > 390) [x2, baseline 0]`) {
		t.Fatal(shots[0].Issues)
	}

	// Write the baseline, then the same run is known.
	plan.update = true
	shots = []ShotResult{looksShot("http://x.test/a", 390, "div.x", "div.x")}
	if _, _, err := finalizeLooks(plan, shots); err != nil || shots[0].Status != "PASS" {
		t.Fatalf("an update run does not fail: %v %s", err, shots[0].Status)
	}
	raw, _ := os.ReadFile(path)
	var written map[string]int
	_ = json.Unmarshal(raw, &written)
	if written["clipped|/a|en|390|div.x"] != 2 {
		t.Fatalf("baseline file: %s", raw)
	}
	plan.update = false
	shots = []ShotResult{looksShot("http://x.test/a", 390, "div.x", "div.x")}
	if _, _, err := finalizeLooks(plan, shots); err != nil || shots[0].Status != "PASS" || !shots[0].Looks[0].Known {
		t.Fatalf("equal to baseline passes: %+v", shots[0])
	}
	// One more than the baseline fails; one fewer is a note, not a failure.
	shots = []ShotResult{looksShot("http://x.test/a", 390, "div.x", "div.x", "div.x")}
	if _, _, err := finalizeLooks(plan, shots); err != nil || shots[0].Status != "FAIL" {
		t.Fatal("increase must fail")
	}
	shots = []ShotResult{looksShot("http://x.test/a", 390, "div.x")}
	_, notes, err := finalizeLooks(plan, shots)
	if err != nil || shots[0].Status != "PASS" || len(notes) != 1 {
		t.Fatalf("decrease is a note: %v %v %s", err, notes, shots[0].Status)
	}
	// A run of other variants leaves this baseline entry alone on update.
	plan.update = true
	if _, _, err := finalizeLooks(plan, []ShotResult{looksShot("http://x.test/b", 1440)}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if !strings.Contains(string(raw), "clipped|/a|en|390|div.x") {
		t.Fatalf("variants that did not run are kept: %s", raw)
	}
}

func TestLocaleSpecs(t *testing.T) {
	p := &looksPlan{defaultLang: "en", locales: []string{"en", "ja", "de"}, cfg: manifest.Looks{LocaleParam: "lang", DesktopLocales: []string{"en", "de"}}, checks: map[string]bool{}}
	base := []ShotSpec{
		{Name: "orders-dark", URL: "http://x.test/orders?tab=1", Dark: true, Width: 1440},
		{Name: "orders", URL: "http://x.test/orders?tab=1", Width: 1440, Steps: []manifest.Step{{Action: "click"}}},
		{Name: "orders-mobile", URL: "http://x.test/orders?tab=1", Mobile: true, Width: 390},
	}
	views := []Viewport{{Name: "desktop", Width: 1280, Height: 800}, {Name: "narrow", Width: 390, Height: 844, Mobile: true}, {Name: "tablet", Width: 768, Height: 1024}}
	got, notes := p.localeSpecs(base, views)
	if len(notes) != 0 || len(got) != 3 {
		t.Fatalf("one page: ja and de at the locale viewport plus de on desktop (en is the default): %d %v", len(got), notes)
	}
	ja := got[0]
	if ja.Name != "orders-ja" || ja.Lang != "ja" || ja.Width != 390 || !ja.Mobile || ja.Variant != "narrow" || len(ja.Steps) != 0 || ja.Dark || !ja.skipViewports {
		t.Fatalf("%+v", ja)
	}
	if !strings.Contains(ja.URL, "lang=ja") || !strings.Contains(ja.URL, "tab=1") {
		t.Fatal(ja.URL)
	}
	if d := got[2]; d.Name != "orders-de-desktop" || d.Width != 1280 || d.Variant != "desktop" || d.Mobile {
		t.Fatalf("%+v", d)
	}
	// Without a defined desktop viewport the desktop locales are not run.
	got, _ = p.localeSpecs(base, []Viewport{{Name: "narrow", Width: 390, Height: 844}})
	if len(got) != 2 {
		t.Fatalf("%d", len(got))
	}
	// No viewports configured: the built-in mobile viewport.
	got, _ = p.localeSpecs(base, nil)
	if got[0].Width != 390 || !got[0].Mobile {
		t.Fatalf("%+v", got[0])
	}
	// locale_url template.
	p.cfg = manifest.Looks{LocaleURL: "{url}?lang={locale}"}
	got, _ = p.localeSpecs(base, nil)
	if got[0].URL != "http://x.test/orders?tab=1&lang=ja" {
		t.Fatal(got[0].URL)
	}
	// Locales without any way to switch them are reported, not silently dropped.
	p.cfg = manifest.Looks{}
	if got, notes := p.localeSpecs(base, nil); len(got) != 0 || len(notes) != 1 {
		t.Fatalf("%v %v", got, notes)
	}
}

func TestAllShootsEveryPageInEveryVariantUnlessKeyScreensOnly(t *testing.T) {
	routes := []manifest.Route{{Name: "dash", Path: "/", Kind: "dashboard"}, {Name: "a", Path: "/a", Kind: "page"}, {Name: "b", Path: "/b", Kind: "page"}}
	m := &manifest.Manifest{Routes: routes}
	count := func(o Options) int { return len(buildSpecsFromManifest("http://x.test", m, o)) }
	if got := count(Options{All: true, Dark: true, Mobile: true}); got != 9 {
		t.Fatalf("--all: 3 pages x 3 variants, got %d", got)
	}
	if got := count(Options{All: true, Dark: true, Mobile: true, KeyScreensOnly: true}); got != 5 {
		t.Fatalf("--key-screens-only keeps the narrow rule (first page + dashboards), got %d", got)
	}
}

func TestManifestRTLSupportTakesRTLShotsUnlessChosen(t *testing.T) {
	m := &manifest.Manifest{RTLSupported: true, Routes: []manifest.Route{{Name: "dash", Path: "/", Kind: "dashboard"}}}
	has := func(specs []ShotSpec) bool {
		for _, s := range specs {
			if s.RTL {
				return true
			}
		}
		return false
	}
	if !has(buildSpecsFromManifest("http://x.test", m, Options{})) {
		t.Fatal("rtl_supported must produce an RTL shot")
	}
	if has(buildSpecsFromManifest("http://x.test", m, Options{RTLExplicit: true})) {
		t.Fatal("--rtl=false must win over the manifest")
	}
	if !has(buildSpecsFromManifest("http://x.test", m, Options{RTL: true, RTLExplicit: true})) {
		t.Fatal("--rtl")
	}
}

func TestViewportMediaIsCopiedAndGroupedApart(t *testing.T) {
	views := []Viewport{{Name: "a11y", Width: 1366, Height: 900, Media: map[string]string{"prefers-reduced-motion": "reduce"}}, {Name: "plain", Width: 1366, Height: 900}}
	specs := viewportSpecs(ShotSpec{Name: "p", URL: "http://x.test/p"}, views)
	if specs[0].Media["prefers-reduced-motion"] != "reduce" || specs[0].Variant != "a11y" || len(specs[1].Media) != 0 {
		t.Fatalf("%+v", specs)
	}
	if groups := groupSpecs(specs); len(groups) != 2 {
		t.Fatalf("a variant with emulated media needs its own page load: %d groups", len(groups))
	}
	f := emulatedFeatures(true, map[string]string{"prefers-reduced-motion": "reduce"})
	if len(f) != 2 || f[0]["value"] != "dark" || f[1]["name"] != "prefers-reduced-motion" {
		t.Fatal(f)
	}
}

func TestWindowErrorsAreNotCountedTwice(t *testing.T) {
	got := newWindowErrors(
		[]string{"window error: ResizeObserver loop completed with undelivered notifications.", "window error: Uncaught Error: boom", "unhandled rejection: Error: nope\n at x"},
		[]string{"console failure"}, []string{"Error: boom\n    at <anonymous>:1:1"})
	if len(got) != 2 || !strings.Contains(got[0], "ResizeObserver") || !strings.HasPrefix(got[1], "unhandled rejection") {
		t.Fatalf("%v", got)
	}
	if msg := windowErrorFromEvent(json.RawMessage(`{"name":"__loupeReportError","payload":"{\"type\":\"unhandledrejection\",\"message\":\"x\"}"}`)); msg != "unhandled rejection: x" {
		t.Fatal(msg)
	}
	if windowErrorFromEvent(json.RawMessage(`{"name":"other","payload":"{}"}`)) != "" {
		t.Fatal("other bindings are not ours")
	}
}

// ---- through Chrome --------------------------------------------------------------------------------------------------

const looksTestPage = `<!doctype html><html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, minimum-scale=1">
<style>body{margin:0;font-family:sans-serif}
.clip{width:100px;overflow:hidden;white-space:nowrap}
.far{position:absolute;left:380px;top:300px;width:120px}
.box{width:200px;height:60px;background:#fff;color:#000}
@media (prefers-color-scheme: dark){body{background:#111;color:#eee}}
</style></head><body>
<h1>Orders overview with enough text to count as a page</h1>
<div class="clip">This sentence is clearly longer than one hundred pixels</div>
<button class="far">Far button</button>
<p>日本 語のテキストです。</p>
<span>orders.index.title</span>
<div class="box">light box</div>
<p>Filler paragraph so the document has enough visible text content.</p>
</body></html>`

func chromeOrSkip(t *testing.T) {
	t.Helper()
	if _, err := cdp.FindChrome(); err != nil {
		t.Skip(err)
	}
}

func runLooksPages(t *testing.T, opts Options) *Report {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	opts.OutDir = t.TempDir()
	opts.SkipIngest = true
	if opts.TimeoutSec == 0 {
		opts.TimeoutSec = 80
	}
	rep, err := Run(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func looksServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/page":
			lang := r.URL.Query().Get("lang")
			html := lang
			if lang == "" {
				html = "en"
			}
			if lang == "de" {
				html = "en" // the server forgot to switch <html lang>
			}
			fmt.Fprintf(w, looksTestPage, html)
		case "/scoped":
			fmt.Fprint(w, `<!doctype html><html lang="ja"><head><meta charset="utf-8"></head><body><h1>Scoped page with enough visible text</h1>
<div class="app"><span>Configure it in CustomerResource::quickLook() on the resource.</span><span>shop::orders.title</span></div>
<p class="desc">説明 文です。</p><div class="other">外 側です。</div></body></html>`)
		case "/motion":
			fmt.Fprint(w, `<!doctype html><html><head><title>full</title></head><body><h1>Motion preference page with enough text</h1><p>Some more text so the page is not empty.</p><script>document.title = matchMedia('(prefers-reduced-motion: reduce)').matches ? 'reduced' : 'full'</script></body></html>`)
		case "/errors":
			fmt.Fprint(w, `<!doctype html><html><body><h1>Error watch page with enough visible text</h1><p>Filler text to pass the empty page check.</p><script>setTimeout(() => window.dispatchEvent(new ErrorEvent('error', { message: 'ResizeObserver loop completed with undelivered notifications.' })), 50)</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func findingsOf(rep *Report, name string) map[string]bool {
	out := map[string]bool{}
	for _, s := range rep.Shots {
		if s.Spec.Name != name {
			continue
		}
		for _, f := range s.Looks {
			out[f.Check+"|"+f.Kind] = true
		}
	}
	return out
}

func TestLooksChecksThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := looksServer()
	defer srv.Close()
	baseline := filepath.Join(t.TempDir(), "looks-known.json")
	opts := Options{
		BaseURL: srv.URL, Dark: true, Mobile: true,
		RouteSpecs: []manifest.Route{{Name: "page", Path: "/page"}},
		Looks: &manifest.Looks{
			Locales: []string{"ja", "de"}, LocaleParam: "lang", Baseline: baseline,
			Checks: []string{"clipped", "offscreen", "cjk-space", "keys", "lang", "light-box"},
		},
	}
	rep := runLooksPages(t, opts)

	desktop := findingsOf(rep, "page")
	if !desktop["clipped|div.clip"] {
		t.Fatalf("clipped element not found: %v", desktop)
	}
	if desktop["offscreen|button.far"] || desktop["keys|span."] || desktop["light-box|div.box"] {
		t.Fatalf("offscreen is narrow-only, keys are locale-only, light-box is dark-only: %v", desktop)
	}
	if mobile := findingsOf(rep, "page-mobile"); !mobile["offscreen|button.far"] || !mobile["clipped|div.clip"] {
		t.Fatalf("offscreen button at 390px: %v", mobile)
	}
	if dark := findingsOf(rep, "page-dark"); !dark["light-box|div.box"] {
		t.Fatalf("light box in dark: %v", dark)
	}
	ja := findingsOf(rep, "page-ja")
	if !ja["cjk-space|p."] || !ja["keys|span."] || ja["lang|html."] {
		t.Fatalf("ja: cjk space and untranslated key, html lang switched: %v", ja)
	}
	if de := findingsOf(rep, "page-de"); !de["lang|html."] || de["cjk-space|p."] {
		t.Fatalf("de: html lang not switched, no cjk check: %v", de)
	}
	if rep.Summary.Looks["clipped"].New == 0 || rep.Summary.Looks["keys"].Total == 0 {
		t.Fatalf("per-check totals: %+v", rep.Summary.Looks)
	}
	for _, s := range rep.Shots {
		if s.Spec.Name == "page-ja" && s.Status != "FAIL" {
			t.Fatalf("findings with no baseline must FAIL: %s %v", s.Status, s.Issues)
		}
		if s.Spec.Name == "page-ja" && s.Spec.Width != 390 {
			t.Fatalf("locale variants run at the narrow viewport: %d", s.Spec.Width)
		}
	}

	// Write the baseline, then the same run is clean (all findings known, none new).
	update := opts
	update.UpdateLooksBaseline = true
	runLooksPages(t, update)
	if raw, err := os.ReadFile(baseline); err != nil || !strings.Contains(string(raw), "clipped|/page|en|1440|div.clip") || !strings.Contains(string(raw), "cjk-space|/page|ja|390|p.") {
		t.Fatalf("baseline file: %v %s", err, raw)
	}
	rep = runLooksPages(t, opts)
	for _, s := range rep.Shots {
		for _, f := range s.Looks {
			if !f.Known {
				t.Fatalf("%s: %+v is above the baseline", s.Spec.Name, f)
			}
		}
		if s.Status == "FAIL" {
			t.Fatalf("%s: %v", s.Spec.Name, s.Issues)
		}
	}
	if rep.Summary.Looks["clipped"].New != 0 {
		t.Fatalf("%+v", rep.Summary.Looks)
	}

	// An allow entry with a reason removes the finding; one without does not.
	opts.Looks.Baseline = filepath.Join(t.TempDir(), "none.json")
	opts.Looks.Allow = []manifest.LooksAllow{{Page: "/page", Check: "clipped", Selector: ".clip"}}
	if f := findingsOf(runLooksPages(t, opts), "page"); !f["clipped|div.clip"] {
		t.Fatal("an allow entry without a reason must not suppress")
	}
	opts.Looks.Allow[0].Reason = "truncated on purpose"
	if f := findingsOf(runLooksPages(t, opts), "page"); f["clipped|div.clip"] {
		t.Fatalf("allowed: %v", f)
	}
}

func TestViewportMediaAndWindowErrorsThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := looksServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL:    srv.URL,
		RouteSpecs: []manifest.Route{{Name: "motion", Path: "/motion"}, {Name: "errors", Path: "/errors"}},
		Viewports: []Viewport{
			{Name: "a11y", Width: 1366, Height: 900, Media: map[string]string{"prefers-reduced-motion": "reduce"}},
			{Name: "plain", Width: 1280, Height: 800},
		},
	})
	titles := map[string]string{}
	var windowError bool
	for _, s := range rep.Shots {
		titles[s.Spec.Name] = s.Audit.Title
		for _, e := range s.ConsoleErrors {
			windowError = windowError || strings.Contains(e, "window error: ResizeObserver loop")
		}
	}
	if titles["motion-a11y"] != "reduced" || titles["motion-plain"] != "full" {
		t.Fatalf("viewport media must be emulated before the page runs: %v", titles)
	}
	if !windowError {
		t.Fatal("a window error event must be reported with the console errors")
	}
}

// cjk-space also reads explanatory text (looks.text_selectors) outside the scope, other text outside the scope is not
// reported; a namespaced key is found but code in prose (`Class::method()`) is not taken for one.
func TestLooksTextSelectorsAndKeyShape(t *testing.T) {
	chromeOrSkip(t)
	srv := looksServer()
	defer srv.Close()
	opts := Options{
		BaseURL: srv.URL, Dark: false, Mobile: false,
		RouteSpecs: []manifest.Route{{Name: "scoped", Path: "/scoped"}},
		Looks: &manifest.Looks{
			Scope: ".app", Locales: []string{"ja"}, LocaleParam: "lang",
			Baseline: filepath.Join(t.TempDir(), "known.json"),
			Checks:   []string{"cjk-space", "keys"},
		},
	}
	rep := runLooksPages(t, opts)
	ja := map[string]int{}
	for _, s := range rep.Shots {
		for _, f := range s.Looks {
			ja[f.Check+"|"+f.Kind+"|"+f.Sample]++
		}
	}
	var cjkDesc, cjkOther, key, code bool
	for k := range ja {
		cjkDesc = cjkDesc || strings.HasPrefix(k, "cjk-space|p.desc")
		cjkOther = cjkOther || strings.HasPrefix(k, "cjk-space|div.other")
		key = key || (strings.HasPrefix(k, "keys|") && strings.Contains(k, "shop::orders.title"))
		code = code || (strings.HasPrefix(k, "keys|") && strings.Contains(k, "CustomerResource"))
	}
	if !cjkDesc || cjkOther || !key || code {
		t.Fatalf("want cjk-space in p.desc only and the shop:: key only: %v", ja)
	}
}

// An app that keeps the locale in the session: ?lang= sets a cookie and a follow-up request (like a Livewire
// re-render) renders with the cookie's locale. Locale variants loading at the same time must not share the cookie.
func TestLocaleVariantsDoNotShareSession(t *testing.T) {
	chromeOrSkip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			if c, err := r.Cookie("locale"); err == nil {
				fmt.Fprint(w, c.Value)
			}
		case "/p":
			lang := r.URL.Query().Get("lang")
			if lang == "" {
				lang = "en"
			}
			http.SetCookie(w, &http.Cookie{Name: "locale", Value: lang, Path: "/"})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html lang="%s"><head><meta charset="utf-8"></head><body><h1>Session locale page with enough text</h1>
<p>Filler paragraph so the document has enough visible text content.</p>
<script>setTimeout(() => fetch('/session').then(r => r.text()).then(l => { document.documentElement.lang = l }), 30)</script></body></html>`, lang)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	locales := []string{"ja", "de", "fr", "es", "it", "ko"}
	opts := Options{
		BaseURL: srv.URL, Dark: false, Mobile: false, Concurrency: len(locales),
		RouteSpecs: []manifest.Route{{Name: "p", Path: "/p"}},
		Looks: &manifest.Looks{
			Locales: locales, LocaleParam: "lang", Checks: []string{"lang"},
			Baseline: filepath.Join(t.TempDir(), "known.json"),
		},
	}
	for round := 0; round < 3; round++ {
		rep := runLooksPages(t, opts)
		for _, s := range rep.Shots {
			for _, f := range s.Looks {
				t.Fatalf("round %d: %s took another tab's locale: %s", round, s.Spec.Name, f.Detail)
			}
		}
	}
}

// One worker keeps its tab between groups: the next page must start like a new tab, without the last group's emulated media
// or the last page's session storage.
func TestReusedTabStartsClean(t *testing.T) {
	chromeOrSkip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/s1" && r.URL.Path != "/s2" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><script>
document.title = (sessionStorage.getItem('seen') ? 'leaked' : 'fresh') + '-' + (matchMedia('(prefers-reduced-motion: reduce)').matches ? 'reduced' : 'full');
sessionStorage.setItem('seen', '1');
</script></head><body><h1>Reused tab page with enough text</h1>
<p>Filler paragraph so the document has enough visible text content.</p></body></html>`)
	}))
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL: srv.URL, Concurrency: 1,
		RouteSpecs: []manifest.Route{{Name: "s1", Path: "/s1"}, {Name: "s2", Path: "/s2"}},
		Viewports: []Viewport{
			{Name: "a11y", Width: 1366, Height: 900, Media: map[string]string{"prefers-reduced-motion": "reduce"}},
			{Name: "plain", Width: 1280, Height: 800},
		},
	})
	want := map[string]string{"s1-a11y": "fresh-reduced", "s1-plain": "fresh-full", "s2-a11y": "fresh-reduced", "s2-plain": "fresh-full"}
	got := map[string]string{}
	for _, s := range rep.Shots {
		got[s.Spec.Name] = s.Audit.Title
	}
	for name, title := range want {
		if got[name] != title {
			t.Fatalf("a reused tab must start clean: want %v, got %v", want, got)
		}
	}
}

func TestDropResizeLoopsOnlyAfterInPlaceResize(t *testing.T) {
	errs := []string{"window error: ResizeObserver loop completed with undelivered notifications.", "window error: boom", "window error: ResizeObserver loop completed with undelivered notifications."}
	if got := dropResizeLoops(errs, -1); len(got) != 3 {
		t.Fatalf("no resize yet keeps all: %v", got)
	}
	got := dropResizeLoops(errs, 1)
	if len(got) != 2 || !strings.Contains(got[0], "ResizeObserver") || got[1] != "window error: boom" {
		t.Fatalf("a loop before the resize stays, one after it goes, other errors stay: %v", got)
	}
}

func TestSPAScopeLostIgnoresSmallDrift(t *testing.T) {
	for _, c := range []struct {
		full, now int
		lost      bool
	}{{807, 792, false}, {10, 0, true}, {100, 79, true}, {100, 80, false}, {0, 0, false}, {5, 5, false}} {
		if got := spaScopeLost(c.full, c.now); got != c.lost {
			t.Errorf("spaScopeLost(%d, %d) = %v, want %v", c.full, c.now, got, c.lost)
		}
	}
}

func writeTestBaseline(t *testing.T, path string, m map[string]int) {
	t.Helper()
	if err := writeLooksBaseline(path, m); err != nil {
		t.Fatal(err)
	}
}

func readTestBaseline(t *testing.T, path string) map[string]int {
	t.Helper()
	got, err := loadLooksBaseline(path)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestFinalizeLooksLowersBaselineOnPassingRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known.json")
	writeTestBaseline(t, path, map[string]int{
		"clipped|/a|en|390|div.x": 3,
		"clipped|/a|en|390|div.y": 1, // gone this run
		"clipped|/b|en|1440|p":    2, // variant did not run
	})
	plan := &looksPlan{defaultLang: "en", baselinePath: path, checks: map[string]bool{}}
	shots := []ShotResult{looksShot("http://x.test/a", 390, "div.x")}
	_, notes, err := finalizeLooks(plan, shots)
	if err != nil || shots[0].Status != "PASS" {
		t.Fatalf("%v %s", err, shots[0].Status)
	}
	got := readTestBaseline(t, path)
	if len(got) != 2 || got["clipped|/a|en|390|div.x"] != 1 || got["clipped|/b|en|1440|p"] != 2 {
		t.Fatalf("lowered baseline: %v", got)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "lowered 2 baseline entries") {
		t.Fatalf("notes: %v", notes)
	}
}

func TestFinalizeLooksDoesNotLowerWhenAKeyIsOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known.json")
	start := map[string]int{"clipped|/a|en|390|div.x": 3, "clipped|/a|en|390|div.y": 1}
	writeTestBaseline(t, path, start)
	plan := &looksPlan{defaultLang: "en", baselinePath: path, checks: map[string]bool{}}
	shots := []ShotResult{looksShot("http://x.test/a", 390, "div.x", "div.z")}
	_, notes, err := finalizeLooks(plan, shots)
	if err != nil || shots[0].Status != "FAIL" {
		t.Fatalf("%v %s", err, shots[0].Status)
	}
	got := readTestBaseline(t, path)
	if len(got) != 2 || got["clipped|/a|en|390|div.x"] != 3 || got["clipped|/a|en|390|div.y"] != 1 {
		t.Fatalf("a failing run must not write: %v", got)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "higher than what was found") {
		t.Fatalf("notes: %v", notes)
	}
}

func TestFinalizeLooksKeepBaselineDoesNotWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known.json")
	writeTestBaseline(t, path, map[string]int{"clipped|/a|en|390|div.x": 3})
	plan := &looksPlan{defaultLang: "en", baselinePath: path, keep: true, checks: map[string]bool{}}
	shots := []ShotResult{looksShot("http://x.test/a", 390, "div.x")}
	_, notes, err := finalizeLooks(plan, shots)
	if err != nil || shots[0].Status != "PASS" {
		t.Fatalf("%v %s", err, shots[0].Status)
	}
	if got := readTestBaseline(t, path); got["clipped|/a|en|390|div.x"] != 3 {
		t.Fatalf("--keep-looks-baseline must not write: %v", got)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "higher than what was found") {
		t.Fatalf("notes: %v", notes)
	}
}

func TestManifestViewports(t *testing.T) {
	m := &manifest.Manifest{RTLSupported: true}
	looks := &manifest.Looks{Viewports: []manifest.LooksViewport{
		{Name: "desktop", Width: 1440, Height: 900},
		{Name: "mobile", Width: 390, Height: 844, Mobile: true},
	}}
	opts := Options{Looks: looks}
	opts.looks = resolveLooks(opts, m)
	views, note := manifestViewports(opts, m)
	if note != "" || len(views) != 3 || views[1].Name != "mobile" || !views[1].Mobile || views[2].Name != "rtl" || !views[2].RTL {
		t.Fatalf("%v %q", views, note)
	}
	specs := buildSpecsFromManifest("http://x.test", &manifest.Manifest{Routes: []manifest.Route{{Name: "home", Path: "/"}}}, Options{Viewports: views})
	var widths []int
	for _, s := range specs {
		for _, v := range viewportSpecs(s, views) {
			widths = append(widths, v.Width)
		}
	}
	if len(specs) == 0 || len(widths) != 3*len(specs) || widths[0] != 1440 || widths[1] != 390 || widths[2] != 1440 {
		t.Fatalf("specs at the manifest viewports: %v", widths)
	}

	// An explicit rtl choice, or an rtl viewport of its own, adds nothing.
	explicit := opts
	explicit.RTLExplicit = true
	if views, _ := manifestViewports(explicit, m); len(views) != 2 {
		t.Fatalf("explicit rtl: %v", views)
	}

	// Config viewports win.
	cfg := opts
	cfg.Viewports = []Viewport{{Name: "wide", Width: 1920, Height: 1080}}
	if views, note := manifestViewports(cfg, m); views != nil || note != "" {
		t.Fatalf("config wins: %v %q", views, note)
	}

	// An invalid list is dropped with a note.
	bad := Options{Looks: &manifest.Looks{Viewports: []manifest.LooksViewport{{Name: "x y", Width: 1, Height: 1}}}}
	bad.looks = resolveLooks(bad, m)
	if views, note := manifestViewports(bad, m); views != nil || !strings.Contains(note, "ignored") {
		t.Fatalf("%v %q", views, note)
	}
}
