package audit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qalainau/loupe/internal/manifest"
)

const falsePosHead = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, minimum-scale=1">`

func falsePosServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		filler := `<h1>False positive page with enough visible text</h1><p>Filler paragraph so the document has enough visible text.</p>`
		switch r.URL.Path {
		case "/images-placeholder":
			fmt.Fprint(w, falsePosHead+`</head><body>`+filler+`<img src="" class="editor" width="0" height="0"><img src="" style="display:none"><img src="/missing.png" style="display:none"></body></html>`)
		case "/images-broken":
			fmt.Fprint(w, falsePosHead+`</head><body>`+filler+`<img src="" class="editor"><img src="/missing.png" width="40" height="40" alt="x"></body></html>`)
		case "/loading-prose":
			fmt.Fprint(w, falsePosHead+`</head><body>`+filler+`<p>20 万件の売上を、地域・州ごと、年ごとに集計しています。ピボットの基本の操作を試すページです。</p></body></html>`)
		case "/loading-stuck":
			fmt.Fprint(w, falsePosHead+`</head><body>`+filler+`<div class="spinner">読み込み中…</div></body></html>`)
		case "/canvas-frozen":
			fmt.Fprint(w, falsePosHead+`</head><body>`+filler+`<canvas id="c" width="400" height="60" style="width:400px;height:60px"></canvas><script>const x=document.getElementById("c").getContext("2d");x.font="20px sans-serif";x.fillStyle="#000";x.fillText("51116",280,30);const e=280+x.measureText("51116").width*0.63;x.fillStyle="#fff";x.fillRect(e,0,400,60);x.fillStyle="#000";x.fillText("2026-10-01",e+1,30);</script>`+`</body></html>`)
		case "/canvas-overlap":
			fmt.Fprint(w, falsePosHead+`</head><body>`+filler+`<canvas id="c" width="400" height="60" style="width:400px;height:60px"></canvas><script>const x=document.getElementById("c").getContext("2d");x.font="20px sans-serif";x.fillStyle="#000";x.fillText("51116",280,30);const e=280+x.measureText("51116").width*0.63;x.fillText("2026-10-01",e+1,30);</script>`+`</body></html>`)
		case "/clip-nested":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0}.frame{overflow:hidden}.card{width:400px;overflow:hidden}.cut{display:inline-block;width:60px;overflow:hidden;white-space:nowrap}.long{white-space:nowrap}</style></head><body>`+filler+
				`<div class="frame"><section class="card"><span class="cut">A heading that does not fit in sixty pixels</span><div class="long">Another line that is much longer than the four hundred pixels of the card around it, so the card cuts it</div></section></div></body></html>`)
		case "/clip-frame":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0}.frame{overflow:hidden;white-space:nowrap}</style></head><body>`+filler+
				`<div class="frame">`+strings.Repeat("A very long line of text that runs on and on past the right edge of the window. ", 40)+`</div></body></html>`)
		case "/late-render":
			fmt.Fprint(w, falsePosHead+`</head><body><div id="app"></div><script>setTimeout(function(){document.getElementById("app").innerHTML="<h1>Rendered late by a script</h1><p>This page draws its content a moment after load.</p>"},1200)</script></body></html>`)
		case "/never-renders":
			fmt.Fprint(w, falsePosHead+`</head><body><div id="app"></div></body></html>`)
		case "/missing.png":
			http.NotFound(w, r)
		case "/clip-sr":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0}.sr{position:absolute;right:0;top:100px;width:16px;overflow:hidden}.sr button{width:120px;display:block}</style></head><body>`+filler+
				`<div class="sr"><button>one</button><button>two</button></div>
