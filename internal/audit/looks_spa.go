package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

// spaCount is what the spa check compares: measured on the full page load of a page, then after navigating to it.
type spaCount struct {
	Scope   int      `json:"scope"` // visible elements matching the scope (-1 for the default scope, which is not counted)
	Canvas  int      `json:"canvas"`
	Doubled []string `json:"doubled"`
	Path    string   `json:"path"`
	dark    bool
	pageURL string
}

const spaCountJS = `(scope) => {
  const visible = (element) => { const box = element.getBoundingClientRect(); return box.width > 0 && box.height > 0; };
  const body = scope === 'body';
  let list = [];
  try { list = [...document.querySelectorAll(body ? 'body *' : scope)]; } catch {}
  const ids = list.filter((element) => element.id).map((element) => element.id);
  return {
    scope: body ? -1 : list.filter(visible).length,
    canvas: [...document.querySelectorAll('canvas')].filter(visible).length,
    doubled: [...new Set(ids.filter((id, index) => ids.indexOf(id) !== index))].slice(0, 3),
    path: location.pathname,
  };
}`

func (p *looksPlan) spaConfigured() bool {
	return p != nil && p.cfg.SPA != nil && p.cfg.SPA.Detect != "" && p.cfg.SPA.Navigate != ""
}

// spaCounts measures a settled full page load for the spa check.
func (p *looksPlan) spaCounts(ctx context.Context, cl *cdp.Client, spec ShotSpec) *spaCount {
	if !p.spaConfigured() {
		return nil
	}
	var c spaCount
	if err := evalValue(ctx, cl, "("+spaCountJS+")("+jsStr(p.scope)+")", false, 15*time.Second, &c); err != nil {
		return nil
	}
	c.dark, c.pageURL = spec.Dark, spec.URL
	return &c
}

// allowedGo reports whether an allow entry with a reason covers a check on a page (used by checks that are decided in Go).
func (p *looksPlan) allowedGo(page, check string) bool {
	for _, a := range p.cfg.Allow {
		if strings.TrimSpace(a.Reason) != "" && looksCheckName(a.Check) == check && (a.Page == "" || a.Page == page) && a.Selector == "" {
			return true
		}
	}
	return false
}

type spaPage struct {
	url    string
	counts *spaCount
}

// spaPages picks the pages the SPA walk visits: plain pages of the first browser context, with the counts of their dark
// full load (else of the first variant that was inspected).
func spaPages(shots []ShotResult) (pages []spaPage, contextID string, spec ShotSpec) {
	index := map[string]int{}
	for _, s := range shots {
		if s.spa == nil || s.Status == "SKIPPED" || s.Spec.Modal != "" || s.Spec.Lang != "" {
			continue
		}
		if len(pages) == 0 {
			contextID, spec = s.Spec.BrowserContextID, s.Spec
		}
		if s.Spec.BrowserContextID != contextID {
			continue
		}
		if i, ok := index[s.Spec.URL]; ok {
			if s.Spec.Dark && !pages[i].counts.dark {
				pages[i].counts = s.spa
			}
			continue
		}
		index[s.Spec.URL] = len(pages)
		pages = append(pages, spaPage{url: s.Spec.URL, counts: s.spa})
	}
	return pages, contextID, spec
}

