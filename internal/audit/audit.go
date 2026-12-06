package audit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/runner"
	"github.com/qalainau/loupe/internal/sheet"
)

// Options configures a Loupe visual check run.
type Options struct {
	BaseURL      string            `json:"url"`
	OutDir       string            `json:"out_dir,omitempty"`
	Cmd          string            `json:"cmd,omitempty"`
	Routes       []string          `json:"routes,omitempty"`
	Resource     string            `json:"resource,omitempty"`
	Concurrency  int               `json:"concurrency,omitempty"`
	Dark         bool              `json:"dark"`
	Mobile       bool              `json:"mobile"`
	RTL          bool              `json:"rtl"`
	WaitMs       int               `json:"wait_ms,omitempty"`
	TimeoutSec   int               `json:"timeout_sec,omitempty"`
	LoginURL     string            `json:"login_url,omitempty"`
	Email        string            `json:"email,omitempty"`
	Password     string            `json:"password,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Cookies      []CookieSpec      `json:"cookies,omitempty"`
	ChromeBin    string            `json:"chrome_bin,omitempty"`
}

// CookieSpec defines an HTTP cookie injected into Chrome before navigation.
type CookieSpec struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ShotSpec describes a single viewport/theme capture target.
type ShotSpec struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Dark   bool   `json:"dark"`
	RTL    bool   `json:"rtl"`
	Mobile bool   `json:"mobile"`
	WaitMs int    `json:"wait_ms"`
}

// DOMAudit holds deterministic layout and runtime checks extracted from the page DOM.
type DOMAudit struct {
	Title              string   `json:"title"`
	H1                 string   `json:"h1"`
	InertiaComponent   string   `json:"inertia_component,omitempty"`
	DOMNodes           int      `json:"dom_nodes"`
	TextLength         int      `json:"text_length"`
	ScrollWidth        int      `json:"scroll_width"`
	ClientWidth        int      `json:"client_width"`
	HorizontalOverflow bool     `json:"horizontal_overflow"`
	BrokenImages       int      `json:"broken_images"`
	ClippedElements    int      `json:"clipped_elements"`
	UntranslatedKeys   []string `json:"untranslated_keys,omitempty"`
	SidebarLinks       []string `json:"sidebar_links,omitempty"`
	RowLinks           []string `json:"row_links,omitempty"`
}

// ShotResult is the outcome of capturing and auditing a single page.
type ShotResult struct {
	Spec           ShotSpec    `json:"spec"`
	Status         string      `json:"status"` // PASS, WARN, FAIL
	Issues         []string    `json:"issues,omitempty"`
	ConsoleErrors  []string    `json:"console_errors,omitempty"`
	PageExceptions []string    `json:"page_exceptions,omitempty"`
	HTTPFailures   []string    `json:"http_failures,omitempty"`
	Audit          DOMAudit    `json:"audit"`
	DurationMs     int64       `json:"duration_ms"`
	ImagePath      string      `json:"image_path"`
	img            image.Image `json:"-"`
}

// Summary aggregates pass/warn/fail counts across all shots.
type Summary struct {
	Total int `json:"total"`
	Pass  int `json:"pass"`
	Warn  int `json:"warn"`
	Fail  int `json:"fail"`
}

// Report is the top-level JSON output of `loupe check`.
type Report struct {
	BaseURL         string       `json:"base_url"`
	StartedAt       string       `json:"started_at"`
	TotalDurationMs int64        `json:"total_duration_ms"`
	OutDir          string       `json:"out_dir"`
	ContactSheet    string       `json:"contact_sheet"`
	Summary         Summary      `json:"summary"`
	Shots           []ShotResult `json:"shots"`
}

// DiffReport is the top-level JSON output of `loupe diff`.
type DiffReport struct {
	BaselineDir string             `json:"baseline_dir"`
	CurrentDir  string             `json:"current_dir"`
	DiffSheet   string             `json:"diff_sheet,omitempty"`
	Changed     int                `json:"changed"`
	Unchanged   int                `json:"unchanged"`
	Results     []sheet.DiffResult `json:"results"`
}

// Run executes a full Loupe visual check: optional app launch, optional login,
// auto-discovery or explicit routes, parallel capture, DOM audit, and Contact Sheet synthesis.
func Run(ctx context.Context, opts Options) (*Report, error) {
	started := time.Now()
	if opts.BaseURL == "" {
		return nil, fmt.Errorf("url is required")
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 4
	}
	if opts.WaitMs <= 0 {
		opts.WaitMs = 600
	}
	if opts.TimeoutSec <= 0 {
		opts.TimeoutSec = 60
	}
	if opts.OutDir == "" {
		opts.OutDir = filepath.Join(".loupe", "latest")
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, time.Duration(opts.TimeoutSec)*time.Second)
	defer cancel()

	// Optionally start local app command and wait until BaseURL responds.
	proc, err := runner.Start(ctx, opts.Cmd, opts.BaseURL, 25*time.Second)
	if err != nil {
		return nil, err
	}
	defer proc.Stop()

	browser, err := cdp.Launch(ctx, opts.ChromeBin)
	if err != nil {
		return nil, err
	}
	defer browser.Close()

	baseURL := strings.TrimRight(opts.BaseURL, "/")

	// Perform form login once in the shared Chrome profile so all tabs inherit session cookies.
	if opts.Email != "" && opts.Password != "" {
		loginURL := opts.LoginURL
		if loginURL == "" {
			loginURL = baseURL + "/login"
		}
		if err := performFormLogin(ctx, browser, loginURL, opts.Email, opts.Password, opts.Headers, opts.Cookies); err != nil {
			return nil, fmt.Errorf("form login failed: %w", err)
		}
	}

	var shots []ShotResult
	var specs []ShotSpec

	if len(opts.Routes) > 0 {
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
		// Auto-discover mode: capture landing/dashboard first, then discover resources & record pages.
		dashSpec := ShotSpec{Name: "home", URL: baseURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs + 100}
		dashRes, err := captureShot(ctx, browser, dashSpec, opts)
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

		slug := opts.Resource
		if slug == "" {
			slug = PickFirstResourceSlug(baseURL, dashRes.Audit.SidebarLinks)
		}
		if slug != "" {
			idxURL := baseURL + "/" + slug
			idxSpec := ShotSpec{Name: slug + "-index", URL: idxURL, Width: 1440, Height: 900, WaitMs: opts.WaitMs + 100}
			idxRes, err := captureShot(ctx, browser, idxSpec, opts)
			if err != nil {
				return nil, fmt.Errorf("capture %s index: %w", slug, err)
			}
			shots = append(shots, idxRes)

			specs = append(specs, ShotSpec{Name: slug + "-create", URL: idxURL + "/create", Width: 1440, Height: 900, WaitMs: opts.WaitMs})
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

	if len(specs) > 0 {
		results := make([]ShotResult, len(specs))
		sem := make(chan struct{}, opts.Concurrency)
		var wg sync.WaitGroup
		for i, sp := range specs {
			wg.Add(1)
			go func(idx int, spec ShotSpec) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				res, err := captureShot(ctx, browser, spec, opts)
				if err != nil {
					results[idx] = ShotResult{
						Spec:   spec,
						Status: "FAIL",
						Issues: []string{"capture error: " + err.Error()},
					}
					return
				}
				results[idx] = res
			}(i, sp)
		}
		wg.Wait()
		shots = append(shots, results...)
	}

	tiles := make([]sheet.Tile, 0, len(shots))
	var sum Summary
	sum.Total = len(shots)
	for _, s := range shots {
		switch s.Status {
		case "PASS":
			sum.Pass++
		case "WARN":
			sum.Warn++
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
	if err := sheet.WriteContactSheet(sheetPath, tiles); err != nil {
		return nil, fmt.Errorf("contact sheet: %w", err)
	}

	rep := &Report{
		BaseURL:         baseURL,
		StartedAt:       started.Format(time.RFC3339),
		TotalDurationMs: time.Since(started).Milliseconds(),
		OutDir:          opts.OutDir,
		ContactSheet:    sheetPath,
		Summary:         sum,
		Shots:           shots,
	}

	raw, _ := json.MarshalIndent(rep, "", "  ")
	if err := os.WriteFile(filepath.Join(opts.OutDir, "report.json"), raw, 0o644); err != nil {
		return nil, err
	}
	return rep, nil
}

// DiffDirs compares matching PNG screenshots between baselineDir and currentDir.
func DiffDirs(baselineDir, currentDir, outDir string, thresholdPct float64) (*DiffReport, error) {
	if outDir == "" {
		outDir = filepath.Join(currentDir, "diff")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(currentDir)
	if err != nil {
		return nil, err
	}

	rep := &DiffReport{
		BaselineDir: baselineDir,
		CurrentDir:  currentDir,
	}
	var diffTiles []sheet.Tile

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".png") || e.Name() == "contact-sheet.png" || e.Name() == "diff-sheet.png" {
			continue
		}
		basePath := filepath.Join(baselineDir, e.Name())
		if _, err := os.Stat(basePath); err != nil {
			continue
		}
		curPath := filepath.Join(currentDir, e.Name())
		name := strings.TrimSuffix(e.Name(), ".png")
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

	raw, _ := json.MarshalIndent(rep, "", "  ")
	_ = os.WriteFile(filepath.Join(outDir, "diff-report.json"), raw, 0o644)
	return rep, nil
}

func performFormLogin(ctx context.Context, browser *cdp.Browser, loginURL, email, password string, headers map[string]string, cookies []CookieSpec) error {
	tab, err := browser.NewTab()
	if err != nil {
		return err
	}
	defer browser.CloseTab(tab.ID)

	cl, err := cdp.Dial(tab.WebSocketDebuggerURL)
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
	time.Sleep(400 * time.Millisecond)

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
		const emailEl = document.querySelector('input[type="email"], input[name="email"], input[name="username"]');
		const passEl = document.querySelector('input[type="password"], input[name="password"]');
		if (!emailEl || !passEl) return 'missing_inputs';
		setVal(emailEl, %s);
		setVal(passEl, %s);
		const btn = document.querySelector('button[type="submit"], input[type="submit"]');
		if (btn) { btn.click(); return 'clicked'; }
		const form = emailEl.closest('form');
		if (form) { form.submit(); return 'submitted'; }
		return 'no_submit';
	})()`, string(emailJSON), string(passJSON))

	if _, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": js, "returnByValue": true}); err != nil {
		return err
	}
	time.Sleep(1200 * time.Millisecond)
	return nil
}

