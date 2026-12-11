package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/ingest"
	"github.com/qalainau/loupe/internal/manifest"
	"github.com/qalainau/loupe/internal/runner"
	"github.com/qalainau/loupe/internal/sheet"
)

// Options configures a Loupe visual check run.
type Options struct {
	Skip             []SkipEntry                       `json:"skip,omitempty"`
	Peers            map[string]PersonaConfig          `json:"-"`
	Fault            string                            `json:"-"`
	SkipIngest       bool                              `json:"-"`
	UnsupportedPages map[string][]manifest.Unsupported `json:"unsupported_pages,omitempty"`
	AutoInputs       bool                              `json:"auto_inputs,omitempty"`
	Probe            bool                              `json:"probe,omitempty"`        // --probe: check editing rules (Esc, context menus) of editable canvases and grids
	ProbeCommit      bool                              `json:"probe_commit,omitempty"` // --probe-commit: also commit typed values and undo them
	ProbeBudgetSec   int                               `json:"probe_budget_sec,omitempty"` // --probe-budget: fixed waiting time per page for the probe (0 = 45 s)
	Viewports        []Viewport                        `json:"viewports,omitempty"`
	IgnoreSelectors  []string                          `json:"ignore_selectors,omitempty"`
	Project          string                            `json:"project,omitempty"`
	BaseURL          string                            `json:"url"`
	OutDir           string                            `json:"out_dir,omitempty"`
	Cmd              string                            `json:"cmd,omitempty"`
	ManifestURL      string                            `json:"manifest_url,omitempty"`
	Routes           []string                          `json:"routes,omitempty"`
	RouteSpecs       []manifest.Route                  `json:"route_specs,omitempty"`
	Resource         string                            `json:"resource,omitempty"`
	All              bool                              `json:"all,omitempty"`
	Persona          string                            `json:"persona,omitempty"`
	Concurrency      int                               `json:"concurrency,omitempty"`
	Dark             bool                              `json:"dark"`
	Mobile           bool                              `json:"mobile"`
	RTL              bool                              `json:"rtl"`
	WaitMs           int                               `json:"wait_ms,omitempty"`
	TimeoutSec       int                               `json:"timeout_sec,omitempty"`
	TimeoutExplicit  bool                              `json:"-"` // --timeout or timeout_sec was given; otherwise the default grows with the planned work
	LoginURL         string                            `json:"login_url,omitempty"`
	Email            string                            `json:"email,omitempty"`
	Password         string                            `json:"password,omitempty"`
	Headers          map[string]string                 `json:"headers,omitempty"`
	Cookies          []CookieSpec                      `json:"cookies,omitempty"`
	ChromeBin        string                            `json:"chrome_bin,omitempty"`
	ReuseBrowser     bool                              `json:"reuse_browser,omitempty"`
	Affected         bool                              `json:"affected,omitempty"`
	Snapshots        bool                              `json:"snapshots,omitempty"`     // always save MHTML DOM snapshots (default: saved on FAIL and on the first 20 WARN shots of a run)
	Filmstrip        bool                              `json:"filmstrip,omitempty"`     // capture a thumbnail after every interaction step
	ReadOnly         bool                              `json:"read_only,omitempty"`     // production safety guard: block POST/PUT/PATCH/DELETE during capture
	SessionCache     bool                              `json:"session_cache,omitempty"` // cache login cookies in .loupe/sessions/ (0600) to skip repeated logins
	Personas         []PersonaConfig                   `json:"personas,omitempty"`      // multi-role/multi-tenant isolated BrowserContexts
	ViewerURL        string                            `json:"viewer_url,omitempty"`    // optional override for Loupe Pro ingest URL
	ConfigPath       string                            `json:"-"`
	TLSWarnDays      int                               `json:"tls_warn_days,omitempty"` // warn when HTTPS cert expires within N days (default 14)
	MaxTTFBMs        int                               `json:"max_ttfb_ms,omitempty"`   // optional TTFB threshold in ms (WARN when exceeded)

	Looks               *manifest.Looks `json:"looks,omitempty"`            // looks: section of loupe.yaml (overrides the manifest's looks defaults)
	LooksOverride       *bool           `json:"-"`                          // --looks / --looks=false
	UpdateLooksBaseline bool            `json:"-"`                          // --update-looks-baseline
	KeyScreensOnly      bool            `json:"key_screens_only,omitempty"` // --all: keep dark/mobile/RTL to key screens only
	KeepLooksBaseline   bool            `json:"-"`                          // --keep-looks-baseline: never lower the looks baseline after a passing run
	RTLExplicit         bool            `json:"-"`                          // the user chose rtl (flag or config), so the manifest's rtl_supported must not add it
	looks               *looksPlan
	warnSnapshots       *atomic.Int32 // WARN shots that saved a snapshot in this run
}

// maxWarnSnapshots is how many WARN shots of one run save an MHTML snapshot unless --snapshots is given. FAIL shots always do.
const maxWarnSnapshots = 20

// wantSnapshot says whether a shot of this status saves an MHTML snapshot.
func (o Options) wantSnapshot(status string) bool {
	switch {
	case o.Snapshots, status == "FAIL":
		return true
	case status == "WARN":
		return o.warnSnapshots == nil || o.warnSnapshots.Add(1) <= maxWarnSnapshots
	}
	return false
}

// PersonaConfig defines an isolated role or SaaS tenant account with its own Chrome BrowserContext.
type PersonaConfig struct {
	Name      string            `yaml:"name" json:"name"`
	Email     string            `yaml:"email,omitempty" json:"email,omitempty"`
	Password  string            `yaml:"password,omitempty" json:"-"` // never serialize password into report.json
	LoginURL  string            `yaml:"login_url,omitempty" json:"login_url,omitempty"`
	Anonymous bool              `yaml:"anonymous,omitempty" json:"anonymous,omitempty"`
	Headers   map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	Cookies   []CookieSpec      `yaml:"cookies,omitempty" json:"cookies,omitempty"`
}

// CookieSpec defines an HTTP cookie injected into Chrome before navigation.
type CookieSpec struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ShotSpec describes a single viewport/theme/persona capture target.
type ShotSpec struct {
	tabs             *journeyTabs
	fault            string
	ExpectStatus     int                        `json:"expect_status,omitempty"`
	Unsupported      []manifest.Unsupported     `json:"unsupported,omitempty"`
	FieldValidation  []manifest.FieldValidation `json:"field_validation,omitempty"`
	RouteName        string                     `json:"route_name,omitempty"`
	Name             string                     `json:"name"`
	URL              string                     `json:"url"`
	Width            int                        `json:"width"`
	Height           int                        `json:"height"`
	Dark             bool                       `json:"dark"`
	RTL              bool                       `json:"rtl"`
	Mobile           bool                       `json:"mobile"`
	Touch            bool                       `json:"touch,omitempty"` // touch emulation without mobile (see Viewport.Touch); mobile implies it
	WaitMs           int                        `json:"wait_ms"`
	Persona          string                     `json:"persona,omitempty"`
	BrowserContextID string                     `json:"-"`
	ExpectComponent  string                     `json:"expect_component,omitempty"`
	ExpectColumns    []string                   `json:"expect_columns,omitempty"`
	ExpectFields     []string                   `json:"expect_fields,omitempty"`
	Steps            []manifest.Step            `json:"steps,omitempty"`
	ExtraHeaders     map[string]string          `json:"-"`
	ExtraCookies     []CookieSpec               `json:"-"`
	Media            map[string]string          `json:"media,omitempty"`   // emulated media features (viewport media:)
	Lang             string                     `json:"lang,omitempty"`    // locale of a looks locale variant
	Variant          string                     `json:"variant,omitempty"` // viewport name this shot belongs to
	Modal            string                     `json:"modal,omitempty"`   // action name of a looks modal shot (URL opens it through looks.modals.param)
	skipViewports    bool
	looks            *looksPlan    // the run's looks plan, for `looks` steps
	looksSteps       *looksStepRun // collects what the `looks` steps of this shot found
}

// DOMAudit holds deterministic layout and runtime checks extracted from the page DOM.
type DOMAudit struct {
	NavigationStatus   int      `json:"navigation_status,omitempty"`
	ContentType        string   `json:"content_type,omitempty"` // document.contentType of the main document
	FinalURL           string   `json:"final_url,omitempty"`    // URL the navigation ended on (after redirects)
	Title              string   `json:"title"`
	H1                 string   `json:"h1"`
	InertiaComponent   string   `json:"inertia_component,omitempty"`
	InertiaColumns     []string `json:"inertia_columns,omitempty"`
	InertiaFields      []string `json:"inertia_fields,omitempty"`
	DOMNodes           int      `json:"dom_nodes"`
	TextLength         int      `json:"text_length"`
	VisibleCanvas      int      `json:"visible_canvas,omitempty"`   // canvases that show and are at least 200x100
	VisibleElements    int      `json:"visible_elements,omitempty"` // elements of body that show (counted up to 20)
	ScrollWidth        int      `json:"scroll_width"`
	ClientWidth        int      `json:"client_width"`
	HorizontalOverflow bool     `json:"horizontal_overflow"`
	OverflowCulprits   []string `json:"overflow_culprits,omitempty"`
	BrokenImages       int      `json:"broken_images"`
	BrokenImageURLs    []string `json:"broken_image_urls,omitempty"` // up to three addresses of broken images
	ClippedElements    int      `json:"clipped_elements"`
	DarkWhiteLeaks     int      `json:"dark_white_leaks,omitempty"`
	A11yMissingAlt     int      `json:"a11y_missing_alt,omitempty"`
	A11yEmptyButtons   int      `json:"a11y_empty_buttons,omitempty"`
	StuckLoading       bool     `json:"stuck_loading,omitempty"`
	UntranslatedKeys   []string `json:"untranslated_keys,omitempty"`
	SidebarLinks       []string `json:"sidebar_links,omitempty"`
	RowLinks           []string `json:"row_links,omitempty"`
	TTFBMs             int64    `json:"ttfb_ms,omitempty"`
	LoadMs             int64    `json:"load_ms,omitempty"`
}

