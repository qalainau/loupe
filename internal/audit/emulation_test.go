package audit

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qalainau/loupe/internal/manifest"
)

func TestLoginRedirectIssue(t *testing.T) {
	cfg := []string{"/admin/auth"}
	cases := []struct {
		name, req, final string
		expect           int
		want             string
	}{
		{"redirect to login", "http://x/secret", "http://x/login", 0, "redirected to the login page (/login)"},
		{"nested sign-in", "http://x/app/home", "http://x/app/sign-in/", 0, "redirected to the login page (/app/sign-in)"},
		{"configured login path", "http://x/admin", "http://x/admin/auth?next=/admin", 0, "redirected to the login page (/admin/auth)"},
		{"same path", "http://x/secret", "http://x/secret", 0, ""},
		{"query only", "http://x/secret?a=1", "http://x/secret?a=2", 0, ""},
		{"asked for the login page", "http://x/login", "http://x/login", 0, ""},
		{"login redirects to login", "http://x/signin", "http://x/login", 0, ""},
		{"configured login redirects", "http://x/admin/auth", "http://x/admin/login", 0, ""},
		{"not a login page", "http://x/secret", "http://x/home", 0, ""},
		{"login as a middle segment", "http://x/secret", "http://x/login/help", 0, ""},
		{"expect 302", "http://x/secret", "http://x/login", 302, ""},
		{"expect 401", "http://x/secret", "http://x/login", 401, ""},
		{"expect 403", "http://x/secret", "http://x/login", 403, ""},
		{"no final url", "http://x/secret", "", 0, ""},
	}
	for _, c := range cases {
		if got := loginRedirectIssue(c.req, c.final, c.expect, cfg); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEvaluateDocumentSkipsNonHTML(t *testing.T) {
	json := DOMAudit{ContentType: "application/json", TextLength: 3, NavigationStatus: 200, FinalURL: "http://x/login"}
	status, issues, nonHTML := evaluateDocument(ShotSpec{URL: "http://x/data.json"}, json, Options{}, false, []string{"e"}, nil, nil, nil)
	if status != "PASS" || len(issues) != 0 || !nonHTML {
		t.Fatalf("json: %s %v %v", status, issues, nonHTML)
	}
	// The HTTP contract still applies to a non-HTML response.
	status, _, _ = evaluateDocument(ShotSpec{URL: "http://x/data.json", ExpectStatus: 201}, json, Options{}, false, nil, nil, nil, nil)
	if status != "FAIL" {
		t.Fatalf("expect_status on json: %s", status)
	}
	html := DOMAudit{ContentType: "text/html", TextLength: 3}
	if status, _, nonHTML := evaluateDocument(ShotSpec{URL: "http://x/"}, html, Options{}, false, nil, nil, nil, nil); status != "FAIL" || nonHTML {
		t.Fatalf("an empty html page still fails: %s %v", status, nonHTML)
	}
	for ct, want := range map[string]bool{"": true, "text/html; charset=utf-8": true, "application/xhtml+xml": true, "application/json": false, "application/manifest+json": false, "text/plain": false} {
		if isHTMLContentType(ct) != want {
			t.Errorf("isHTMLContentType(%q) != %v", ct, want)
		}
	}
}

func TestLocaleAndHeaders(t *testing.T) {
	if (ShotSpec{}).localeOf() != "en-US" || (ShotSpec{Lang: "pt_BR"}).localeOf() != "pt-BR" || (ShotSpec{Lang: "zh_CN"}).localeOf() != "zh-CN" || (ShotSpec{Lang: "ja"}).localeOf() != "ja" {
		t.Fatal("locale tags")
	}
	got := withAcceptLanguage(map[string]string{"X-A": "1"}, "ja")
	if got["Accept-Language"] != "ja" || got["X-A"] != "1" {
		t.Fatalf("%v", got)
	}
	user := map[string]string{"accept-language": "de"}
	if got := withAcceptLanguage(user, "ja"); len(got) != 1 || got["accept-language"] != "de" {
		t.Fatalf("a user header must win: %v", got)
	}
}

func TestViewportTouchValidation(t *testing.T) {
	yes, no := true, false
	if err := ValidateViewports([]Viewport{{Name: "a", Width: 1, Height: 1, Mobile: true, Touch: &no}}); err == nil {
		t.Fatal("mobile with touch: false must be rejected")
	}
	if err := ValidateViewports([]Viewport{{Name: "a", Width: 1, Height: 1, Mobile: true}, {Name: "b", Width: 1, Height: 1, Touch: &yes}, {Name: "c", Width: 1, Height: 1, Touch: &no}}); err != nil {
		t.Fatal(err)
	}
	specs := viewportSpecs(ShotSpec{Name: "p"}, []Viewport{{Name: "m", Width: 1, Height: 1, Mobile: true}, {Name: "t", Width: 1, Height: 1, Touch: &yes}, {Name: "d", Width: 1, Height: 1}})
	if !specs[0].touchOn() || !specs[1].touchOn() || specs[1].Mobile || specs[2].touchOn() {
		t.Fatalf("%+v", specs)
	}
	if g := groupSpecs(specs); len(g) != 3 {
		t.Fatalf("mobile, touch-only and desktop each load the page on their own: %d groups", len(g))
	}
}

func shotNamed(t *testing.T, rep *Report, name string) ShotResult {
	t.Helper()
	for _, s := range rep.Shots {
		if s.Spec.Name == name {
			return s
		}
	}
	t.Fatalf("no shot %q in %d shots", name, len(rep.Shots))
	return ShotResult{}
}

func TestBrowserTouchEmulation(t *testing.T) {
	chromeOrSkip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html lang="en"><head><title>x</title><style>.coarse{display:none}@media (pointer: coarse){.coarse{display:block}}</style></head>
<body><h1>Touch emulation fixture with enough text</h1><div class="coarse">coarse pointer only</div>
<script>window.addEventListener('load', () => { const shown = getComputedStyle(document.querySelector('.coarse')).display === 'block';
document.title = ['ontouchstart' in window, navigator.maxTouchPoints, shown, matchMedia('(hover: none)').matches].join(',') })</script></body></html>`)
	}))
	defer srv.Close()
	// Run twice with the viewports in both orders, so a tab that was touch-enabled is reused as a desktop tab and the other way round.
	for _, rep := range []*Report{
		runLooksPages(t, Options{BaseURL: srv.URL, Dark: true, Mobile: true, Concurrency: 1, RouteSpecs: []manifest.Route{{Name: "page", Path: "/"}}}),
		runLooksPages(t, Options{BaseURL: srv.URL, Concurrency: 1, RouteSpecs: []manifest.Route{{Name: "page", Path: "/"}}, Viewports: []Viewport{
			{Name: "phone", Width: 390, Height: 800, Mobile: true}, {Name: "desk", Width: 1200, Height: 800},
			{Name: "narrow", Width: 500, Height: 800, Touch: ptr(true)}}}),
	} {
		var sawDesktop, sawMobile bool
		for _, s := range rep.Shots {
			touch := s.Spec.touchOn()
			want := "false,0,false,false"
			if touch {
				want = "true,5,true,true"
			}
			if s.Audit.Title != want {
				t.Errorf("%s (touch=%v): title %q, want %q", s.Spec.Name, touch, s.Audit.Title, want)
			}
			sawDesktop = sawDesktop || !touch
			sawMobile = sawMobile || touch
		}
		if !sawDesktop || !sawMobile {
			t.Fatalf("need a touch and a non-touch shot in one run: %d shots", len(rep.Shots))
		}
	}
}

func TestBrowserWebGL(t *testing.T) {
	chromeOrSkip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html lang="en"><head><title>x</title></head><body><h1>WebGL availability fixture text</h1>
<script>document.title = String(!!document.createElement('canvas').getContext('webgl2'))</script></body></html>`)
	}))
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, RouteSpecs: []manifest.Route{{Name: "page", Path: "/"}}})
	if got := shotNamed(t, rep, "page").Audit.Title; got != "true" {
		t.Fatalf("webgl2 available: %q", got)
	}
}