func applyHeadersAndCookies(ctx context.Context, cl *cdp.Client, targetURL string, headers map[string]string, cookies []CookieSpec) {
	if len(headers) > 0 {
		_, _ = cl.Call(ctx, "Network.setExtraHTTPHeaders", map[string]any{"headers": headers})
	}
	if len(cookies) > 0 {
		for _, ck := range cookies {
			_, _ = cl.Call(ctx, "Network.setCookie", map[string]any{
				"name":  ck.Name,
				"value": ck.Value,
				"url":   targetURL,
			})
		}
	}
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

const auditJS = `(() => {
  const h1El = document.querySelector('h1');
  const text = (document.body && document.body.innerText) ? document.body.innerText.trim() : '';
  const imgs = Array.from(document.querySelectorAll('img'));
  const brokenImages = imgs.filter(i => i.complete && i.naturalWidth === 0).length;

  const vw = window.innerWidth;
  let clipped = 0;
  const interactive = document.querySelectorAll('button, a, input, select, textarea');
  for (const el of interactive) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    const style = window.getComputedStyle(el);
    if (style.visibility === 'hidden' || style.display === 'none' || style.opacity === '0') continue;
    if (r.right > vw + 4 && r.left < vw) {
      let p = el.parentElement;
      let inScroll = false;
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

  let inertiaComponent = '';
  const appEl = document.getElementById('app');
  if (appEl && appEl.dataset && appEl.dataset.page) {
    try {
      const parsed = JSON.parse(appEl.dataset.page);
      inertiaComponent = parsed.component || '';
    } catch (_) {}
  }

  const sidebarLinks = Array.from(document.querySelectorAll('nav a[href], aside a[href]'))
    .map(a => a.getAttribute('href') || '')
    .filter(Boolean);

  const rowLinks = Array.from(document.querySelectorAll('table a[href], main a[href]'))
    .map(a => a.getAttribute('href') || '')
    .filter(Boolean);

  return JSON.stringify({
    title: document.title || '',
    h1: h1El ? h1El.innerText.trim() : '',
    inertia_component: inertiaComponent,
    dom_nodes: document.querySelectorAll('*').length,
    text_length: text.length,
    scroll_width: document.documentElement.scrollWidth,
    client_width: document.documentElement.clientWidth,
    horizontal_overflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 2,
    broken_images: brokenImages,
    clipped_elements: clipped,
    untranslated_keys: untranslated,
    sidebar_links: Array.from(new Set(sidebarLinks)),
    row_links: Array.from(new Set(rowLinks)).slice(0, 60)
  });
})()`

func captureShot(ctx context.Context, browser *cdp.Browser, spec ShotSpec, opts Options) (ShotResult, error) {
	started := time.Now()
	tab, err := browser.NewTab()
	if err != nil {
		return ShotResult{}, err
	}
	defer browser.CloseTab(tab.ID)

	cl, err := cdp.Dial(tab.WebSocketDebuggerURL)
	if err != nil {
		return ShotResult{}, err
	}
	defer cl.Close()

	_, _ = cl.Call(ctx, "Page.enable", nil)
	_, _ = cl.Call(ctx, "Runtime.enable", nil)
	_, _ = cl.Call(ctx, "Network.enable", nil)
	applyHeadersAndCookies(ctx, cl, spec.URL, opts.Headers, opts.Cookies)

	if _, err := cl.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             spec.Width,
		"height":            spec.Height,
		"deviceScaleFactor": 1,
		"mobile":            spec.Mobile,
	}); err != nil {
		return ShotResult{}, err
	}

	if spec.Dark {
		_, _ = cl.Call(ctx, "Emulation.setEmulatedMedia", map[string]any{
			"features": []map[string]string{{"name": "prefers-color-scheme", "value": "dark"}},
		})
	}

	var (
		evMu           sync.Mutex
		consoleErrors  []string
		pageExceptions []string
		httpFailures   []string
		loadFired      = make(chan struct{}, 1)
	)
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
						Response struct {
							URL    string `json:"url"`
							Status int    `json:"status"`
						} `json:"response"`
					}
					if json.Unmarshal(ev.Params, &p) == nil && p.Response.Status >= 400 {
						evMu.Lock()
						httpFailures = append(httpFailures, fmt.Sprintf("%d %s", p.Response.Status, p.Response.URL))
						evMu.Unlock()
					}
				}
			}
		}
	}()
	defer close(stopEv)

	if _, err := cl.Call(ctx, "Page.navigate", map[string]any{"url": spec.URL}); err != nil {
		return ShotResult{}, err
	}

	select {
	case <-loadFired:
	case <-time.After(12 * time.Second):
	case <-ctx.Done():
		return ShotResult{}, ctx.Err()
	}

	if spec.Dark {
		_, _ = cl.Call(ctx, "Runtime.evaluate", map[string]any{
			"expression": `document.documentElement.classList.add('dark');`,
		})
	}
	if spec.RTL {
		_, _ = cl.Call(ctx, "Runtime.evaluate", map[string]any{
			"expression": `document.documentElement.setAttribute('dir', 'rtl');`,
		})
	}

	wait := time.Duration(spec.WaitMs) * time.Millisecond
	if wait <= 0 {
		wait = 600 * time.Millisecond
	}
	time.Sleep(wait)

	evalRes, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    auditJS,
		"returnByValue": true,
	})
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

	shotRaw, err := cl.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		return ShotResult{}, err
	}
	var shotWrap struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(shotRaw, &shotWrap); err != nil {
		return ShotResult{}, err
	}
	pngBytes, err := base64.StdEncoding.DecodeString(shotWrap.Data)
	if err != nil {
		return ShotResult{}, err
	}

	imgPath := filepath.Join(opts.OutDir, spec.Name+".png")
	if err := os.WriteFile(imgPath, pngBytes, 0o644); err != nil {
		return ShotResult{}, err
	}
	decoded, _ := png.Decode(bytes.NewReader(pngBytes))

	evMu.Lock()
	cErrs := append([]string(nil), consoleErrors...)
	pExcs := append([]string(nil), pageExceptions...)
	hFails := append([]string(nil), httpFailures...)
	evMu.Unlock()

	status := "PASS"
	var issues []string
	if len(pExcs) > 0 {
		status = "FAIL"
		issues = append(issues, fmt.Sprintf("%d uncaught JS exception(s)", len(pExcs)))
	}
	if len(hFails) > 0 {
		status = "FAIL"
		issues = append(issues, fmt.Sprintf("%d HTTP >=400 response(s)", len(hFails)))
	}
	if audit.TextLength < 20 {
		status = "FAIL"
		issues = append(issues, "page appears empty (text_length < 20)")
	}
	if len(cErrs) > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("%d console error(s)", len(cErrs)))
	}
	if audit.HorizontalOverflow {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("horizontal overflow (%dpx > %dpx)", audit.ScrollWidth, audit.ClientWidth))
	}
	if audit.BrokenImages > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("%d broken image(s)", audit.BrokenImages))
	}
	if audit.ClippedElements > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("%d clipped interactive element(s)", audit.ClippedElements))
	}
	if len(audit.UntranslatedKeys) > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("untranslated keys: %s", strings.Join(audit.UntranslatedKeys, ", ")))
	}

	return ShotResult{
		Spec:           spec,
		Status:         status,
		Issues:         issues,
		ConsoleErrors:  cErrs,
		PageExceptions: pExcs,
		HTTPFailures:   hFails,
		Audit:          audit,
		DurationMs:     time.Since(started).Milliseconds(),
		ImagePath:      imgPath,
		img:            decoded,
	}, nil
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
		rest = strings.Split(rest, "?")[0]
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
	return strings.TrimRight(baseURL, "/") + route
}

func sanitizeName(route string) string {
	s := strings.Trim(route, "/")
	if s == "" {
		return "root"
	}
	repl := strings.NewReplacer("/", "-", "?", "-", "=", "-", "&", "-", ":", "-", ".", "-")
	return repl.Replace(s)
}