<span class="sr-only"><button style="position:absolute;left:370px;top:200px;width:100px">hidden</button></span>
<div aria-hidden="true"><button style="position:absolute;left:370px;top:300px;width:100px">aria</button></div>
<button style="position:absolute;left:370px;top:400px;width:100px;clip:rect(0,0,0,0)">tiny</button></body></html>`)
		case "/clip-real":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0}</style></head><body>`+filler+`<button style="position:absolute;left:340px;top:300px;width:120px">Sticks out</button></body></html>`)
		case "/white-dark":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0;background:#111;color:#eee}.mock{width:100%;height:600px;background:#fff}</style></head><body><script>document.documentElement.classList.add('dark')</script><main>`+filler+`<div class="mock">mock</div></main></body></html>`)
		case "/keys":
			fmt.Fprint(w, `<!doctype html><html lang="ja"><head><meta charset="utf-8"></head><body><h1>Keys page with enough visible text</h1>
<p>Render it with <x-warp-megamenu::footer menu="site" /> in the layout.</p>
<p>Close with &lt;/x-warp-megamenu::footer&gt; or @warp-megamenu::footer.</p>
<p><kbd>shop::inline.key</kbd> <samp>shop::sample.key</samp> <code>shop::code.key</code></p>
<span>filament-warp-table::labels.save</span><div>messages::foo.bar</div></body></html>`)
		case "/transparent-hidden":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0}.nav{position:fixed;left:0;top:0;width:320px;height:400px;z-index:1}.cover{position:fixed;left:0;top:0;right:0;bottom:0;background:#fff;z-index:10}</style></head><body>`+filler+
				`<div class="nav" style="transform:translateX(-100%)"><a>Off screen nav</a></div>
<div class="nav"><a>Covered nav</a></div><div class="cover"><p>Opaque page on top</p></div></body></html>`)
		case "/transparent-real":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0}</style></head><body>`+filler+
				`<div style="position:fixed;left:200px;top:20px;width:260px;height:60px"><p style="margin:0">Popover without background</p></div></body></html>`)
		case "/lightbox-media":
			fmt.Fprint(w, falsePosHead+`<style>body{margin:0;background:#111;color:#eee}</style></head><body>`+filler+
				`<img src="/missing.png" width="200" height="100" style="background:#fff;display:block"><iframe src="about:blank" width="300" height="100" style="background:#fff;display:block"></iframe><div style="background:#fff;width:200px;height:50px">real box</div></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func looksOf(t *testing.T, routes []manifest.Route, checks []string, dark bool) map[string][]LooksFinding {
	t.Helper()
	srv := falsePosServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, Dark: dark, RouteSpecs: routes, Looks: &manifest.Looks{Checks: checks, Baseline: filepath.Join(t.TempDir(), "known.json")}})
	out := map[string][]LooksFinding{}
	for _, s := range rep.Shots {
		for _, f := range s.Looks {
			out[s.Spec.Name] = append(out[s.Spec.Name], f)
		}
	}
	return out
}

func TestTransparentOnlyCountsTextOnScreenThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	got := looksOf(t, []manifest.Route{{Name: "hid", Path: "/transparent-hidden"}, {Name: "real", Path: "/transparent-real"}}, []string{"transparent"}, false)
	if len(got["hid"]) != 0 {
		t.Fatalf("off-screen and covered sidebars must not count: %v", got["hid"])
	}
	if n := len(got["real"]); n != 1 || got["real"][0].Check != "transparent" {
		t.Fatalf("a visible transparent popover must count once: %v", got["real"])
	}
}

func TestLightBoxIgnoresReplacedElementsThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	got := looksOf(t, []manifest.Route{{Name: "lb", Path: "/lightbox-media"}}, []string{"light-box"}, true)
	var kinds []string
	for _, f := range got["lb-dark"] {
		if f.Check == "light-box" {
			kinds = append(kinds, f.Kind)
		}
	}
	if len(kinds) != 1 || kinds[0] != "div." {
		t.Fatalf("only the div is a light box, got %v", kinds)
	}
}

func TestBrokenImagesIgnorePlaceholdersThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := falsePosServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "ph", Path: "/images-placeholder"}, {Name: "bad", Path: "/images-broken"}}})
	if n := shotNamed(t, rep, "ph").Audit.BrokenImages; n != 0 {
		t.Fatalf("empty or hidden images must not count, got %d", n)
	}
	if n := shotNamed(t, rep, "bad").Audit.BrokenImages; n != 1 {
		t.Fatalf("one visible image with a missing file must count, got %d", n)
	}
}

func TestStuckLoadingIgnoresProseThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := falsePosServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "prose", Path: "/loading-prose"}, {Name: "stuck", Path: "/loading-stuck"}}})
	if shotNamed(t, rep, "prose").Audit.StuckLoading {
		t.Fatal("a sentence that contains 集計しています is not a loading indicator")
	}
	if !shotNamed(t, rep, "stuck").Audit.StuckLoading {
		t.Fatal("a visible 読み込み中… must still count")
	}
}

// A frozen right column paints an opaque background over the right part of scrolled text and draws its own text there:
// only the visible part of the older text may count. The fill covers 37% of the number (under the 50% that drops it).
func TestCanvasOverlapTrimsPartlyCoveredTextThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	got := looksOf(t, []manifest.Route{{Name: "frozen", Path: "/canvas-frozen"}, {Name: "plain", Path: "/canvas-overlap"}}, []string{"text-overlap"}, false)
	if len(got["frozen"]) != 0 {
		t.Fatalf("text under an opaque fill is hidden, so it cannot overlap: %v", got["frozen"])
	}
	if len(got["plain"]) != 1 {
		t.Fatalf("two canvas texts drawn over each other must count once: %v", got["plain"])
	}
}

func TestClippedElementsSkipHiddenLayersThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := falsePosServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, Mobile: true, All: true, RouteSpecs: []manifest.Route{{Name: "sr", Path: "/clip-sr"}, {Name: "real", Path: "/clip-real"}}})
	checked := 0
	for _, s := range rep.Shots {
		if s.Spec.Width > narrowWidth {
			continue
		}
		switch {
		case strings.HasPrefix(s.Spec.Name, "sr"):
			checked++
			if s.Audit.ClippedElements != 0 {
				t.Fatalf("%s: buttons clipped by an ancestor or hidden for screen readers must not count, got %d", s.Spec.Name, s.Audit.ClippedElements)
			}
		case strings.HasPrefix(s.Spec.Name, "real"):
			checked++
			if s.Audit.ClippedElements != 1 {
				t.Fatalf("%s: a real button past the right edge must count, got %d", s.Spec.Name, s.Audit.ClippedElements)
			}
		}
	}
	if checked < 2 {
		t.Fatalf("expected phone-width shots for both pages, checked %d", checked)
	}
}

func TestDarkWhiteLeakModesThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := falsePosServer()
	defer srv.Close()
	route := []manifest.Route{{Name: "w", Path: "/white-dark"}}
	leaks := func(rep *Report) int {
		n := 0
		for _, s := range rep.Shots {
			if !s.Spec.Dark {
				continue
			}
			for _, is := range s.Issues {
				if strings.Contains(is, "white background leak") {
					n++
				}
			}
		}
		return n
	}
	if n := leaks(runLooksPages(t, Options{BaseURL: srv.URL, Dark: true, RouteSpecs: route})); n == 0 {
		t.Fatal("with looks off the generic white leak must still be raised")
	}
	if n := leaks(runLooksPages(t, Options{BaseURL: srv.URL, Dark: true, RouteSpecs: route, IgnoreSelectors: []string{".mock"}})); n != 0 {
		t.Fatalf("ignore_selectors must excuse the element, got %d", n)
	}
	looks := &manifest.Looks{Checks: []string{"light-box"}, Baseline: filepath.Join(t.TempDir(), "known.json")}
	if n := leaks(runLooksPages(t, Options{BaseURL: srv.URL, Dark: true, RouteSpecs: route, Looks: looks})); n != 0 {
		t.Fatalf("with looks light-box on the generic issue must not be raised, got %d", n)
	}
}

func TestKeyPatternIgnoresTagsAndCodeThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := falsePosServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{
		BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "keys", Path: "/keys"}},
		Looks: &manifest.Looks{Locales: []string{"ja"}, LocaleParam: "lang", Baseline: filepath.Join(t.TempDir(), "known.json"), Checks: []string{"keys"}},
	})
	var samples []string
	for _, f := range shotNamed(t, rep, "keys-ja").Looks {
		if f.Check == "keys" {
			samples = append(samples, f.Sample)
		}
	}
	got := strings.Join(samples, " ")
	if !strings.Contains(got, "filament-warp-table::labels.save") || !strings.Contains(got, "messages::foo.bar") {
		t.Fatalf("real raw keys must count: %v", samples)
	}
	if len(samples) != 2 {
		t.Fatalf("tags written in text and code-ish elements must not count: %v", samples)
	}
}

func TestWantSnapshotLimitsWarnShots(t *testing.T) {
	o := Options{warnSnapshots: &atomic.Int32{}}
	if !o.wantSnapshot("FAIL") || o.wantSnapshot("PASS") {
		t.Fatal("FAIL always saves, PASS never")
	}
	saved := 0
	for i := 0; i < 50; i++ {
		if o.wantSnapshot("WARN") {
			saved++
		}
	}
	if saved != maxWarnSnapshots {
		t.Fatalf("saved %d WARN snapshots, want %d", saved, maxWarnSnapshots)
	}
	o.Snapshots = true
	if !o.wantSnapshot("WARN") || !o.wantSnapshot("PASS") {
		t.Fatal("--snapshots saves every shot")
	}
}

func TestSlowRenderingPageIsNotEmptyThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	srv := falsePosServer()
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "late", Path: "/late-render"}, {Name: "never", Path: "/never-renders"}, {Name: "full", Path: "/clip-real"}}})
	empty := func(name string) bool {
		for _, is := range shotNamed(t, rep, name).Issues {
			if strings.Contains(is, "page appears empty") {
				return true
			}
		}
		return false
	}
	if empty("late") {
		t.Fatal("a page that draws after 1.2s must not be called empty")
	}
	if !empty("never") {
		t.Fatal("a page that never draws must still be called empty")
	}
	if empty("full") {
		t.Fatal("a page with content must not be called empty")
	}
}

func TestSettleEmptyPageReturnsAtOnceWhenNotEmpty(t *testing.T) {
	full := DOMAudit{TextLength: 100}
	start := time.Now()
	got := settleEmptyPage(full, 0, func() (DOMAudit, bool) { t.Fatal("must not re-run"); return DOMAudit{}, false })
	if got.TextLength != 100 || time.Since(start) > 100*time.Millisecond {
		t.Fatalf("a page with text must return at once: %+v after %v", got, time.Since(start))
	}
}

// Clipped boxes nest: only the innermost one is reported, and a frame of the page that spills sideways is the horizontal
// scroll check's business, not a clipped box.
func TestClippedReportsTheInnermostBoxAndSkipsPageFramesThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	got := looksOf(t, []manifest.Route{{Name: "nested", Path: "/clip-nested"}, {Name: "frame", Path: "/clip-frame"}}, []string{"clipped"}, false)
	if f := got["nested"]; len(f) != 1 || f[0].Kind != "span.cut" {
		t.Fatalf("only the span that cuts its own text must count: %v", f)
	}
	if f := got["frame"]; len(f) != 0 {
		t.Fatalf("a page frame wider than the window is not a clipped box: %v", f)
	}
}

// A raw key on screen is found on the default language run too, with no locale switching configured.
func TestKeysAreFoundWithoutLocaleVariantsThroughChrome(t *testing.T) {
	chromeOrSkip(t)
	got := looksOf(t, []manifest.Route{{Name: "keys", Path: "/keys"}}, []string{"keys"}, false)
	var samples []string
	for _, f := range got["keys"] {
		if f.Check == "keys" {
			samples = append(samples, f.Sample)
		}
	}
	joined := strings.Join(samples, " ")
	if len(samples) != 2 || !strings.Contains(joined, "filament-warp-table::labels.save") || !strings.Contains(joined, "messages::foo.bar") {
		t.Fatalf("the two raw keys must count on the default run and nothing else: %v", samples)
	}
}
