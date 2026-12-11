package audit

import (
	"context"
	_ "embed"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

//go:embed inspect_page.js
var inspectPageJS string

// InspectField is one form control of a page, with the shortest selector that finds only it.
type InspectField struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Required    bool     `json:"required"`
	Constraints []string `json:"constraints"`
	Selector    string   `json:"selector"`
	Value       string   `json:"value"`            // the current value, cut at 40 characters ("" for a password)
	LabelShared bool     `json:"label_not_unique"` // another visible control has the same label, so label: cannot name this one
	LabelNth    int      `json:"label_nth"`        // this control's place among the visible controls with that label (1-based; 0 when unknown)
	LabelCount  int      `json:"label_count"`      // how many visible controls have that label
}

// InspectTable is the first data table of a page: its headers and first rows.
type InspectTable struct {
	Headers []string   `json:"headers"`
	Total   int        `json:"total"`
	Rows    [][]string `json:"rows"`
}

// InspectButton is a button-like control of a page.
type InspectButton struct {
	Label    string `json:"label"`
	Kind     string `json:"kind"` // submit, opens dialog, link, unknown
	Selector string `json:"selector"`
}

// InspectSurface counts the canvases or grids of a page.
type InspectSurface struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
	W     int    `json:"w"`
	H     int    `json:"h"`
}

// PageInspect is what a rendered page offers to a scenario.
type PageInspect struct {
	Path           string           `json:"path"`
	Title          string           `json:"title"`
	Forms          int              `json:"forms"`
	Fields         []InspectField   `json:"fields"`
	Buttons        []InspectButton  `json:"buttons"`
	Surfaces       []InspectSurface `json:"surfaces"`
	Unstable       int              `json:"unstable"`        // controls left out because no short stable selector exists
	UnstableFields int              `json:"unstable_fields"` // the same, form controls only
	UnstableItems  []string         `json:"unstable_items"`  // the first few of them, by label or role
	Table          *InspectTable    `json:"table"`
	Create         []string         `json:"create"` // same-origin links ending in /create
	Edit           []string         `json:"edit"`   // first same-origin link ending in /edit
	Nav            []string         `json:"nav"`    // links inside navigation landmarks
	Requested      string           `json:"-"`
	Final          string           `json:"-"` // path the navigation ended on, when it differs from Requested
	AfterSteps     int              `json:"-"` // set when the page was read after this many steps ran
}

// Session is a logged-in Chrome browser context that opens pages one by one for inspection.
type Session struct {
	browser *cdp.Browser
	ctxID   string
	opts    Options
	baseURL string
}

// OpenSession connects to Chrome and logs in the way `check` does (default login only; session cookies are cached).
func OpenSession(ctx context.Context, opts Options) (*Session, error) {
	if opts.BaseURL == "" {
		return nil, fmt.Errorf("url is required")
	}
	browser, err := cdp.ConnectOrLaunch(ctx, opts.ChromeBin, opts.ReuseBrowser)
	if err != nil {
		return nil, err
	}
	runContext, err := browser.CreateContext(ctx)
	if err != nil {
		browser.Close()
		return nil, fmt.Errorf("create browser context: %w", err)
	}
	s := &Session{browser: browser, ctxID: runContext, opts: opts, baseURL: strings.TrimRight(opts.BaseURL, "/")}
	if opts.Email != "" && opts.Password != "" {
		login := opts.LoginURL
		if login == "" {
			login = s.baseURL + "/login"
		}
		identity := loginCacheIdentity("default", opts.Email, opts.LoginURL, opts.Headers, opts.Cookies)
		need := true
		if opts.SessionCache && loadCachedSession(ctx, browser, runContext, s.baseURL, identity) && sessionStillValid(ctx, browser, runContext, s.baseURL, login) {
			need = false
		}
		if need {
			if err := performFormLoginInContext(ctx, browser, runContext, login, opts.Email, opts.Password, opts.Headers, opts.Cookies, opts.SessionCache, s.baseURL, identity); err != nil {
				s.Close()
				return nil, fmt.Errorf("form login failed: %w", err)
			}
		}
	}
	return s, nil
}