// ShotResult is the outcome of capturing and auditing a single page.
type ShotResult struct {
	Inputs         *InputCoverage `json:"inputs,omitempty"`
	Probe          *ProbeReport   `json:"probe,omitempty"`
	Spec           ShotSpec       `json:"spec"`
	Status         string         `json:"status"` // PASS, WARN, FAIL, SKIPPED (not run: the overall timeout was reached)
	Issues         []string       `json:"issues,omitempty"`
	ConsoleErrors  []string       `json:"console_errors,omitempty"`
	PageExceptions []string       `json:"page_exceptions,omitempty"`
	HTTPFailures   []string       `json:"http_failures,omitempty"`
	NetworkIssues  []NetworkEntry `json:"network_issues,omitempty"`
	ServerTiming   string         `json:"server_timing,omitempty"`
	Steps          []StepResult   `json:"steps,omitempty"`
	Audit          DOMAudit       `json:"audit"`
	DurationMs     int64          `json:"duration_ms"`
	ImagePath      string         `json:"image_path"`
	SnapshotPath   string         `json:"snapshot_path,omitempty"`
	CookiesPath    string         `json:"cookies_path,omitempty"`
	Looks          []LooksFinding `json:"looks,omitempty"`
	looksRan       bool
	looksStepRan   map[string][]string // label of each `looks` step that ran -> the colour variants it measured
	contrastRan    []string            // variant names that ran axe (for the baseline of variants that ran)
	modalActions   []string            // actions found by looks.modals.discover
	modalNone      bool                // the modal action was dismissed without a modal (looks.modals.none_state)
	modalOpened    bool                // the modal action opened
	spa            *spaCount           // counts of this full load for the spa check
	img            image.Image         `json:"-"`
}

// Summary aggregates pass/warn/fail counts across all shots.
type Summary struct {
	Total int `json:"total"`
	Pass  int `json:"pass"`
	Warn  int `json:"warn"`
	Fail  int `json:"fail"`
	// Skipped counts shots that were not run because the overall timeout was reached.
	Skipped int `json:"skipped,omitempty"`
	// Looks counts looks findings per check (total, covered by the baseline, new).
	Looks map[string]LooksTotal `json:"looks,omitempty"`
}

// Report is the top-level JSON output of `loupe check`.
type Report struct {
	ReadOnly         bool                              `json:"read_only,omitempty"`
	UnsupportedPages map[string][]manifest.Unsupported `json:"unsupported_pages,omitempty"`
	SkippedRoutes    []manifest.Unsupported            `json:"skipped_routes,omitempty"`
	ConfigPath       string                            `json:"config_path,omitempty"`
	RunID            string                            `json:"run_id"`
	Project          string                            `json:"project,omitempty"`
	GitBranch        string                            `json:"git_branch,omitempty"`
	GitCommit        string                            `json:"git_commit,omitempty"`
	BaseURL          string                            `json:"base_url"`
	Mode             string                            `json:"mode"` // manifest, explicit, auto, config
	Framework        string                            `json:"framework,omitempty"`
	StartedAt        string                            `json:"started_at"`
	TotalDurationMs  int64                             `json:"total_duration_ms"`
	OutDir           string                            `json:"out_dir"`
	ContactSheet     string                            `json:"contact_sheet"`
	Summary          Summary                           `json:"summary"`
	LooksNotes       []string                          `json:"looks_notes,omitempty"`
	// Incomplete says why the run did not cover everything it planned (the overall timeout was reached); it makes the run exit non-zero.
	Incomplete string       `json:"incomplete,omitempty"`
	TimeoutSec int          `json:"timeout_sec,omitempty"`
	TLS        *TLSInfo     `json:"tls,omitempty"`
	VisualDiff *DiffReport  `json:"visual_diff,omitempty"`
	Shots      []ShotResult `json:"shots"`
}

// DiffReport is the top-level JSON output of `loupe diff`.
type DiffReport struct {
	BaselineDir string             `json:"baseline_dir"`
	CurrentDir  string             `json:"current_dir"`
	DiffSheet   string             `json:"diff_sheet,omitempty"`
	Changed     int                `json:"changed"`
	Unchanged   int                `json:"unchanged"`
	Added       []string           `json:"added,omitempty"`
	Missing     []string           `json:"missing,omitempty"`
	Results     []sheet.DiffResult `json:"results"`
}