func TestBrowserLocaleIsDeterministic(t *testing.T) {
	chromeOrSkip(t)
	var mu sync.Mutex
	langs := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		langs[r.URL.Path+"?"+r.URL.RawQuery] = r.Header.Get("Accept-Language")
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html lang="en"><head><title>x</title></head><body><h1>Locale fixture with enough text</h1>
<script>document.title = navigator.language + '|' + new Intl.DateTimeFormat().resolvedOptions().locale</script></body></html>`)
	}))
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, Mobile: true, RouteSpecs: []manifest.Route{{Name: "page", Path: "/"}},
		Looks: &manifest.Looks{Locales: []string{"pt_BR"}, LocaleParam: "lang", Checks: []string{"lang"}}})
	for name, want := range map[string]string{"page": "en-US|en-US", "page-mobile": "en-US|en-US", "page-pt_BR": "pt-BR|pt-BR"} {
		if got := shotNamed(t, rep, name).Audit.Title; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	mu.Lock()
	if langs["/?"] != "en-US" || !strings.HasPrefix(langs["/?lang=pt_BR"], "pt-BR") {
		t.Errorf("Accept-Language sent: %v", langs)
	}
	mu.Unlock()

	// An explicit header wins over the default, the navigator language still follows the locale override.
	mu.Lock()
	langs = map[string]string{}
	mu.Unlock()
	runLooksPages(t, Options{BaseURL: srv.URL, Headers: map[string]string{"accept-language": "de-DE"}, RouteSpecs: []manifest.Route{{Name: "page", Path: "/"}}})
	mu.Lock()
	defer mu.Unlock()
	if langs["/?"] != "de-DE" {
		t.Errorf("explicit Accept-Language must win: %v", langs)
	}
}

func TestBrowserLoginRedirectFailsAndJSONIsSkipped(t *testing.T) {
	chromeOrSkip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/secret":
			http.Redirect(w, r, "/login", http.StatusFound)
		case "/login":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html lang="en"><head><title>Sign in</title></head><body><h1>Sign in to continue to the app</h1><form><input name="email"><button>Go</button></form></body></html>`)
		case "/data.json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true}`)
		case "/app.webmanifest":
			w.Header().Set("Content-Type", "application/manifest+json")
			fmt.Fprint(w, `{"name":"Loupe fixture app","display":"standalone"}`)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html lang="en"><head><title>Home</title></head><body><h1>A normal page with enough text</h1></body></html>`)
		}
	}))
	defer srv.Close()
	rep := runLooksPages(t, Options{BaseURL: srv.URL, RouteSpecs: []manifest.Route{
		{Name: "secret", Path: "/secret"}, {Name: "login", Path: "/login"}, {Name: "home", Path: "/home"},
		{Name: "denied", Path: "/secret", ExpectStatus: 302}, {Name: "json", Path: "/data.json"}, {Name: "manifest", Path: "/app.webmanifest"},
	}, Looks: &manifest.Looks{Checks: []string{"lang", "light-box"}}})
	if s := shotNamed(t, rep, "secret"); s.Status != "FAIL" || !strings.Contains(strings.Join(s.Issues, "|"), "redirected to the login page (/login)") {
		t.Errorf("secret: %s %v", s.Status, s.Issues)
	}
	for _, name := range []string{"login", "home", "json", "manifest"} {
		if s := shotNamed(t, rep, name); s.Status != "PASS" || len(s.Issues) != 0 || len(s.Looks) != 0 {
			t.Errorf("%s: %s %v %v", name, s.Status, s.Issues, s.Looks)
		}
	}
	if s := shotNamed(t, rep, "json"); s.ImagePath == "" {
		t.Error("the screenshot of a json response is kept")
	}
	for _, s := range shotNamed2(rep, "denied") {
		if strings.Contains(strings.Join(s.Issues, "|"), "login page") {
			t.Errorf("expect_status 302 must not fail as a login redirect: %v", s.Issues)
		}
	}
}

func shotNamed2(rep *Report, name string) []ShotResult {
	var out []ShotResult
	for _, s := range rep.Shots {
		if s.Spec.Name == name {
			out = append(out, s)
		}
	}
	return out
}