// runSPA walks the pages in one tab with spa.navigate (no page loads) and back to the first, comparing each arrival with
// the full load of the same page: no new JS errors, no fewer scope elements or canvases, no duplicate ids. It returns
// one result per navigation and notes for the run.
func (p *looksPlan) runSPA(ctx context.Context, browser *cdp.Browser, opts Options, shots []ShotResult) ([]ShotResult, []string) {
	if !p.on("spa") {
		return nil, nil
	}
	if !p.spaConfigured() {
		return nil, []string{"looks: spa skipped (looks.spa needs detect and navigate)"}
	}
	pages, contextID, first := spaPages(shots)
	if len(pages) < 2 {
		return nil, []string{"looks: spa skipped (fewer than two pages were inspected)"}
	}
	tab, err := browser.NewTabInContext(contextID)
	if err != nil {
		return nil, []string{"looks: spa skipped (" + err.Error() + ")"}
	}
	defer browser.CloseTab(tab.ID)
	cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
	if err != nil {
		return nil, []string{"looks: spa skipped (" + err.Error() + ")"}
	}
	defer cl.Close()
	_, _ = cl.Call(ctx, "Page.enable", nil)
	_, _ = cl.Call(ctx, "Runtime.enable", nil)
	_, _ = cl.Call(ctx, "Network.enable", nil)
	installInitScripts(ctx, cl, p, nil, false)
	headers := map[string]string{}
	for k, v := range opts.Headers {
		headers[k] = v
	}
	for k, v := range first.ExtraHeaders {
		headers[k] = v
	}
	applyHeadersAndCookies(ctx, cl, first.URL, headers, append(append([]CookieSpec(nil), opts.Cookies...), first.ExtraCookies...))
	_, _ = cl.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 900, "deviceScaleFactor": 1, "mobile": false})
	_, _ = cl.Call(ctx, "Emulation.setEmulatedMedia", map[string]any{"features": emulatedFeatures(true, nil)})

	var (
		mu                                  sync.Mutex
		consoleErrors, exceptions, windowEr []string
	)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case ev := <-cl.Events:
				switch ev.Method {
				case "Runtime.bindingCalled":
					if msg := windowErrorFromEvent(ev.Params); msg != "" {
						mu.Lock()
						windowEr = append(windowEr, msg)
						mu.Unlock()
					}
				case "Runtime.consoleAPICalled":
					var e struct {
						Type string `json:"type"`
						Args []struct {
							Value       any    `json:"value"`
							Description string `json:"description"`
						} `json:"args"`
					}
					if json.Unmarshal(ev.Params, &e) == nil && e.Type == "error" {
						var parts []string
						for _, a := range e.Args {
							if a.Description != "" {
								parts = append(parts, a.Description)
							} else if a.Value != nil {
								parts = append(parts, fmt.Sprintf("%v", a.Value))
							}
						}
						mu.Lock()
						consoleErrors = append(consoleErrors, strings.Join(parts, " "))
						mu.Unlock()
					}
				case "Runtime.exceptionThrown":
					var e struct {
						ExceptionDetails struct {
							Text      string `json:"text"`
							Exception struct {
								Description string `json:"description"`
							} `json:"exception"`
						} `json:"exceptionDetails"`
					}
					if json.Unmarshal(ev.Params, &e) == nil {
						msg := e.ExceptionDetails.Exception.Description
						if msg == "" {
							msg = e.ExceptionDetails.Text
						}
						mu.Lock()
						exceptions = append(exceptions, msg)
						mu.Unlock()
					}
				}
			}
		}
	}()

	if err := navigate(ctx, cl, pages[0].url); err != nil {
		return nil, []string{"looks: spa skipped (" + err.Error() + ")"}
	}
	waitReady(ctx, cl, ShotSpec{WaitMs: 5000})
	waitStable(ctx, cl, 40, 2500)
	var isSPA bool
	if err := evalValue(ctx, cl, "(() => { try { return !!("+p.cfg.SPA.Detect+"); } catch { return false; } })()", false, 10*time.Second, &isSPA); err != nil || !isSPA {
		return nil, []string{"looks: spa skipped (looks.spa.detect is not true on " + looksPage(pages[0].url) + ")"}
	}

	var out []ShotResult
	visit := func(page spaPage, back bool) {
		mu.Lock()
		before := [3]int{len(consoleErrors), len(exceptions), len(windowEr)}
		mu.Unlock()
		started := time.Now()
		target := page.url
		if u, err := url.Parse(target); err == nil {
			target = u.RequestURI()
		}
		path := looksPage(page.url)
		name := "spa-" + sanitizeName(path)
		if back {
			name += "-back"
		}
		res := ShotResult{Spec: ShotSpec{Name: name, URL: page.url, Width: 1440, Height: 900, Dark: true, Persona: first.Persona, BrowserContextID: contextID}, Status: "PASS", looksRan: true}
		finding := func(kind, detail string) {
			if p.allowedGo(path, "spa") {
				return
			}
			res.Looks = append(res.Looks, LooksFinding{Check: "spa", Kind: kind, Sample: path, Detail: detail})
		}
		if err := evalValue(ctx, cl, strings.ReplaceAll(p.cfg.SPA.Navigate, "{url}", jsStr(target)), false, 15*time.Second, nil); err != nil {
			finding("navigate", "spa.navigate failed: "+truncate(err.Error(), 120))
		}
		// Arrival: the path of the full load of this page, within 15 seconds.
		arrived := false
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline) && ctx.Err() == nil; {
			var at string
			if evalValue(ctx, cl, `location.pathname`, false, 5*time.Second, &at) == nil && at == page.counts.Path {
				arrived = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !arrived {
			var at string
			_ = evalValue(ctx, cl, `location.pathname`, false, 5*time.Second, &at)
			finding("not-navigated", fmt.Sprintf("stayed on %s, expected %s within 15s", at, page.counts.Path))
		}
		waitStable(ctx, cl, 40, 2500)
		// Parts that render late (lazy components) get up to 8 seconds to come back.
		var now spaCount
		for deadline := time.Now().Add(8 * time.Second); ctx.Err() == nil; {
			if err := evalValue(ctx, cl, "("+spaCountJS+")("+jsStr(p.scope)+")", false, 15*time.Second, &now); err == nil && now.Scope >= page.counts.Scope && now.Canvas >= page.counts.Canvas {
				break
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if spaScopeLost(page.counts.Scope, now.Scope) {
			finding("missing", fmt.Sprintf("%d scope elements on a full load, %d after navigation", page.counts.Scope, now.Scope))
		}
		if now.Canvas < page.counts.Canvas {
			finding("canvas", fmt.Sprintf("%d canvas on a full load, %d after navigation", page.counts.Canvas, now.Canvas))
		}
		if len(now.Doubled) > 0 {
			finding("duplicate-id", "the same id twice: "+strings.Join(now.Doubled, ", "))
		}
		time.Sleep(100 * time.Millisecond) // errors arrive as events
		mu.Lock()
		errs := append([]string(nil), consoleErrors[before[0]:]...)
		errs = append(errs, exceptions[before[1]:]...)
		errs = append(errs, newWindowErrors(windowEr[before[2]:], errs)...)
		mu.Unlock()
		if len(errs) > 0 {
			finding("errors", truncate(strings.Join(errs, " | "), 300))
		}
		res.DurationMs = time.Since(started).Milliseconds()
		out = append(out, res)
	}
	for _, page := range pages[1:] {
		if ctx.Err() != nil {
			break
		}
		visit(page, false)
	}
	if ctx.Err() == nil {
		visit(pages[0], true)
	}
	return out, nil
}

// spaScopeLost says whether a page lost its scope elements after a SPA navigation. Counts move a little with time (a
// calendar or a list that renders a few cells late), so only a real loss counts: none left (what looks reports) or more
// than a fifth gone.
func spaScopeLost(fullLoad, now int) bool {
	return fullLoad > 0 && (now == 0 || now*5 < fullLoad*4)
}