// Run executes a full Loupe visual check: optional app launch, optional login,
// manifest-driven or auto-discovery capture, DOM & Inertia contract audits, and Contact Sheet synthesis.
func Run(ctx context.Context, opts Options) (*Report, error) {
	started := time.Now()
	if opts.BaseURL == "" {
		return nil, fmt.Errorf("url is required")
	}
	if err := ValidateViewports(opts.Viewports); err != nil {
		return nil, err
	}
	if len(opts.Viewports) > 0 {
		opts.Dark, opts.Mobile, opts.RTL = false, false, false
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 8
	}
	if opts.TimeoutSec <= 0 {
		opts.TimeoutSec = 60
	}
	if opts.OutDir == "" {
		opts.OutDir = filepath.Join(".loupe", "latest")
	}
	if absOut, err := filepath.Abs(opts.OutDir); err == nil {
		opts.OutDir = absOut
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, err
	}

	// The overall timeout is a timer that cancels the run (not a context deadline) so it can be extended once the amount of
	// planned work is known, and so the run can tell its own timeout from other cancellations.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var timedOut atomic.Bool
	deadline := time.AfterFunc(time.Duration(opts.TimeoutSec)*time.Second, func() { timedOut.Store(true); cancel() })
	defer deadline.Stop()

	proc, err := runner.Start(ctx, opts.Cmd, opts.BaseURL, 25*time.Second)
	if err != nil {
		return nil, err
	}
	defer proc.Stop()

	browser, err := cdp.ConnectOrLaunch(ctx, opts.ChromeBin, opts.ReuseBrowser)
	if err != nil {
		return nil, err
	}
	defer browser.Close()

	baseURL := strings.TrimRight(opts.BaseURL, "/")
	// Reuse the Chrome process, never its identity or persistent site storage.
	runContext, err := browser.CreateContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("create audit browser context: %w", err)
	}
	defer browser.DisposeContext(context.Background(), runContext)
	defaultLogin := loginCacheIdentity("default", opts.Email, opts.LoginURL, opts.Headers, opts.Cookies)

	if opts.Email != "" && opts.Password != "" && len(opts.Personas) == 0 {
		loginURL := opts.LoginURL
		if loginURL == "" {
			loginURL = baseURL + "/login"
		}
		needLogin := true
		if opts.SessionCache && loadCachedSession(ctx, browser, runContext, baseURL, defaultLogin) {
			if sessionStillValid(ctx, browser, runContext, baseURL, loginURL) {
				needLogin = false
			}
		}
		if needLogin {
			if err := performFormLoginInContext(ctx, browser, runContext, loginURL, opts.Email, opts.Password, opts.Headers, opts.Cookies, opts.SessionCache, baseURL, defaultLogin); err != nil {
				return nil, fmt.Errorf("form login failed: %w", err)
			}
		}
	}

	// Prepare isolated BrowserContexts for multi-persona / multi-tenant runs.
	personaContexts := make(map[string]string)
	if len(opts.Personas) > 0 {
		for _, p := range opts.Personas {
			bcID, err := browser.CreateContext(ctx)
			if err != nil {
				return nil, fmt.Errorf("create browser context for persona %q: %w", p.Name, err)
			}
			personaContexts[p.Name] = bcID
			defer browser.DisposeContext(context.Background(), bcID)

			if !p.Anonymous && p.Email != "" && p.Password != "" {
				lURL := p.LoginURL
				if lURL == "" {
					lURL = opts.LoginURL
				}
				if lURL == "" {
					lURL = baseURL + "/login"
				}
				cacheKey := loginCacheIdentity(p.Name, p.Email, lURL, p.Headers, p.Cookies)
				needLogin := true
				if opts.SessionCache && loadCachedSession(ctx, browser, bcID, baseURL, cacheKey) {
					if sessionStillValid(ctx, browser, bcID, baseURL, lURL) {
						needLogin = false
					}
				}
				if needLogin {
					if err := performFormLoginInContext(ctx, browser, bcID, lURL, p.Email, p.Password, p.Headers, p.Cookies, opts.SessionCache, baseURL, cacheKey); err != nil {
						return nil, fmt.Errorf("login for persona %q: %w", p.Name, err)
					}
				}
			}
		}
	}

	var (
		mode       = "auto"
		framework  = ""
		shots      []ShotResult
		specs      []ShotSpec
		saveHashes func([]ShotResult) error
	)

	var skippedRoutes []manifest.Unsupported
	filterReadOnly := func(routes []manifest.Route) []manifest.Route {
		var skipped []manifest.Unsupported
		routes, skipped = applySkips(routes, opts.Skip)
		skippedRoutes = append(skippedRoutes, skipped...)
		if !opts.ReadOnly {
			return routes
		}
		var kept []manifest.Route
		for _, r := range routes {
			if r.SideEffects || slices.ContainsFunc(r.Steps, func(s manifest.Step) bool { return s.Action == "arm_cleanup" }) {
				skippedRoutes = append(skippedRoutes, manifest.Unsupported{Field: r.Name, Reason: "side effects disabled in read-only mode"})
				continue
			}
			kept = append(kept, r)
		}
		return kept
	}
	var discoveryVariants []ShotSpec
	var manifestViewportsNote string
	opts.looks = resolveLooks(opts, nil)
	opts.warnSnapshots = &atomic.Int32{}
	captureDiscovery := func(spec ShotSpec) (ShotResult, error) {
		spec.BrowserContextID = runContext
		variants := viewportSpecs(spec, opts.Viewports)
		discoveryVariants = append(discoveryVariants, variants[1:]...)
		return captureShot(ctx, browser, variants[0], opts)
	}
	if len(opts.RouteSpecs) > 0 {
		mode = "config"
		specs = buildSpecsFromManifest(baseURL, &manifest.Manifest{
			Version: "1",
			Routes:  filterReadOnly(opts.RouteSpecs),
		}, opts)
	} else if len(opts.Routes) > 0 {
		mode = "explicit"
		for _, r := range opts.Routes {
			fullURL := resolveRouteURL(baseURL, r)
			name := sanitizeName(r)
			specs = append(specs, ShotSpec{Name: name, URL: fullURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs})
			if opts.Dark {
				specs = append(specs, ShotSpec{Name: name + "-dark", URL: fullURL, Width: 1440, Height: 900, Dark: true, WaitMs: opts.WaitMs})
			}
			if opts.Mobile {
				specs = append(specs, ShotSpec{Name: name + "-mobile", URL: fullURL, Width: 390, Height: 844, Mobile: true, WaitMs: opts.WaitMs})
			}
			if opts.RTL {
				specs = append(specs, ShotSpec{Name: name + "-rtl", URL: fullURL, Width: 1440, Height: 900, RTL: true, WaitMs: opts.WaitMs})
			}
		}
	} else {
		// Try Loupe Manifest first (e.g. Asaka WithLoupe / Laravel / Filament adapter)
		mCookies := make([]manifest.Cookie, 0, len(opts.Cookies))
		for _, c := range opts.Cookies {
			mCookies = append(mCookies, manifest.Cookie{Name: c.Name, Value: c.Value})
		}
		m, _ := manifest.Fetch(ctx, baseURL, opts.ManifestURL, opts.Headers, mCookies)
		if m != nil {
			mode = "manifest"
			framework = m.Framework
			opts.looks = resolveLooks(opts, m)
			if views, note := manifestViewports(opts, m); note != "" {
				manifestViewportsNote = note
			} else if len(views) > 0 {
				opts.Viewports = views
				opts.Dark, opts.Mobile, opts.RTL = false, false, false
			}
			for _, sr := range m.SkippedRoutes {
				skippedRoutes = append(skippedRoutes, manifest.Unsupported{Field: sr.Path, Reason: sr.Reason})
			}
			m.Routes = filterReadOnly(m.Routes)
			if opts.Affected {
				var affectedRoutes []manifest.Route
				if opts.AutoInputs || opts.Probe || len(opts.Viewports) > 0 || len(opts.IgnoreSelectors) > 0 || opts.Email != "" || len(opts.Cookies)+len(opts.Headers)+len(opts.Personas) > 0 || opts.Persona != "" {
					parts := []any{m.AssetsHash, opts.Viewports, opts.IgnoreSelectors, opts.AutoInputs, defaultLogin, opts.Persona, personaIdentity(opts.Personas)}
					if opts.Probe {
						// A result without the probe must not let a run with it skip the route.
						parts = append(parts, "probe", opts.ProbeCommit)
					}
					identity, _ := json.Marshal(parts)
					m.AssetsHash = string(identity)
				}
				affectedRoutes, saveHashes = filterAffectedRoutes(m, filepath.Join(filepath.Dir(opts.OutDir), "manifest-hashes.json"))
				mCopy := *m
				mCopy.Routes = affectedRoutes
				m = &mCopy
			}
			specs = buildSpecsFromManifest(baseURL, m, opts)
		} else {
			// Generic auto-discovery fallback
			dashSpec := ShotSpec{Name: "home", URL: baseURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs + 100}
			dashRes, err := captureDiscovery(dashSpec)
			if err != nil {
				return nil, fmt.Errorf("capture home: %w", err)
			}
			shots = append(shots, dashRes)

			if opts.Dark {
				specs = append(specs, ShotSpec{Name: "home-dark", URL: baseURL, Width: 1440, Height: 900, Dark: true, WaitMs: opts.WaitMs})
			}
			if opts.Mobile {
				specs = append(specs, ShotSpec{Name: "home-mobile", URL: baseURL, Width: 390, Height: 844, Mobile: true, WaitMs: opts.WaitMs})
			}
			if opts.RTL {
				specs = append(specs, ShotSpec{Name: "home-rtl", URL: baseURL, Width: 1440, Height: 900, RTL: true, WaitMs: opts.WaitMs})
			}

			if opts.All {
				// Generic --all sweep: every same-prefix sidebar link. It used to stop at 20 pages without saying so.
				discovered := DiscoverSidebarPages(baseURL, dashRes.Audit.SidebarLinks, 0)
				for _, pageURL := range discovered {
					name := sanitizeName(strings.TrimPrefix(pageURL, baseURL))
					if name == "" || name == "root" {
						continue
					}
					specs = append(specs, ShotSpec{Name: name, URL: pageURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs})
					if opts.Dark {
						specs = append(specs, ShotSpec{Name: name + "-dark", URL: pageURL, Width: 1440, Height: 900, Dark: true, WaitMs: opts.WaitMs})
					}
					if opts.Mobile {
						specs = append(specs, ShotSpec{Name: name + "-mobile", URL: pageURL, Width: 390, Height: 844, Mobile: true, WaitMs: opts.WaitMs})
					}
				}
			} else {
				slug := opts.Resource
				if slug == "" {
					slug = PickFirstResourceSlug(baseURL, dashRes.Audit.SidebarLinks)
				}
				if slug != "" {
					idxURL := baseURL + "/" + slug
					idxSpec := ShotSpec{Name: slug + "-index", URL: idxURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs + 100}
					idxRes, err := captureDiscovery(idxSpec)
					if err != nil {
						return nil, fmt.Errorf("capture %s index: %w", slug, err)
					}
					shots = append(shots, idxRes)

					if hasCreateLink(baseURL, slug, idxRes.Audit.RowLinks) {
						specs = append(specs, ShotSpec{Name: slug + "-create", URL: idxURL + "/create", Width: 1440, Height: 900, WaitMs: opts.WaitMs})
					}
					viewURL, editURL := DiscoverRecordURLs(baseURL, slug, idxRes.Audit.RowLinks)
					if viewURL != "" {
						specs = append(specs, ShotSpec{Name: slug + "-view", URL: viewURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs})
					}
					if editURL != "" {
						specs = append(specs, ShotSpec{Name: slug + "-edit", URL: editURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs})
					}
					if opts.Mobile {
						specs = append(specs, ShotSpec{Name: slug + "-index-mobile", URL: idxURL, Width: 390, Height: 844, Mobile: true, WaitMs: opts.WaitMs})
					}
				}
			}
		}
	}

	var looksNotes []string
	if manifestViewportsNote != "" {
		looksNotes = append(looksNotes, manifestViewportsNote)
	}
	if opts.looks != nil {
		// Routes written path#action are modal shots: the dark variant and the modal locales only.
		var modalBase []ShotSpec
		var notes []string
		specs, modalBase, notes = opts.looks.splitModalRoutes(specs)
		looksNotes = append(looksNotes, notes...)
		localeSpecs, notes := opts.looks.localeSpecs(specs, opts.Viewports)
		specs = append(specs, localeSpecs...)
		looksNotes = appendUnique(looksNotes, notes...)
		modalSpecs, notes := opts.looks.modalVariants(modalBase, opts.Viewports)
		specs = append(specs, modalSpecs...)
		looksNotes = appendUnique(looksNotes, notes...)
	}
	if len(opts.Viewports) > 0 {
		expanded := discoveryVariants
		for _, spec := range specs {
			if spec.skipViewports {
				expanded = append(expanded, spec)
				continue
			}
			expanded = append(expanded, viewportSpecs(spec, opts.Viewports)...)
		}
		specs = expanded
	}
	if len(opts.Personas) > 0 && len(specs) > 0 {
		specs = expandSpecsForPersonas(specs, opts.Personas, personaContexts)
	}

	manifestRoles := make(map[string]bool)
	for _, spec := range specs {
		if spec.Persona != "" {
			manifestRoles[spec.Persona] = true
		}
	}
	for i := range specs {
		if specs[i].BrowserContextID != "" {
			continue
		}
		id := runContext
		if name := specs[i].Persona; name != "" && len(manifestRoles) > 1 {
			id = personaContexts[name]
			if id == "" {
				id, err = browser.CreateContext(ctx)
				if err != nil {
					return nil, err
				}
				personaContexts[name] = id
				defer browser.DisposeContext(context.Background(), id)
				if opts.Email != "" && opts.Password != "" {
					if err := copyLoginCookies(ctx, browser, runContext, id, baseURL); err != nil {
						return nil, fmt.Errorf("initialize persona %q: %w", name, err)
					}
				}
			}
		}
		specs[i].BrowserContextID = id
	}

	// Locale variants each get their own BrowserContext. Apps often keep the chosen locale in the session, and tabs that
	// share a cookie jar switch it under each other (an `it` page rendered in pt-BR while another tab loaded ?lang=pt_BR).
	localeContexts := make(map[string]string)
	for i := range specs {
		if specs[i].Lang == "" {
			continue
		}
		base := specs[i].BrowserContextID
		key := base + "\x00" + specs[i].Lang
		id := localeContexts[key]
		if id == "" {
			id, err = browser.CreateContext(ctx)
			if err != nil {
				return nil, err
			}
			localeContexts[key] = id
			defer browser.DisposeContext(context.Background(), id)
			if opts.Email != "" && opts.Password != "" && base != "" {
				if err := copyLoginCookies(ctx, browser, base, id, baseURL); err != nil {
					return nil, fmt.Errorf("initialize locale %q: %w", specs[i].Lang, err)
				}
			}
		}
		specs[i].BrowserContextID = id
	}

	// Without an explicit timeout the default grows with the planned work: shots x 3 s / concurrency, at least the default.
	if !opts.TimeoutExplicit {
		scaled := scaledTimeout(len(specs), opts.Concurrency)
		if opts.Probe {
			// The edit probe waits up to its budget (45 s by default) on each page it runs on, after the page's own shots.
			pages := 0
			for _, sp := range specs {
				if opts.probeWanted(sp) {
					pages++
				}
			}
			scaled = max(scaled, opts.TimeoutSec) + int(opts.probeBudget().Seconds())*((pages+max(opts.Concurrency, 1)-1)/max(opts.Concurrency, 1))
		}
		if scaled > opts.TimeoutSec {
			opts.TimeoutSec = scaled
			if remaining := time.Duration(scaled)*time.Second - time.Since(started); remaining > 0 && !timedOut.Load() {
				deadline.Reset(remaining)
			}
		}
		fmt.Fprintf(os.Stderr, "loupe: timeout %d s (%d shots, concurrency %d; --timeout sets it)\n", opts.TimeoutSec, len(specs), opts.Concurrency)
	}

	// runBatch captures specs in parallel groups. Shots that were not reached before the overall timeout come back as
	// SKIPPED (not as hundreds of capture errors from a closed browser).
	notRun := 0
	runBatch := func(batch []ShotSpec) []ShotResult {
		results := make([]ShotResult, len(batch))
		groups := groupSpecs(batch)
		if canReusePages(opts) {
			runGroupsReusingPages(ctx, browser, groups, opts, opts.Concurrency,
				func(r indexedResult) { results[r.idx] = r.res },
				func(g shotGroup) {
					for _, it := range g.items {
						results[it.idx] = ShotResult{Spec: it.spec, Status: "SKIPPED"}
					}
				})
			groups = nil
		}
		sem := make(chan struct{}, opts.Concurrency)
		var wg sync.WaitGroup
		for _, grp := range groups {
			wg.Add(1)
			go func(g shotGroup) {
				defer wg.Done()
				acquired := false
				select {
				case sem <- struct{}{}:
					acquired = true
				case <-ctx.Done():
				}
				if acquired {
					defer func() { <-sem }()
				}
				if ctx.Err() != nil {
					for _, it := range g.items {
						results[it.idx] = ShotResult{Spec: it.spec, Status: "SKIPPED"}
					}
					return
				}
				for _, r := range captureGroup(ctx, browser, g, opts) {
					results[r.idx] = r.res
				}
			}(grp)
		}
		wg.Wait()
		if timedOut.Load() {
			for i := range results {
				if results[i].Status != "SKIPPED" && (onlyCaptureErrors(results[i].Issues) || mentionsCancel(results[i].Issues)) {
					results[i] = ShotResult{Spec: results[i].Spec, Status: "SKIPPED"}
				}
			}
		}
		for _, r := range results {
			if r.Status == "SKIPPED" {
				notRun++
			}
		}
		return results
	}
	if len(specs) > 0 {
		endBatch := stage("batch wall time")
		shots = append(shots, runBatch(specs)...)
		endBatch()
	}
	if note := opts.looks.discoverRefusal(); note != "" {
		looksNotes = appendUnique(looksNotes, note)
	}
	if opts.looks.discovering() && !timedOut.Load() {
		// Modal actions found on the pages (modals.discover) are opened in a second batch.
		bases := opts.looks.discoveredModalBases(shots, specs)
		if len(bases) > 0 {
			extra, notes := opts.looks.modalVariants(bases, opts.Viewports)
			looksNotes = appendUnique(looksNotes, notes...)
			shots = append(shots, runBatch(extra)...)
		}
	}
	looksNotes = appendUnique(looksNotes, opts.looks.modalNotes(shots)...)
	if opts.looks != nil && !timedOut.Load() {
		spaShots, notes := opts.looks.runSPA(ctx, browser, opts, shots)
		shots = append(shots, spaShots...)
		looksNotes = appendUnique(looksNotes, notes...)
	}
	incomplete := ""
	if timedOut.Load() {
		incomplete = fmt.Sprintf("not run: --timeout %d s reached (%d shot(s) not run)", opts.TimeoutSec, notRun)
	}

	var looksTotals map[string]LooksTotal
	if opts.looks != nil {
		totals, notes, err := finalizeLooks(opts.looks, shots)
		if err != nil {
			return nil, err
		}
		looksTotals = totals
		looksNotes = append(looksNotes, notes...)
	}
	probeNotes, err := finalizeProbe(opts, shots)
	if err != nil {
		return nil, err
	}
	looksNotes = append(looksNotes, probeNotes...)

	tiles := make([]sheet.Tile, 0, len(shots))
	var sum Summary
	sum.Total = len(shots)
	if len(looksTotals) > 0 {
		sum.Looks = looksTotals
	}
	for _, s := range shots {
		switch s.Status {
		case "PASS":
			sum.Pass++
		case "WARN":
			sum.Warn++
		case "SKIPPED":
			sum.Skipped++
		default:
			sum.Fail++
		}
		tiles = append(tiles, sheet.Tile{
			Label:      fmt.Sprintf("%s %dx%d", s.Spec.Name, s.Spec.Width, s.Spec.Height),
			Status:     s.Status,
			Image:      s.img,
			DurationMs: s.DurationMs,
		})
	}

	sheetPath := filepath.Join(opts.OutDir, "contact-sheet.png")
	if len(tiles) == 0 {
		sheetPath = ""
	}
	endSheet := stage("contact sheet (serial)")
	err = sheet.WriteContactSheet(sheetPath, tiles)
	endSheet()
	if err != nil {
		return nil, fmt.Errorf("contact sheet: %w", err)
	}

	tlsInfo := CheckTLS(ctx, baseURL)
	if lvl, msg := formatTLSWarning(tlsInfo, opts.TLSWarnDays); lvl != "" && len(shots) > 0 {
		shots[0].Issues = append(shots[0].Issues, msg)
		if lvl == "FAIL" && shots[0].Status != "FAIL" {
			if shots[0].Status == "PASS" {
				sum.Pass--
			} else if shots[0].Status == "WARN" {
				sum.Warn--
			}
			shots[0].Status = "FAIL"
			sum.Fail++
		} else if lvl == "WARN" && shots[0].Status == "PASS" {
			sum.Pass--
			shots[0].Status = "WARN"
			sum.Warn++
		}
	}

	project, branch, commit := detectProjectMeta()
	if opts.Project != "" {
		project = opts.Project
	}
	rep := &Report{
		ReadOnly:         opts.ReadOnly,
		ConfigPath:       opts.ConfigPath,
		SkippedRoutes:    skippedRoutes,
		UnsupportedPages: opts.UnsupportedPages,
		RunID:            fmt.Sprintf("%s-%04d", started.Format("20060102-150405"), started.Nanosecond()/100000%10000),
		Project:          project,
		GitBranch:        branch,
		GitCommit:        commit,
		BaseURL:          baseURL,
		Mode:             mode,
		Framework:        framework,
		StartedAt:        started.Format(time.RFC3339),
		TotalDurationMs:  time.Since(started).Milliseconds(),
		OutDir:           opts.OutDir,
		ContactSheet:     sheetPath,
		Summary:          sum,
		LooksNotes:       looksNotes,
		Incomplete:       incomplete,
		TimeoutSec:       opts.TimeoutSec,
		TLS:              tlsInfo,
		Shots:            shots,
	}

	endReport := stage("report.json (serial)")
	raw, _ := json.MarshalIndent(rep, "", "  ")
	err = os.WriteFile(filepath.Join(opts.OutDir, "report.json"), raw, 0o644)
	endReport()
	if err != nil {
		return nil, err
	}
	if saveHashes != nil {
		if err := saveHashes(shots); err != nil {
			return nil, fmt.Errorf("save manifest hashes: %w", err)
		}
	}
	if !opts.SkipIngest {
		ingest.Send(rep, opts.ViewerURL)
	}
	printStageTimes()
	return rep, nil
}