// Close disposes the browser context and releases the browser.
func (s *Session) Close() {
	s.browser.DisposeContext(context.Background(), s.ctxID)
	s.browser.Close()
}

// BaseURL is the session's base URL without a trailing slash.
func (s *Session) BaseURL() string { return s.baseURL }

// RoutePath turns an absolute URL of the app into the route form used in loupe.yaml (path and query).
func (s *Session) RoutePath(full string) string {
	u, err := url.Parse(full)
	if err != nil || u.Host == "" {
		return full
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	return p
}

// Inspect opens route in a fresh tab (1440x900) and reads its controls. It changes nothing on the page.
func (s *Session) Inspect(ctx context.Context, route string) (*PageInspect, error) {
	target := resolveRouteURL(s.baseURL, route)
	tab, err := s.browser.NewTabInContext(s.ctxID)
	if err != nil {
		return nil, err
	}
	defer s.browser.CloseTab(tab.ID)
	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	_, _ = cl.Call(ctx, "Page.enable", nil)
	_, _ = cl.Call(ctx, "Network.enable", nil)
	if _, err := cl.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 900, "deviceScaleFactor": 1, "mobile": false}); err != nil {
		return nil, err
	}
	applyHeadersAndCookies(ctx, cl, target, s.opts.Headers, s.opts.Cookies)
	if err := navigate(ctx, cl, target); err != nil {
		return nil, err
	}
	if err := evalStepPromiseJS(ctx, cl, `new Promise(resolve=>document.readyState==="complete"?resolve(""):window.addEventListener("load",()=>resolve(""),{once:true}))`); err != nil {
		return nil, err
	}
	waitStable(ctx, cl, 150, 2500)
	var page PageInspect
	if err := readJS(ctx, cl, inspectPageJS, &page); err != nil {
		return nil, fmt.Errorf("inspect %s: %w", route, err)
	}
	page.Requested = s.RoutePath(target)
	page.Final = page.Path
	return &page, nil
}

// InspectMany inspects routes with up to concurrency tabs at once; results keep the order of routes. A route that
// could not be opened has a nil result and its error in errs.
func (s *Session) InspectMany(ctx context.Context, routes []string, concurrency int) ([]*PageInspect, []error) {
	if concurrency <= 0 {
		concurrency = 6
	}
	pages := make([]*PageInspect, len(routes))
	errs := make([]error, len(routes))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, r := range routes {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, r string) {
			defer wg.Done()
			defer func() { <-sem }()
			pctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			pages[i], errs[i] = s.Inspect(pctx, r)
		}(i, r)
	}
	wg.Wait()
	return pages, errs
}

// DiscoverRoutes lists the app's pages the way `check` finds them: the manifest's routes, else the home page's
// navigation links. It returns route paths (not absolute URLs), starting with the home page.
func (s *Session) DiscoverRoutes(ctx context.Context) ([]string, *PageInspect, error) {
	routes := []string{}
	seen := map[string]bool{}
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			routes = append(routes, p)
		}
	}
	var cookies []manifest.Cookie
	for _, c := range s.opts.Cookies {
		cookies = append(cookies, manifest.Cookie{Name: c.Name, Value: c.Value})
	}
	m, _ := manifest.Fetch(ctx, s.baseURL, s.opts.ManifestURL, s.opts.Headers, cookies)
	home, err := s.Inspect(ctx, "/")
	if err != nil {
		return nil, nil, err
	}
	add(s.RoutePath(resolveRouteURL(s.baseURL, "/")))
	if m != nil {
		for _, r := range m.Routes {
			add(s.RoutePath(resolveRouteURL(s.baseURL, r.Path)))
		}
		return routes, home, nil
	}
	for _, full := range DiscoverSidebarPages(s.baseURL, absoluteLinks(s.baseURL, home.Nav), 0) {
		add(s.RoutePath(full))
	}
	return routes, home, nil
}

func absoluteLinks(base string, paths []string) []string {
	u, err := url.Parse(base)
	if err != nil {
		return paths
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, u.Scheme+"://"+u.Host+p)
	}
	return out
}