// scaledTimeout is the overall timeout, in seconds, that planned work needs: 3 s per shot spread over the concurrency.
func scaledTimeout(shots, concurrency int) int {
	if concurrency <= 0 {
		concurrency = 1
	}
	return (shots*3 + concurrency - 1) / concurrency
}

// appendUnique appends the notes that are not in the list yet.
func appendUnique(list []string, add ...string) []string {
	for _, n := range add {
		found := false
		for _, have := range list {
			found = found || have == n
		}
		if !found {
			list = append(list, n)
		}
	}
	return list
}

// onlyCaptureErrors says whether a shot's issues are all capture failures (nothing was measured on the page).
func onlyCaptureErrors(issues []string) bool {
	if len(issues) == 0 {
		return false
	}
	for _, issue := range issues {
		if !strings.HasPrefix(issue, "capture error:") && !strings.HasPrefix(issue, "audit error:") && !strings.HasPrefix(issue, "screenshot error:") && !strings.HasPrefix(issue, "capture timing:") {
			return false
		}
	}
	return true
}

// mentionsCancel says whether an issue is a failure caused by the run being cancelled (the overall timeout).
func mentionsCancel(issues []string) bool {
	for _, issue := range issues {
		if strings.Contains(issue, "context canceled") || strings.Contains(issue, "context deadline exceeded") {
			return true
		}
	}
	return false
}

func buildSpecsFromManifest(baseURL string, m *manifest.Manifest, opts Options) []ShotSpec {
	u, _ := url.Parse(baseURL)
	origin := ""
	if u != nil && u.Scheme != "" && u.Host != "" {
		origin = u.Scheme + "://" + u.Host
	}

	// Select routes based on --resource and --all
	var selected []manifest.Route
	for _, r := range m.Routes {
		if opts.Resource != "" {
			if r.Kind == "dashboard" || r.Resource == opts.Resource {
				selected = append(selected, r)
			}
		} else {
			selected = append(selected, r)
		}
	}
	if len(opts.RouteSpecs) == 0 && !opts.All && opts.Resource == "" && len(selected) > 12 {
		selected = selected[:12]
	}

	// Select personas
	var personas []manifest.Persona
	if len(m.Personas) > 0 {
		if opts.Persona == "all" {
			personas = m.Personas
		} else if opts.Persona != "" {
			for _, p := range m.Personas {
				if p.Name == opts.Persona {
					personas = append(personas, p)
				}
			}
		} else {
			personas = []manifest.Persona{m.Personas[0]}
		}
	}
	if len(personas) == 0 {
		personas = []manifest.Persona{{Name: ""}}
	}

	var specs []ShotSpec
	for _, p := range personas {
		pCookies := make([]CookieSpec, 0, len(p.Cookies))
		for _, ck := range p.Cookies {
			pCookies = append(pCookies, CookieSpec{Name: ck.Name, Value: ck.Value})
		}
		for i, r := range selected {
			fullURL := r.Path
			if !strings.HasPrefix(fullURL, "http://") && !strings.HasPrefix(fullURL, "https://") {
				if origin != "" && strings.HasPrefix(fullURL, "/") {
					fullURL = origin + fullURL
				} else {
					fullURL = resolveRouteURL(baseURL, fullURL)
				}
			}
			baseName := r.Name
			if p.Name != "" && len(personas) > 1 {
				baseName = p.Name + "-" + baseName
			}

			if r.Form != nil {
				r.Unsupported = append(r.Unsupported, r.Form.Unsupported...)
			}
			baseSpec := ShotSpec{
				Unsupported:     r.Unsupported,
				ExpectStatus:    r.ExpectStatus,
				RouteName:       r.Name,
				FieldValidation: r.FieldValidation,
				Name:            baseName,
				URL:             fullURL,
				Width:           1440,
				Height:          900,
				WaitMs:          opts.WaitMs,
				Persona:         p.Name,
				ExpectComponent: r.ExpectComponent,
				ExpectColumns:   r.ExpectColumns,
				ExpectFields:    r.ExpectFields,
				Steps:           r.Steps,
				ExtraHeaders:    p.Headers,
				ExtraCookies:    pCookies,
			}
			specs = append(specs, baseSpec)

			// Add dark / mobile / rtl variants for dashboard & resource index pages (without repeating mutating steps)
			// --all (and looks) shoot every page in every enabled variant; --key-screens-only restores the narrow rule.
			isKeyScreen := i == 0 || r.Kind == "dashboard" || r.Kind == "resource_index" || ((opts.All || opts.looks != nil) && !opts.KeyScreensOnly)
			if isKeyScreen && opts.Dark {
				d := baseSpec
				d.Name = baseName + "-dark"
				d.Dark = true
				d.Steps = nil
				specs = append(specs, d)
			}
			if isKeyScreen && opts.Mobile {
				mob := baseSpec
				mob.Name = baseName + "-mobile"
				mob.Width = 390
				mob.Height = 844
				mob.Mobile = true
				mob.Steps = nil
				specs = append(specs, mob)
			}
			// A manifest that declares rtl_supported turns RTL shots on unless the user chose rtl explicitly.
			if isKeyScreen && (opts.RTL || (m.RTLSupported && !opts.RTLExplicit && len(opts.Viewports) == 0)) {
				rtl := baseSpec
				rtl.Name = baseName + "-rtl"
				rtl.RTL = true
				rtl.Steps = nil
				specs = append(specs, rtl)
			}
		}
	}
	return specs
}

// FailsAt applies an enabled CLI threshold to pixel changes and capture inventory changes.
func (r *DiffReport) FailsAt(percent float64) bool {
	if percent <= 0 {
		return false
	}
	if len(r.Added) > 0 || len(r.Missing) > 0 {
		return true
	}
	for _, result := range r.Results {
		if result.DiffPercent >= percent {
			return true
		}
	}
	return false
}

// screenshotNames returns sorted names, excluding generated sheets.
func screenshotNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	// Reused output directories can contain PNGs from earlier runs. A capture
	// report identifies the current inventory; plain PNG directories still work.
	var captured map[string]bool
	raw, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		var rep Report
		if err := json.Unmarshal(raw, &rep); err != nil {
			return nil, fmt.Errorf("decode report.json: %w", err)
		}
		if rep.RunID != "" {
			captured = make(map[string]bool)
			add := func(path string) {
				if path != "" {
					captured[filepath.Base(strings.ReplaceAll(path, `\`, "/"))] = true
				}
			}
			for _, shot := range rep.Shots {
				add(shot.ImagePath)
				for _, step := range shot.Steps {
					add(step.SnapPath)
				}
			}
		}
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if captured != nil && !captured[name] {
			continue
		}
		if !entry.IsDir() && strings.HasSuffix(name, ".png") && name != "contact-sheet.png" && name != "diff-sheet.png" {
			names = append(names, name)
		}
	}
	return names, nil
}

// DiffDirs compares matching PNGs and reports screenshot filenames unique to either directory.
func DiffDirs(baselineDir, currentDir, outDir string, thresholdPct float64) (*DiffReport, error) {
	baseNames, err := screenshotNames(baselineDir)
	if err != nil {
		return nil, fmt.Errorf("read baseline: %w", err)
	}
	curNames, err := screenshotNames(currentDir)
	if err != nil {
		return nil, fmt.Errorf("read current capture: %w", err)
	}
	if len(baseNames)+len(curNames) == 0 {
		return nil, fmt.Errorf("no screenshot PNGs in %q or %q", baselineDir, currentDir)
	}
	if outDir == "" {
		outDir = filepath.Join(currentDir, "diff")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	rep := &DiffReport{BaselineDir: baselineDir, CurrentDir: currentDir}
	var diffTiles []sheet.Tile
	for _, file := range baseNames {
		if _, found := slices.BinarySearch(curNames, file); !found {
			rep.Missing = append(rep.Missing, file)
		}
	}
	for _, file := range curNames {
		if _, found := slices.BinarySearch(baseNames, file); !found {
			rep.Added = append(rep.Added, file)
			continue
		}
		basePath := filepath.Join(baselineDir, file)
		curPath := filepath.Join(currentDir, file)
		name := strings.TrimSuffix(file, ".png")
		diffPath := filepath.Join(outDir, name+"-diff.png")

		res, err := sheet.ComparePNG(name, basePath, curPath, diffPath, thresholdPct)
		if err != nil {
			return nil, err
		}
		rep.Results = append(rep.Results, res)
		if res.Changed {
			rep.Changed++
			diffTiles = append(diffTiles, sheet.Tile{
				Label:  fmt.Sprintf("%s (%.2f%%)", name, res.DiffPercent),
				Status: "DIFF",
				Image:  res.DiffImage,
			})
		} else {
			rep.Unchanged++
		}
	}

	if len(diffTiles) > 0 {
		sheetPath := filepath.Join(outDir, "diff-sheet.png")
		if err := sheet.WriteContactSheet(sheetPath, diffTiles); err != nil {
			return nil, err
		}
		rep.DiffSheet = sheetPath
	}

	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(outDir, "diff-report.json"), raw, 0o644); err != nil {
		return nil, err
	}
	return rep, nil
}

func performFormLoginInContext(ctx context.Context, browser *cdp.Browser, browserContextID, loginURL, email, password string, headers map[string]string, cookies []CookieSpec, cacheSession bool, baseURL, persona string) error {
	tab, err := browser.NewTabInContext(browserContextID)
	if err != nil {
		return err
	}
	defer browser.CloseTab(tab.ID)

	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		return err
	}
	defer cl.Close()

	_, _ = cl.Call(ctx, "Page.enable", nil)
	_, _ = cl.Call(ctx, "Network.enable", nil)
	applyHeadersAndCookies(ctx, cl, loginURL, headers, cookies)

	if _, err := cl.Call(ctx, "Page.navigate", map[string]any{"url": loginURL}); err != nil {
		return err
	}
	waitForLoad(ctx, cl, 8*time.Second)

	// state reports where the login stands: the path, whether a password field is still shown and any error the page prints.
	// A call made while the page navigates fails; that reads as "not settled yet".
	type loginState struct {
		Path     string `json:"path"`
		Ready    bool   `json:"ready"`
		Password bool   `json:"password"`
		Message  string `json:"message"`
	}
	state := func() (loginState, bool) {
		var st loginState
		err := readJS(ctx, cl, `(() => {
			const shown = el => !!el && el.getClientRects().length > 0;
			const msg = [...document.querySelectorAll('[role="alert"], [aria-invalid="true"] ~ *, .fi-fo-field-wrp-error-message, .invalid-feedback, .error, .errors, .alert')]
				.filter(shown).map(e => (e.innerText || '').trim()).filter(Boolean)[0] || '';
			return {
				path: location.pathname,
				ready: document.readyState === 'complete',
				password: shown(document.querySelector('input[type="password"], input[name="password"]')),
				message: msg.replace(/\s+/g, ' ').slice(0, 160),
			};
		})()`, &st)
		return st, err == nil
	}
	wait := func(limit time.Duration, done func(loginState) bool) (loginState, bool) {
		deadline := time.Now().Add(limit)
		var last loginState
		for {
			if st, ok := state(); ok {
				last = st
				if done(st) {
					return st, true
				}
			}
			if time.Now().After(deadline) {
				return last, false
			}
			select {
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
				return last, false
			}
		}
	}
	loginPath := ""
	if u, perr := url.Parse(loginURL); perr == nil {
		loginPath = strings.TrimRight(u.Path, "/")
	}
	left := func(st loginState) bool { return strings.TrimRight(st.Path, "/") != loginPath }

	// The form can arrive after the load event (Livewire, Inertia, a SPA shell), so wait for it instead of a fixed pause.
	before, found := wait(5*time.Second, func(st loginState) bool { return st.Ready && (st.Password || left(st)) })
	if !found {
		return fmt.Errorf("no password field on %s after 5 s (set --login-url if the login page is elsewhere)", loginURL)
	}
	if !before.Password {
		// The login URL sent an already signed-in session elsewhere.
		if cacheSession {
			saveCachedSession(ctx, cl, baseURL, persona)
		}
		return nil
	}
	// Scripts that bind the form (Alpine, Livewire) start on DOMContentLoaded; give them one beat after the load event.
	time.Sleep(250 * time.Millisecond)

	emailJSON, _ := json.Marshal(email)
	passJSON, _ := json.Marshal(password)
	js := fmt.Sprintf(`(() => {
		const setVal = (el, val) => {
			if (!el) return false;
			const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set;
			setter.call(el, val);
			el.dispatchEvent(new Event('input', { bubbles: true }));
			el.dispatchEvent(new Event('change', { bubbles: true }));
			return true;
		};
		const passEl = document.querySelector('input[type="password"], input[name="password"]');
		const form = passEl && passEl.closest('form');
		const scope = form || document;
		const emailEl = scope.querySelector('input[type="email"], input[name="email"], input[name="username"], input[type="text"]');
		if (!emailEl || !passEl) return 'missing_inputs';
		setVal(emailEl, %s);
		setVal(passEl, %s);
		const btn = scope.querySelector('button[type="submit"], input[type="submit"]');
		if (btn) { btn.click(); return 'clicked'; }
		if (form) { form.requestSubmit ? form.requestSubmit() : form.submit(); return 'submitted'; }
		return 'no_submit';
	})()`, string(emailJSON), string(passJSON))

	var outcome string
	if err := readJS(ctx, cl, js, &outcome); err != nil {
		return err
	}
	if outcome == "missing_inputs" || outcome == "no_submit" {
		return fmt.Errorf("the login form on %s has no email field or no submit button", loginURL)
	}
	// Signed in means the page left the login path, or (a SPA that keeps the URL) the password field is gone.
	after, ok := wait(15*time.Second, func(st loginState) bool { return st.Ready && (left(st) || !st.Password) })
	if !ok {
		if after.Message != "" {
			return fmt.Errorf("still on %s after 15 s; the page says: %s", after.Path, after.Message)
		}
		return fmt.Errorf("still on %s after 15 s (wrong --email / --password, or a login step Loupe does not know: use --cookie or --header)", after.Path)
	}
	// Let the page that follows the login store its cookies.
	time.Sleep(200 * time.Millisecond)
	if cacheSession {
		saveCachedSession(ctx, cl, baseURL, persona)
	}
	return nil
}

func applyHeadersAndCookies(ctx context.Context, cl *cdp.Client, targetURL string, headers map[string]string, cookies []CookieSpec) {
	if len(headers) > 0 {
		_, _ = cl.Call(ctx, "Network.setExtraHTTPHeaders", map[string]any{"headers": headers})
	}
	for _, ck := range cookies {
		_, _ = cl.Call(ctx, "Network.setCookie", map[string]any{
			"name":  ck.Name,
			"value": ck.Value,
			"url":   targetURL,
		})
	}
}

// Chrome returns network failures in the navigation result, even when the CDP call succeeds.
func navigate(ctx context.Context, cl *cdp.Client, url string) error {
	raw, err := cl.Call(ctx, "Page.navigate", map[string]any{"url": url})
	if err != nil {
		return err
	}
	var reply struct {
		ErrorText string `json:"errorText"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return err
	}
	if reply.ErrorText != "" {
		return fmt.Errorf("navigation failed: %s", reply.ErrorText)
	}
	return nil
}

func waitForLoad(ctx context.Context, cl *cdp.Client, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev := <-cl.Events:
			if ev.Method == "Page.loadEventFired" {
				return
			}
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

const auditJS = `((cfg) => {
  const h1El = document.querySelector('h1');
  const text = (document.body && document.body.innerText) ? document.body.innerText.trim() : '';
  // A page drawn on canvas has little text; a visible canvas or a body full of visible elements is not an empty page.
  let visibleCanvas = 0;
  for (const c of document.querySelectorAll('canvas')) {
    const r = c.getBoundingClientRect();
    const cs = getComputedStyle(c);
    if (r.width >= 200 && r.height >= 100 && cs.display !== 'none' && cs.visibility !== 'hidden') visibleCanvas++;
  }
  let visibleElements = 0;
  if (document.body) {
    for (const el of document.body.querySelectorAll('*')) {
      if (['SCRIPT', 'STYLE', 'LINK', 'META', 'NOSCRIPT', 'TEMPLATE'].includes(el.tagName)) continue;
      const r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) continue;
      const cs = getComputedStyle(el);
      if (cs.display === 'none' || cs.visibility === 'hidden') continue;
      if (++visibleElements >= 20) break;
    }
  }
  const imgs = Array.from(document.querySelectorAll('img'));
  // A broken image has a real address, takes part in the layout and finished loading with no pixels. Placeholders such
  // as <img src=""> (editor and signature widgets), hidden images and lazy images that were never requested do not count.
  const docUrl = location.href.split('#')[0];
  const brokenImageList = imgs.filter(i => {
    if (!i.complete || i.naturalWidth !== 0) return false;
    const src = (i.getAttribute('src') || '').trim();
    const srcset = (i.getAttribute('srcset') || '').trim();
    if (!src && !srcset) return false;
    const current = i.currentSrc || '';
    if (!current) return false;
    if (current.split('#')[0] === docUrl) return false;
    if (i.getClientRects().length === 0) return false;
    const st = window.getComputedStyle(i);
    if (st.display === 'none' || st.visibility === 'hidden') return false;
    const r = i.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  });
  const brokenImageURLs = [...new Set(brokenImageList.map(i => i.currentSrc))].slice(0, 3);
  const brokenImages = brokenImageList.length;

  const vw = window.innerWidth;
  let clipped = 0;
  // clip: rect(0 0 0 0) or clip-path: inset(50%) leave 1px or nothing of a box, the usual screen-reader-only trick.
  const tinyClip = (st) => {
    const c = st.clip || '';
    if (/^rect\(/.test(c)) {
      const nums = (c.match(/-?[\d.]+/g) || []).map(Number);
      if (nums.length === 4 && nums.every(n => Math.abs(n) <= 1)) return true;
    }
    const cp = st.clipPath || '';
    return /^inset\(\s*(50|100)%/.test(cp);
  };
  const interactive = document.querySelectorAll('button, a, input, select, textarea');
  for (const el of interactive) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    const style = window.getComputedStyle(el);
    if (style.visibility === 'hidden' || style.display === 'none' || style.opacity === '0') continue;
    if (r.right > vw + 4 && r.left < vw) {
      if (r.width <= 1 || r.height <= 1) continue;
      if (el.closest('.sr-only, .fi-sr-only, [aria-hidden="true"]')) continue;
      let p = el.parentElement;
      let inScroll = false;
      let hiddenByAncestor = false;
      for (let q = el; q; q = q.parentElement) {
        const qs = q === el ? style : window.getComputedStyle(q);
        if (tinyClip(qs)) { hiddenByAncestor = true; break; }
      }
      if (hiddenByAncestor) continue;
      // An ancestor that clips its content and does not itself reach past the viewport edge hides the element: it is cut off, not pushed off the screen.
      while (p && p !== document.body && p !== document.documentElement) {
        const ps = window.getComputedStyle(p);
        if (ps.overflowX !== 'visible' || ps.overflowY !== 'visible') {
          if (p.getBoundingClientRect().right <= vw + 4) { hiddenByAncestor = true; break; }
        }
        p = p.parentElement;
      }
      if (hiddenByAncestor) continue;
      p = el.parentElement;
      while (p) {
        const ps = window.getComputedStyle(p);
        if ((ps.overflowX === 'auto' || ps.overflowX === 'scroll') && p.scrollWidth > p.clientWidth) {
          inScroll = true;
          break;
        }
        p = p.parentElement;
      }
      if (!inScroll) clipped++;
    }
  }

  const untranslated = [];
  const matches = text.match(/\b(?:asaka|filament|validation|auth)\.[a-z0-9_.-]+\b/g);
  if (matches) {
    for (const m of new Set(matches)) untranslated.push(m);
  }

  // Basic zero-dependency a11y checks
  let missingAlt = 0;
  for (const img of imgs) {
    const r = img.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (img.getAttribute('alt') === null && img.getAttribute('aria-hidden') !== 'true') missingAlt++;
  }
  let emptyButtons = 0;
  for (const btn of document.querySelectorAll('button')) {
    const r = btn.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    const style = window.getComputedStyle(btn);
    if (style.visibility === 'hidden' || style.display === 'none' || style.opacity === '0') continue;
    const label = (btn.innerText || '').trim() || btn.getAttribute('aria-label') || btn.getAttribute('title') || '';
    if (!label) emptyButtons++;
  }

  // Detect stuck visible loading/spinner text (ignoring screen-reader-only / 1x1 hidden nodes)
  let stuckLoading = false;
  const loadRe = /(?:読み込み中|集計しています|Loading\.\.\.)/;
  if (loadRe.test(text)) {
    const walker = document.createTreeWalker(document.body || document.documentElement, NodeFilter.SHOW_TEXT);
    let node;
    while ((node = walker.nextNode())) {
      // Only a short indicator counts ("読み込み中…", "Loading..."). A sentence that merely contains the word
      // ("年ごとに集計しています。") is page prose, not a spinner.
      const value = (node.nodeValue || '').trim();
      if (!loadRe.test(value) || value.length > 24) continue;
      const el = node.parentElement;
      if (!el) continue;
      const r = el.getBoundingClientRect();
      if (r.width <= 1 || r.height <= 1) continue;
      const st = window.getComputedStyle(el);
      if (st.display === 'none' || st.visibility === 'hidden' || st.opacity === '0') continue;
      if (el.closest('.sr-only, .fi-sr-only, [aria-hidden="true"]')) continue;
      stuckLoading = true;
      break;
    }
  }

  // Detect large white background leaks when dark mode is active
  let darkWhiteLeaks = 0;
  const isDark = document.documentElement.classList.contains('dark');
  const ignoreWhite = Array.isArray(cfg.ignoreSelectors) ? cfg.ignoreSelectors : [];
  if (isDark && !cfg.skipWhiteLeak) {
    const vpArea = window.innerWidth * window.innerHeight;
    const containers = document.querySelectorAll('main div, main section, main article, main form');
    for (const el of containers) {
      const r = el.getBoundingClientRect();
      if (r.width * r.height < vpArea * 0.15) continue;
      if (ignoreWhite.some(sel => { try { return el.matches(sel) || !!el.closest(sel); } catch (e) { return false; } })) continue;
      const bg = window.getComputedStyle(el).backgroundColor;
      const m = bg && bg.match(/^rgba?\((\d+),\s*(\d+),\s*(\d+)(?:,\s*([\d.]+))?\)/);
      if (m) {
        const rr = +m[1], gg = +m[2], bb = +m[3], aa = m[4] !== undefined ? +m[4] : 1;
        if (aa > 0.8 && rr >= 245 && gg >= 245 && bb >= 245) {
          darkWhiteLeaks++;
          break;
        }
      }
    }
  }

  let inertiaComponent = '';
  let inertiaColumns = [];
  let inertiaFields = [];
  const appEl = document.getElementById('app');
  if (appEl && appEl.dataset && appEl.dataset.page) {
    try {
      const parsed = JSON.parse(appEl.dataset.page);
      inertiaComponent = parsed.component || '';
      const props = parsed.props || {};
      const cols = props.columns || (props.resource && props.resource.columns) || [];
      if (Array.isArray(cols)) {
        inertiaColumns = cols.map(c => c && (c.name || c.key)).filter(Boolean);
      }
      const flds = props.fields || (props.resource && props.resource.fields) || [];
      if (Array.isArray(flds)) {
        inertiaFields = flds.map(f => f && (f.name || f.key)).filter(Boolean);
      }
    } catch (_) {}
  }

  const sidebarLinks = Array.from(document.querySelectorAll('nav a[href], aside a[href]'))
    .map(a => a.getAttribute('href') || '')
    .filter(Boolean);

  const rowLinks = Array.from(document.querySelectorAll('table a[href], main a[href]'))
    .map(a => a.getAttribute('href') || '')
    .filter(Boolean);

  const nav = (performance.getEntriesByType && performance.getEntriesByType('navigation')[0]) || null;
  const ttfbMs = nav && nav.responseStart > 0 ? Math.round(nav.responseStart - (nav.requestStart || 0)) : 0;
  const loadMs = nav && nav.loadEventEnd > 0 ? Math.round(nav.loadEventEnd - (nav.startTime || 0)) : 0;
  return JSON.stringify({
    title: document.title || '',
    h1: h1El ? h1El.innerText.trim() : '',
    inertia_component: inertiaComponent,
    inertia_columns: inertiaColumns,
    inertia_fields: inertiaFields,
    dom_nodes: document.querySelectorAll('*').length,
    text_length: text.length,
    visible_canvas: visibleCanvas,
    visible_elements: visibleElements,
    scroll_width: document.documentElement.scrollWidth,
    client_width: document.documentElement.clientWidth,
    horizontal_overflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 2,
    overflow_culprits: ` + overflowCulpritsJS + `,
    broken_images: brokenImages,
    broken_image_urls: brokenImageURLs,
    clipped_elements: clipped,
    dark_white_leaks: darkWhiteLeaks,
    a11y_missing_alt: missingAlt,
    a11y_empty_buttons: emptyButtons,
    stuck_loading: stuckLoading,
    untranslated_keys: untranslated,
    sidebar_links: Array.from(new Set(sidebarLinks)),
    row_links: Array.from(new Set(rowLinks)).slice(0, 60),
    navigation_status: nav?.responseStatus || 0,
    content_type: document.contentType || '',
    final_url: (nav && nav.name) || location.href,
    ttfb_ms: ttfbMs,
    load_ms: loadMs
  });
})`

// auditExpression is the in-page audit with its options applied. When looks is on with its light-box check, that check
// is the authoritative one for light areas in dark mode (it honors looks.scope and looks.allow), so the generic
// white-leak count is off; otherwise it skips elements that match ignore_selectors.
func auditExpression(opts Options) string {
	cfg, _ := json.Marshal(map[string]any{
		"skipWhiteLeak":   opts.looks.on("light-box"),
		"ignoreSelectors": opts.IgnoreSelectors,
	})
	return auditJS + "(" + string(cfg) + ")"
}

func captureShot(ctx context.Context, browser *cdp.Browser, spec ShotSpec, opts Options) (ShotResult, error) {
	started := time.Now()
	tab, err := browser.NewTabInContext(spec.BrowserContextID)
	if err != nil {
		return ShotResult{}, err
	}
	defer browser.CloseTab(tab.ID)

	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		return ShotResult{}, err
	}
	defer cl.Close()

	_, _ = cl.Call(ctx, "Page.enable", nil)
	_, _ = cl.Call(ctx, "Runtime.enable", nil)
	_, _ = cl.Call(ctx, "Network.enable", nil)
	installInitScripts(ctx, cl, opts.looks, spec.Media, spec.Modal != "")

	mergedHeaders := make(map[string]string, len(opts.Headers)+len(spec.ExtraHeaders))
	for k, v := range opts.Headers {
		mergedHeaders[k] = v
	}
	for k, v := range spec.ExtraHeaders {
		mergedHeaders[k] = v
	}
	mergedCookies := append(append([]CookieSpec(nil), opts.Cookies...), spec.ExtraCookies...)
	mergedHeaders = prepareTabEmulation(ctx, cl, spec, mergedHeaders)
	applyHeadersAndCookies(ctx, cl, spec.URL, mergedHeaders, mergedCookies)

	if _, err := callT(ctx, cl, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             spec.Width,
		"height":            spec.Height,
		"deviceScaleFactor": 1,
		"mobile":            spec.Mobile,
	}, callTimeout); err != nil {
		return ShotResult{}, err
	}

	_, _ = callT(ctx, cl, "Emulation.setEmulatedMedia", map[string]any{
		"features": emulatedFeatures(spec.Dark, spec.Media),
	}, callTimeout)

	var (
		replayResources = make(map[string]replayResource)
		evMu            sync.Mutex
		consoleErrors   []string
		pageExceptions  []string
		windowErrors    []string
		httpFailures    []string
		netPending      []pendingNetIssue
		reqStarted      = make(map[string]reqTrack)
		serverTiming    string
		inflight        = make(map[string]struct{})
		netIntercept    = &networkInterceptor{}
		loadFired       = make(chan struct{}, 1)
	)
	inflightCount := func() int {
		evMu.Lock()
		n := len(inflight)
		evMu.Unlock()
		return n
	}
	stopEv := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopEv:
				return
			case ev := <-cl.Events:
				switch ev.Method {
				case "Page.loadEventFired":
					select {
					case loadFired <- struct{}{}:
					default:
					}
				case "Fetch.requestPaused":
					netIntercept.handlePaused(ctx, cl, ev.Params)
				case "Network.requestWillBeSent":
					var p struct {
						RequestID string `json:"requestId"`
						Type      string `json:"type"`
						Request   struct {
							Method string `json:"method"`
							URL    string `json:"url"`
						} `json:"request"`
					}
					if json.Unmarshal(ev.Params, &p) == nil && p.RequestID != "" {
						netIntercept.noteRequest(p.Request.Method, p.Request.URL)
						// Exclude long-lived streams (SSE / WebSocket) from network-idle tracking.
						if p.Type != "EventSource" && p.Type != "WebSocket" {
							evMu.Lock()
							inflight[p.RequestID] = struct{}{}
							reqStarted[p.RequestID] = reqTrack{method: p.Request.Method, started: time.Now()}
							evMu.Unlock()
						}
					}
				case "Network.loadingFinished", "Network.loadingFailed":
					var p struct {
						RequestID string `json:"requestId"`
						Canceled  bool   `json:"canceled"`
						ErrorText string `json:"errorText"`
					}
					if json.Unmarshal(ev.Params, &p) == nil && p.RequestID != "" {
						reason := p.ErrorText
						if p.Canceled {
							reason = "canceled"
						}
						netIntercept.finished(p.RequestID, reason)
						evMu.Lock()
						delete(inflight, p.RequestID)
						evMu.Unlock()
					}
				case "Runtime.bindingCalled":
					if msg := windowErrorFromEvent(ev.Params); msg != "" {
						evMu.Lock()
						windowErrors = append(windowErrors, msg)
						evMu.Unlock()
					}
				case "Runtime.consoleAPICalled":
					var p struct {
						Type string `json:"type"`
						Args []struct {
							Value       any    `json:"value"`
							Description string `json:"description"`
						} `json:"args"`
					}
					if json.Unmarshal(ev.Params, &p) == nil && p.Type == "error" {
						var parts []string
						for _, a := range p.Args {
							if a.Description != "" {
								parts = append(parts, a.Description)
							} else if a.Value != nil {
								parts = append(parts, fmt.Sprintf("%v", a.Value))
							}
						}
						evMu.Lock()
						consoleErrors = append(consoleErrors, strings.Join(parts, " "))
						evMu.Unlock()
					}
				case "Runtime.exceptionThrown":
					var p struct {
						ExceptionDetails struct {
							Text      string `json:"text"`
							Exception struct {
								Description string `json:"description"`
							} `json:"exception"`
						} `json:"exceptionDetails"`
					}
					if json.Unmarshal(ev.Params, &p) == nil {
						msg := p.ExceptionDetails.Exception.Description
						if msg == "" {
							msg = p.ExceptionDetails.Text
						}
						evMu.Lock()
						pageExceptions = append(pageExceptions, msg)
						evMu.Unlock()
					}
				case "Network.responseReceived":
					var p struct {
						RequestID string `json:"requestId"`
						Type      string `json:"type"`
						Response  struct {
							URL      string            `json:"url"`
							Status   int               `json:"status"`
							MimeType string            `json:"mimeType"`
							Headers  map[string]string `json:"headers"`
						} `json:"response"`
					}
					if json.Unmarshal(ev.Params, &p) == nil {
						isFavicon404 := p.Response.Status == 404 && strings.HasSuffix(p.Response.URL, "/favicon.ico")
						evMu.Lock()
						rt, hasRT := reqStarted[p.RequestID]
						if opts.AutoInputs && hasRT && rt.method == "GET" && p.Response.Status >= 200 && p.Response.Status < 300 {
							replayResources[p.Response.URL] = replayResource{p.RequestID, p.Type, p.Response.MimeType, p.Response.Status, p.Response.Headers}
						}
						var durMs int64
						if hasRT {
							durMs = time.Since(rt.started).Milliseconds()
						}
						if p.Response.Status >= 400 && !isFavicon404 {
							if !netIntercept.expectedResponse(p.RequestID) {
								httpFailures = append(httpFailures, fmt.Sprintf("%d %s", p.Response.Status, p.Response.URL))
							}
							netPending = append(netPending, pendingNetIssue{
								reqID: p.RequestID,
								entry: NetworkEntry{
									Method:     rt.method,
									URL:        p.Response.URL,
									Status:     p.Response.Status,
									DurationMs: durMs,
									MimeType:   p.Response.MimeType,
								},
							})
						} else if durMs >= 1500 && p.Type != "EventSource" && p.Type != "WebSocket" {
							netPending = append(netPending, pendingNetIssue{
								entry: NetworkEntry{
									Method:     rt.method,
									URL:        p.Response.URL,
									Status:     p.Response.Status,
									DurationMs: durMs,
									MimeType:   p.Response.MimeType,
									Slow:       true,
								},
							})
						}
						evMu.Unlock()
						// Remove SSE / streaming responses from inflight immediately once headers arrive.
						for hk, hv := range p.Response.Headers {
							if strings.EqualFold(hk, "content-type") && strings.Contains(strings.ToLower(hv), "text/event-stream") {
								evMu.Lock()
								delete(inflight, p.RequestID)
								evMu.Unlock()
							}
							if p.Type == "Document" && strings.EqualFold(hk, "server-timing") && hv != "" {
								evMu.Lock()
								serverTiming = hv
								evMu.Unlock()
							}
						}
					}
				}
			}
		}
	}()
	defer close(stopEv)

	if opts.ReadOnly {
		if err := netIntercept.enableReadOnly(ctx, cl); err != nil {
			return ShotResult{}, err
		}
	}

	if err := navigate(ctx, cl, spec.URL); err != nil {
		return ShotResult{}, err
	}

	select {
	case <-loadFired:
	case <-time.After(12 * time.Second):
	case <-ctx.Done():
		return ShotResult{}, ctx.Err()
	}

	darkClassMissing := false
	if opts.looks.needsDarkProbe(spec) {
		darkClassMissing = probeDarkClass(ctx, cl, opts.looks.cfg.DarkClass)
	}
	if spec.Dark {
		_, _ = callT(ctx, cl, "Runtime.evaluate", map[string]any{
			"expression": `document.documentElement.classList.add('dark');`,
		}, callTimeout)
	} else {
		_, _ = callT(ctx, cl, "Runtime.evaluate", map[string]any{
			"expression": `document.documentElement.classList.remove('dark');`,
		}, callTimeout)
	}
	if spec.RTL {
		_, _ = callT(ctx, cl, "Runtime.evaluate", map[string]any{
			"expression": `document.documentElement.setAttribute('dir', 'rtl');`,
		}, callTimeout)
	}

	// Smart stability wait: network-idle (excluding SSE/WS) + DOM quiet + 2 rAF
	waitNetworkIdle(ctx, inflightCount, 120, 4000)
	waitStable(ctx, cl, 45, 2500)
	if inflightCount() > 0 {
		waitNetworkIdle(ctx, inflightCount, 100, 3000)
		waitStable(ctx, cl, 40, 1000)
	}
	if spec.WaitMs > 0 {
		time.Sleep(time.Duration(spec.WaitMs) * time.Millisecond)
	}

	// A route's HTTP contract applies to the initial navigation, even if a step
	// later opens a different document.
	var initialStatus int
	if spec.ExpectStatus != 0 {
		if err := readJS(ctx, cl, "performance.getEntriesByType('navigation')[0]?.responseStatus || 0", &initialStatus); err != nil {
			return ShotResult{}, err
		}
	}

	// Execute optional interaction/assertion steps
	var stepResults []StepResult
	var stepFailures []string
	if len(spec.Steps) > 0 {
		snapFn := func(snapName string) (string, error) {
			p := filepath.Join(opts.OutDir, spec.Name+"-"+snapName+".png")
			_, err := writeScreenshot(ctx, browser, cl, p, opts.IgnoreSelectors)
			return p, err
		}
		spec.tabs = &journeyTabs{browser: browser, opts: opts, spec: spec, headers: mergedHeaders}
		defer spec.tabs.close()
		spec.fault = opts.Fault
		spec.looks, spec.looksSteps = opts.looks, &looksStepRun{}
		stepResults, stepFailures = runSteps(ctx, cl, opts.BaseURL, spec, inflightCount, netIntercept, opts.Filmstrip, snapFn)
		_ = netIntercept.clear(ctx, cl)
	}

	evalRes, err := callT(ctx, cl, "Runtime.evaluate", map[string]any{
		"expression":    auditExpression(opts),
		"returnByValue": true,
	}, callTimeout)
	if err != nil {
		return ShotResult{}, err
	}
	var evalWrap struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(evalRes, &evalWrap)
	var audit DOMAudit
	_ = json.Unmarshal([]byte(evalWrap.Result.Value), &audit)
	audit = settleEmptyPage(audit, spec.ExpectStatus, func() (DOMAudit, bool) {
		r, err := callT(ctx, cl, "Runtime.evaluate", map[string]any{"expression": auditExpression(opts), "returnByValue": true}, callTimeout)
		if err != nil {
			return DOMAudit{}, false
		}
		return decodeAudit(r)
	})
	if spec.ExpectStatus != 0 {
		audit.NavigationStatus = initialStatus
	}

	imgPath := filepath.Join(opts.OutDir, spec.Name+".png")
	decoded, err := writeScreenshot(ctx, browser, cl, imgPath, opts.IgnoreSelectors)
	if err != nil {
		return ShotResult{}, err
	}

	evMu.Lock()
	cErrs := append([]string(nil), consoleErrors...)
	pExcs := append([]string(nil), pageExceptions...)
	if opts.looks == nil || opts.looks.on("errors") {
		cErrs = append(cErrs, newWindowErrors(windowErrors, cErrs, pExcs)...)
	}
	hFails := append([]string(nil), httpFailures...)
	nPend := append([]pendingNetIssue(nil), netPending...)
	resources := cloneResources(replayResources)
	st := serverTiming
	evMu.Unlock()

	netIssues := resolveNetworkIssues(ctx, cl, nPend)
	// With steps the page may end anywhere (a logout step lands on the login page on purpose), so only plain shots check it.
	status, issues, nonHTML := evaluateDocument(spec, audit, opts, len(spec.Steps) > 0, cErrs, pExcs, hFails, stepFailures)
	for _, st := range stepResults {
		if st.Skipped != "" {
			issues = append(issues, st.Skipped)
			if status == "PASS" {
				status = "WARN"
			}
		}
	}
	status, issues = applyTTFBWarning(status, issues, audit.TTFBMs, opts.MaxTTFBMs)
	var snapPath string
	if opts.wantSnapshot(status) {
		snapPath = saveMHTMLSnapshot(ctx, cl, opts.OutDir, spec.Name)
	}
	cookiesPath := saveShotCookies(ctx, cl, opts.OutDir, spec.Name, spec.URL)

	result := ShotResult{
		Spec:           spec,
		Status:         status,
		Issues:         issues,
		ConsoleErrors:  cErrs,
		PageExceptions: pExcs,
		HTTPFailures:   hFails,
		NetworkIssues:  netIssues,
		ServerTiming:   st,
		Steps:          stepResults,
		Audit:          audit,
		DurationMs:     time.Since(started).Milliseconds(),
		ImagePath:      imgPath,
		SnapshotPath:   snapPath,
		CookiesPath:    cookiesPath,
		img:            decoded,
	}
	result.Looks, result.looksStepRan = spec.looksSteps.results()
	if nonHTML {
		return result, nil
	}
	if opts.looks != nil {
		opts.looks.runLooks(ctx, cl, spec, darkClassMissing, &result)
	}
	checkInputs(ctx, browser, cl, opts, &result, resources)
	return result, nil
}

func waitNetworkIdle(ctx context.Context, inflightCount func() int, quietMs, maxWaitMs int) {
	deadline := time.Now().Add(time.Duration(maxWaitMs) * time.Millisecond)
	quiet := time.Duration(quietMs) * time.Millisecond
	var zeroSince time.Time
	for time.Now().Before(deadline) {
		if inflightCount() == 0 {
			if zeroSince.IsZero() {
				zeroSince = time.Now()
			} else if time.Since(zeroSince) >= quiet {
				return
			}
		} else {
			zeroSince = time.Time{}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func hasCreateLink(baseURL, slug string, links []string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	target := strings.TrimRight(u.Path, "/") + "/" + slug + "/create"
	for _, href := range links {
		p := href
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			if pu, err := url.Parse(p); err == nil {
				p = pu.Path
			}
		}
		p = strings.Split(p, "?")[0]
		if strings.TrimRight(p, "/") == target {
			return true
		}
	}
	return false
}

func missingStrings(expected, actual []string) []string {
	set := make(map[string]bool, len(actual))
	for _, a := range actual {
		set[a] = true
	}
	var missing []string
	for _, e := range expected {
		if !set[e] {
			missing = append(missing, e)
		}
	}
	return missing
}

// DiscoverSidebarPages collects unique same-prefix sidebar URLs for generic --all sweeps.
func DiscoverSidebarPages(baseURL string, links []string, limit int) []string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil
	}
	origin := u.Scheme + "://" + u.Host
	prefix := strings.TrimRight(u.Path, "/")
	skip := map[string]bool{
		"": true, "login": true, "logout": true, "profile": true,
		"health": true, "metrics": true, "backup.sql.gz": true,
	}
	seen := map[string]bool{strings.TrimRight(baseURL, "/"): true}
	var out []string
	for _, href := range links {
		p := href
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			pu, err := url.Parse(p)
			if err != nil || pu.Host != u.Host {
				continue
			}
			p = pu.Path
		}
		// A link to a fragment (#section) is the same page, not another one.
		p = strings.Split(strings.Split(p, "#")[0], "?")[0]
		p = strings.TrimRight(p, "/")
		if !strings.HasPrefix(p, prefix+"/") {
			continue
		}
		rest := strings.TrimPrefix(p, prefix+"/")
		if skip[rest] || strings.HasSuffix(rest, ".csv") || strings.HasSuffix(rest, ".pdf") {
			continue
		}
		full := origin + p
		if seen[full] {
			continue
		}
		seen[full] = true
		out = append(out, full)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// PickFirstResourceSlug extracts a primary resource slug from admin sidebar links.
func PickFirstResourceSlug(baseURL string, links []string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	prefix := strings.TrimRight(u.Path, "/")
	skip := map[string]bool{
		"": true, "login": true, "logout": true, "profile": true,
		"notifications": true, "search": true, "system": true,
	}
	var candidates []string
	for _, href := range links {
		p := href
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			if pu, err := url.Parse(p); err == nil {
				p = pu.Path
			}
		}
		if !strings.HasPrefix(p, prefix+"/") {
			continue
		}
		rest := strings.TrimPrefix(p, prefix+"/")
		rest = strings.Split(strings.Split(rest, "#")[0], "?")[0]
		rest = strings.Trim(rest, "/")
		if rest == "" || strings.Contains(rest, "/") || skip[rest] {
			continue
		}
		candidates = append(candidates, rest)
	}
	if len(candidates) == 0 {
		return ""
	}
	for _, c := range candidates {
		if c == "orders" {
			return c
		}
	}
	return candidates[0]
}

// DiscoverRecordURLs finds representative view and edit URLs for a resource from table/main links.
func DiscoverRecordURLs(baseURL, slug string, links []string) (viewURL, editURL string) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", ""
	}
	origin := u.Scheme + "://" + u.Host
	prefix := strings.TrimRight(u.Path, "/") + "/" + slug + "/"

	sorted := append([]string(nil), links...)
	sort.Strings(sorted)
	for _, href := range sorted {
		p := href
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			if pu, err := url.Parse(p); err == nil {
				p = pu.Path
			}
		}
		p = strings.Split(p, "?")[0]
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		tail := strings.TrimPrefix(p, prefix)
		if tail == "" || tail == "create" || strings.HasPrefix(tail, "export") {
			continue
		}
		if strings.HasSuffix(tail, "/edit") && editURL == "" {
			editURL = origin + p
			idPart := strings.TrimSuffix(tail, "/edit")
			if viewURL == "" && idPart != "" && !strings.Contains(idPart, "/") {
				viewURL = origin + prefix + idPart
			}
		} else if !strings.Contains(tail, "/") && viewURL == "" {
			viewURL = origin + p
			if editURL == "" {
				editURL = origin + p + "/edit"
			}
		}
	}
	return viewURL, editURL
}

func resolveRouteURL(baseURL, route string) string {
	if strings.HasPrefix(route, "http://") || strings.HasPrefix(route, "https://") {
		return route
	}
	if route == "/" || route == "" {
		return baseURL
	}
	if !strings.HasPrefix(route, "/") {
		route = "/" + route
	}
	if u, err := url.Parse(baseURL); err == nil && u.Scheme != "" && u.Host != "" {
		prefix := strings.TrimRight(u.Path, "/")
		if prefix != "" && (route == prefix || strings.HasPrefix(route, prefix+"/")) {
			return u.Scheme + "://" + u.Host + route
		}
	}
	return strings.TrimRight(baseURL, "/") + route
}

func sanitizeName(route string) string {
	s := strings.Trim(route, "/#")
	if s == "" {
		return "root"
	}
	repl := strings.NewReplacer("/", "-", "#", "-", "?", "-", "=", "-", "&", "-", ":", "-", ".", "-")
	return strings.Trim(repl.Replace(s), "-")
}

// manifestViewports turns the manifest's looks.viewports into the run's viewports. It returns nil when loupe.yaml
// already sets viewports, looks is off or the manifest lists none. An invalid list returns a note and no viewports.
func manifestViewports(opts Options, m *manifest.Manifest) ([]Viewport, string) {
	if opts.looks == nil || len(opts.Viewports) > 0 || len(opts.looks.cfg.Viewports) == 0 {
		return nil, ""
	}
	var views []Viewport
	hasRTL := false
	for _, v := range opts.looks.cfg.Viewports {
		views = append(views, Viewport{Name: v.Name, Width: v.Width, Height: v.Height, Dark: v.Dark, Mobile: v.Mobile, RTL: v.RTL, Touch: v.Touch, Media: v.Media})
		hasRTL = hasRTL || v.RTL
	}
	if m != nil && m.RTLSupported && !opts.RTLExplicit && !hasRTL {
		views = append(views, Viewport{Name: "rtl", Width: 1440, Height: 900, RTL: true})
	}
	err := ValidateViewports(views)
	if err == nil {
		err = ValidateLooks(&opts.looks.cfg, views)
	}
	if err != nil {
		return nil, fmt.Sprintf("looks: viewports from the manifest are ignored: %v", err)
	}
	return views, ""
}
