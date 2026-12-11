package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

type indexedSpec struct {
	idx  int
	spec ShotSpec
}

type shotGroup struct {
	url              string
	persona          string
	browserContextID string
	extraHeaders     map[string]string
	extraCookies     []CookieSpec
	items            []indexedSpec
}

// variantToggleJS puts the page into a variant's dark / direction state. Only the RTL variant forces dir="rtl". Every other
// variant keeps the direction the app itself rendered: an Arabic or Hebrew locale page arrives with dir="rtl", and forcing
// "ltr" on it would break its layout and report the damage.
func variantToggleJS(dark, rtl bool) string {
	return fmt.Sprintf(`(() => {
			const root = document.documentElement;
			if (!window.__loupeDir) window.__loupeDir = { set: root.hasAttribute('dir'), value: root.getAttribute('dir') };
			root.classList.toggle('dark', %t);
			if (%t) root.setAttribute('dir', 'rtl');
			else if (window.__loupeDir.set) root.setAttribute('dir', window.__loupeDir.value);
			else root.removeAttribute('dir');
			window.scrollTo(0, 0);
		})()`, dark, rtl)
}

func expandSpecsForPersonas(baseSpecs []ShotSpec, personas []PersonaConfig, contexts map[string]string) []ShotSpec {
	var out []ShotSpec
	for _, p := range personas {
		bcID := contexts[p.Name]
		for _, sp := range baseSpecs {
			if sp.Persona != "" && sp.Persona != p.Name {
				continue
			}
			cp := sp
			cp.Persona = p.Name
			cp.BrowserContextID = bcID
			if len(personas) > 1 {
				cp.Name = p.Name + "-" + sp.Name
			}
			if len(p.Headers) > 0 {
				cp.ExtraHeaders = make(map[string]string, len(sp.ExtraHeaders)+len(p.Headers))
				for k, v := range sp.ExtraHeaders {
					cp.ExtraHeaders[k] = v
				}
				for k, v := range p.Headers {
					cp.ExtraHeaders[k] = v
				}
			}
			if len(p.Cookies) > 0 {
				cp.ExtraCookies = append(append([]CookieSpec(nil), sp.ExtraCookies...), p.Cookies...)
			}
			out = append(out, cp)
		}
	}
	return out
}

// groupSpecs batches variants (Light/Dark/Mobile/RTL) of the same URL+Persona into one tab
// so the page is loaded once and switched in-place (~3-4x faster).
// Specs with Steps run in their own isolated group to avoid cross-step state leakage.
func groupSpecs(specs []ShotSpec) []shotGroup {
	var groups []shotGroup
	keyToIdx := make(map[string]int)

	for i, sp := range specs {
		if len(sp.Steps) > 0 {
			groups = append(groups, shotGroup{
				url:              sp.URL,
				persona:          sp.Persona,
				browserContextID: sp.BrowserContextID,
				extraHeaders:     sp.ExtraHeaders,
				extraCookies:     sp.ExtraCookies,
				items:            []indexedSpec{{idx: i, spec: sp}},
			})
			continue
		}
		// Touch emulation only reaches documents loaded after it is switched on, so touch and non-touch variants cannot share a
		// page load: a page loaded as desktop and then switched to mobile never ran its touch-dependent init code.
		key := sp.BrowserContextID + "\x00" + sp.Persona + "\x00" + sp.URL + "\x00" + mediaKey(sp.Media) + fmt.Sprintf("\x00%t\x00%t", sp.Mobile, sp.touchOn())
		if gi, ok := keyToIdx[key]; ok {
			groups[gi].items = append(groups[gi].items, indexedSpec{idx: i, spec: sp})
		} else {
			keyToIdx[key] = len(groups)
			groups = append(groups, shotGroup{
				url:              sp.URL,
				persona:          sp.Persona,
				browserContextID: sp.BrowserContextID,
				extraHeaders:     sp.ExtraHeaders,
				extraCookies:     sp.ExtraCookies,
				items:            []indexedSpec{{idx: i, spec: sp}},
			})
		}
	}
	return groups
}

// captureGroup loads a URL once in a new tab, then switches viewport/dark/RTL in-place for each variant.
func captureGroup(ctx context.Context, browser *cdp.Browser, grp shotGroup, opts Options) []indexedResult {
	return captureGroupOn(ctx, browser, grp, opts, nil)
}

// captureGroupOn is captureGroup on a tab from slot: it reuses slot.page when that tab can load this group (same browser
// context, a different document) and puts the tab back into slot when it is still good. A nil slot opens and closes a tab.
func captureGroupOn(ctx context.Context, browser *cdp.Browser, grp shotGroup, opts Options, slot *pageSlot) []indexedResult {
	if len(grp.items) == 1 && len(grp.items[0].spec.Steps) > 0 {
		res, err := captureShot(ctx, browser, grp.items[0].spec, opts)
		if err != nil {
			res = ShotResult{
				Spec:   grp.items[0].spec,
				Status: "FAIL",
				Issues: []string{"capture error: " + err.Error()},
			}
		}
		return []indexedResult{{idx: grp.items[0].idx, res: res}}
	}

	out, stall := captureGroupTry(ctx, browser, grp, opts, slot)
	if stall == nil {
		return out
	}
	// The tab did not answer. captureGroupTry closed it and left the slot empty, so the retry opens a fresh tab. Shots that
	// were captured before the stall keep their results; only the rest is captured again.
	var rest []indexedSpec
	for i, it := range grp.items {
		if out[i].res.Status == "" {
			rest = append(rest, it)
		}
	}
	retry := grp
	retry.items = rest
	var out2 []indexedResult
	if ctx.Err() == nil {
		out2, stall = captureGroupTry(ctx, browser, retry, opts, slot)
	}
	byIdx := map[int]ShotResult{}
	for _, r := range out2 {
		if r.res.Status != "" {
			byIdx[r.idx] = r.res
		}
	}
	for i, it := range grp.items {
		if out[i].res.Status != "" {
			continue
		}
		if r, ok := byIdx[it.idx]; ok {
			out[i] = indexedResult{idx: it.idx, res: r}
			continue
		}
		out[i] = indexedResult{idx: it.idx, res: ShotResult{Spec: it.spec, Status: "FAIL", Issues: []string{"capture error: " + stall.Error()}}}
	}
	return out
}

// captureGroupTry is one attempt at a group on one tab. A non-nil error means the tab stopped responding: the tab is closed,
// the slot is empty, and the entries of out whose Status is empty were not captured.
func captureGroupTry(ctx context.Context, browser *cdp.Browser, grp shotGroup, opts Options, slot *pageSlot) ([]indexedResult, error) {
	out := make([]indexedResult, len(grp.items))
	failAll := func(err error) []indexedResult {
		for i, it := range grp.items {
			out[i] = indexedResult{
				idx: it.idx,
				res: ShotResult{
					Spec:   it.spec,
					Status: "FAIL",
					Issues: []string{"capture error: " + err.Error()},
				},
			}
		}
		return out
	}

	endTab := stage("tab open")
	var page *pooledPage
	if slot != nil && slot.page != nil {
		if slot.keep && slot.page.ctxID == grp.browserContextID && slot.page.docURL != docKey(grp.url) {
			page = slot.page
		} else {
			slot.page.close(browser)
		}
		slot.page = nil
	}
	reused := page != nil
	if !reused {
		tab, err := browser.NewTabInContext(grp.browserContextID)
		if err != nil {
			endTab()
			return failAll(err), nil
		}
		cl, err := cdp.DialPage(tab.WebSocketDebuggerURL)
		if err != nil {
			endTab()
			browser.CloseTab(tab.ID)
			return failAll(err), nil
		}
		page = &pooledPage{tab: tab, cl: cl, ctxID: grp.browserContextID}
	}
	endTab()
	cl := page.cl
	gd := groupTimeout(grp)
	if opts.Probe {
		gd += opts.probeGroupExtra()
	}
	parent := ctx
	ctx, cancelG := context.WithTimeout(parent, gd)
	defer cancelG()
	var stall error
	// stalled reports why the tab is considered hung: one call did not answer in time, or the whole group ran past its deadline.
	stalled := func() error {
		if stall == nil && parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			stall = &stallError{what: fmt.Sprintf("the group did not finish within %s", gd.Round(time.Millisecond))}
		}
		return stall
	}
	call := func(method string, params any) (json.RawMessage, error) {
		r, err := callT(ctx, cl, method, params, callTimeout)
		var se *stallError
		if errors.As(err, &se) && stall == nil {
			stall = err
			cancelG()
		}
		return r, err
	}
	fail := func(err error) ([]indexedResult, error) {
		if s := stalled(); s != nil {
			return out, s
		}
		return failAll(err), nil
	}
	healthy := false
	defer func() {
		if healthy && slot != nil && slot.keep {
			slot.page = page
			return
		}
		defer stage("tab close")()
		page.close(browser)
	}()

	if reused {
		resetPage(ctx, cl, page)
	} else {
		_, _ = call("Page.enable", nil)
		_, _ = call("Runtime.enable", nil)
		_, _ = call("Network.enable", nil)
	}
	page.scripts = installInitScripts(ctx, cl, opts.looks, grp.items[0].spec.Media, grp.items[0].spec.Modal != "")

	mergedHeaders := make(map[string]string, len(opts.Headers)+len(grp.extraHeaders))
	for k, v := range opts.Headers {
		mergedHeaders[k] = v
	}
	for k, v := range grp.extraHeaders {
		mergedHeaders[k] = v
	}
	mergedCookies := append(append([]CookieSpec(nil), opts.Cookies...), grp.extraCookies...)
	first := grp.items[0].spec
	mergedHeaders = prepareTabEmulation(ctx, cl, first, mergedHeaders)
	applyHeadersAndCookies(ctx, cl, grp.url, mergedHeaders, mergedCookies)

	if _, err := call("Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             first.Width,
		"height":            first.Height,
		"deviceScaleFactor": 1,
		"mobile":            first.Mobile,
	}); err != nil {
		return fail(err)
	}

	var (
		replayResources = make(map[string]replayResource)
		evMu            sync.Mutex
		consoleErrors   []string
		pageExceptions  []string
		writeRequests   []string
		writePending    = make(map[string]struct{}) // non-GET requests that have not finished
		windowErrors    []string
		resizedAt       = -1 // index in windowErrors at Loupe's first in-place resize (-1: none yet)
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
	evDone := make(chan struct{})
	var mainFrame, docLoader string
	go func() {
		defer close(evDone)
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
				case "Page.javascriptDialogOpening":
					// An alert, confirm or prompt blocks the page (and every call to it) until someone answers. Nobody is
					// watching, so cancel it: the probe's clicks and keys can open one.
					_, _ = cl.Call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": false})
				case "Fetch.requestPaused":
					netIntercept.handlePaused(ctx, cl, ev.Params)
				case "Network.requestWillBeSent":
					var p struct {
						RequestID string `json:"requestId"`
						LoaderID  string `json:"loaderId"`
						FrameID   string `json:"frameId"`
						Type      string `json:"type"`
						Request   struct {
							Method string `json:"method"`
							URL    string `json:"url"`
						} `json:"request"`
					}
					if json.Unmarshal(ev.Params, &p) == nil && p.RequestID != "" {
						if reused {
							// The tab still shows the previous page until the new document commits, and that page may keep
							// requesting (and its requests are cancelled without an event). Only count requests of the new document.
							if docLoader == "" {
								if p.Type != "Document" {
									continue
								}
								mainFrame, docLoader = p.FrameID, p.LoaderID
							} else if p.Type == "Document" && p.FrameID == mainFrame {
								docLoader = p.LoaderID // the page itself navigated on
							} else if p.FrameID == mainFrame && p.LoaderID != docLoader {
								continue
							}
						}
						if p.Request.Method != "GET" && p.Request.Method != "HEAD" {
							evMu.Lock()
							writeRequests = append(writeRequests, probeWriteTarget(p.Request.Method, p.Request.URL))
							writePending[p.RequestID] = struct{}{}
							evMu.Unlock()
						}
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
					}
					if json.Unmarshal(ev.Params, &p) == nil && p.RequestID != "" {
						evMu.Lock()
						delete(inflight, p.RequestID)
						delete(writePending, p.RequestID)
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
						if reused && !hasRT {
							// A response of the page this tab showed before: not part of this group.
							evMu.Unlock()
							continue
						}
						if opts.AutoInputs && hasRT && rt.method == "GET" && p.Response.Status >= 200 && p.Response.Status < 300 {
							replayResources[p.Response.URL] = replayResource{p.RequestID, p.Type, p.Response.MimeType, p.Response.Status, p.Response.Headers}
						}
						var durMs int64
						if hasRT {
							durMs = time.Since(rt.started).Milliseconds()
						}
						if p.Response.Status >= 400 && !isFavicon404 {
							httpFailures = append(httpFailures, fmt.Sprintf("%d %s", p.Response.Status, p.Response.URL))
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
	defer func() {
		close(stopEv)
		<-evDone
	}()

	if opts.ReadOnly {
		if err := netIntercept.enableReadOnly(ctx, cl); err != nil {
			return fail(err)
		}
	}

	if len(first.Media) > 0 {
		// Apply the viewport's media features before the page loads, so the page starts in that state.
		_, _ = call("Emulation.setEmulatedMedia", map[string]any{"features": emulatedFeatures(first.Dark, first.Media)})
	}
	loadStarted := time.Now()
	page.docURL = docKey(grp.url)
	endNav := stage("navigate+load")
	if err := navigate(ctx, cl, grp.url); err != nil {
		endNav()
		return fail(err)
	}
	select {
	case <-loadFired:
	case <-time.After(12 * time.Second):
	case <-ctx.Done():
		endNav()
		return fail(ctx.Err())
	}
	endNav()

	endIdle := stage("network idle")
	waitNetworkIdle(ctx, inflightCount, 100, 4000)
	endIdle()
	endStable := stage("stable (1st)")
	waitStable(ctx, cl, 40, 2500)
	endStable()
	if inflightCount() > 0 {
		endIdle2 := stage("network idle (retry)")
		waitNetworkIdle(ctx, inflightCount, 80, 3000)
		waitStable(ctx, cl, 35, 1000)
		endIdle2()
	}

	probeOK := false // the first variant was captured as a page (not an error, not a JSON response)
	for i, it := range grp.items {
		if s := stalled(); s != nil {
			return out, s
		}
		varStarted := time.Now()
		if i == 0 {
			varStarted = loadStarted
		}
		sp := it.spec

		if i > 0 {
			// Resizing the loaded page can make the page's own ResizeObserver callbacks miss a frame; the browser then
			// reports "ResizeObserver loop ..." although a fresh load at this size does not. Errors of that kind that
			// arrive after Loupe's resize are not the page's (a fresh load, variant 0, still counts them).
			evMu.Lock()
			if resizedAt < 0 {
				resizedAt = len(windowErrors)
			}
			evMu.Unlock()
			_, _ = call("Emulation.setDeviceMetricsOverride", map[string]any{
				"width":             sp.Width,
				"height":            sp.Height,
				"deviceScaleFactor": 1,
				"mobile":            sp.Mobile,
			})
		}

		endSwitch := stage("variant switch")
		_, _ = call("Emulation.setEmulatedMedia", map[string]any{
			"features": emulatedFeatures(sp.Dark, sp.Media),
		})
		darkClassMissing := false
		if opts.looks.needsDarkProbe(sp) {
			darkClassMissing = probeDarkClass(ctx, cl, opts.looks.cfg.DarkClass)
		}

		// The RTL variant forces dir="rtl". Every other variant keeps the direction the app itself rendered: an Arabic or
		// Hebrew locale page arrives with dir="rtl", and forcing "ltr" on it would break its layout and report the damage.
		toggleJS := variantToggleJS(sp.Dark, sp.RTL)
		_, _ = call("Runtime.evaluate", map[string]any{"expression": toggleJS})
		endSwitch()
		if s := stalled(); s != nil {
			return out, s
		}
		endPrep := stage("modal prepare")
		modalIssue, modalState := opts.looks.prepare(ctx, cl, sp)
		endPrep()

		endRaf := stage("raf+waitms")
		// Wait 2 animation frames for CSS theme/viewport repaint
		_, _ = call("Runtime.evaluate", map[string]any{
			"expression":   `new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)))`,
			"awaitPromise": true,
		})
		if sp.WaitMs > 0 {
			time.Sleep(time.Duration(sp.WaitMs) * time.Millisecond)
		}

		endRaf()
		if s := stalled(); s != nil {
			return out, s
		}
		endAudit := stage("auditJS")
		evalRes, err := call("Runtime.evaluate", map[string]any{
			"expression":    auditExpression(opts),
			"returnByValue": true,
		})
		endAudit()
		if s := stalled(); s != nil {
			return out, s
		}
		if err != nil {
			out[i] = indexedResult{idx: it.idx, res: ShotResult{Spec: sp, Status: "FAIL", Issues: []string{"audit error: " + err.Error()}}}
			continue
		}
		var evalWrap struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		_ = json.Unmarshal(evalRes, &evalWrap)
		var auditData DOMAudit
		_ = json.Unmarshal([]byte(evalWrap.Result.Value), &auditData)
		auditData = settleEmptyPage(auditData, sp.ExpectStatus, func() (DOMAudit, bool) {
			r, err := call("Runtime.evaluate", map[string]any{"expression": auditExpression(opts), "returnByValue": true})
			if err != nil {
				return DOMAudit{}, false
			}
			return decodeAudit(r)
		})

		imgPath := filepath.Join(opts.OutDir, sp.Name+".png")
		endShot := stage("screenshot")
		decoded, err := writeScreenshot(ctx, browser, cl, imgPath, opts.IgnoreSelectors)
		endShot()
		if s := stalled(); s != nil {
			return out, s
		}
		if err != nil {
			out[i] = indexedResult{idx: it.idx, res: ShotResult{Spec: sp, Status: "FAIL", Issues: []string{"screenshot error: " + err.Error()}}}
			continue
		}

		evMu.Lock()
		cErrs := append([]string(nil), consoleErrors...)
		pExcs := append([]string(nil), pageExceptions...)
		if opts.looks == nil || opts.looks.on("errors") {
			cErrs = append(cErrs, newWindowErrors(dropResizeLoops(windowErrors, resizedAt), cErrs, pExcs)...)
		}
		hFails := append([]string(nil), httpFailures...)
		nPend := append([]pendingNetIssue(nil), netPending...)
		resources := cloneResources(replayResources)
		st := serverTiming
		evMu.Unlock()

		endMisc := stage("netIssues+snapshot+cookies")
		netIssues := resolveNetworkIssues(ctx, cl, nPend)
		status, issues, nonHTML := evaluateDocument(sp, auditData, opts, false, cErrs, pExcs, hFails, nil)
		status, issues = applyTTFBWarning(status, issues, auditData.TTFBMs, opts.MaxTTFBMs)
		var snapPath string
		if opts.wantSnapshot(status) {
			endSnap := stage("mhtml snapshot")
			snapPath = saveMHTMLSnapshot(ctx, cl, opts.OutDir, sp.Name)
			endSnap()
		}
		cookiesPath := saveShotCookies(ctx, cl, opts.OutDir, sp.Name, sp.URL)
		endMisc()
		out[i] = indexedResult{
			idx: it.idx,
			res: ShotResult{
				Spec:           sp,
				Status:         status,
				Issues:         issues,
				ConsoleErrors:  cErrs,
				PageExceptions: pExcs,
				HTTPFailures:   hFails,
				NetworkIssues:  netIssues,
				ServerTiming:   st,
				Audit:          auditData,
				DurationMs:     time.Since(varStarted).Milliseconds(),
				ImagePath:      imgPath,
				SnapshotPath:   snapPath,
				CookiesPath:    cookiesPath,
				img:            decoded,
			},
		}
		out[i].res.modalOpened = modalState == "open"
		out[i].res.modalNone = modalState == "none"
		if nonHTML {
			// Nothing to look at in a JSON or manifest response; the screenshot stays, the page checks do not run.
			continue
		}
		if i == 0 {
			probeOK = true
		}
		if modalIssue != "" {
			out[i].res.Status = "FAIL"
			out[i].res.Issues = append(out[i].res.Issues, modalIssue)
		} else if modalState == "none" {
			// The app dismissed the action without a modal: nothing to inspect.
		} else if opts.looks != nil {
			endLooks := stage("looks total")
			opts.looks.runLooks(ctx, cl, sp, darkClassMissing, &out[i].res)
			endLooks()
		}
		checkInputs(ctx, browser, cl, opts, &out[i].res, resources)
	}
	// The probe changes the page, so it runs once the other variants of this load are done. It looks at the first
	// variant's state, which is put back first.
	if probeOK && opts.probeWanted(first) && stalled() == nil {
		if len(grp.items) > 1 {
			_, _ = call("Emulation.setDeviceMetricsOverride", map[string]any{"width": first.Width, "height": first.Height, "deviceScaleFactor": 1, "mobile": first.Mobile})
			_, _ = call("Emulation.setEmulatedMedia", map[string]any{"features": emulatedFeatures(first.Dark, first.Media)})
			_, _ = call("Runtime.evaluate", map[string]any{"expression": variantToggleJS(first.Dark, first.RTL)})
			time.Sleep(150 * time.Millisecond)
		}
		runProbe(ctx, cl, opts, &out[0].res, probeHooks{
			exceptions: func() []string {
				evMu.Lock()
				defer evMu.Unlock()
				return append([]string(nil), pageExceptions...)
			},
			writes: func() []string {
				evMu.Lock()
				defer evMu.Unlock()
				return append([]string(nil), writeRequests...)
			},
			pendingWrites: func() int {
				evMu.Lock()
				defer evMu.Unlock()
				return len(writePending)
			},
		})
	}
	healthy = true
	return out, nil
}

// pageLooksEmpty is the condition evaluateAudit reports as an empty page.
func pageLooksEmpty(a DOMAudit) bool {
	return a.TextLength < 20 && a.VisibleCanvas == 0 && a.VisibleElements < 20
}

func decodeAudit(raw json.RawMessage) (DOMAudit, bool) {
	var w struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	var a DOMAudit
	if json.Unmarshal(raw, &w) != nil || json.Unmarshal([]byte(w.Result.Value), &a) != nil {
		return DOMAudit{}, false
	}
	return a, true
}

// emptyPageWait and emptyPageStep bound how long a page that still looks empty gets to render before it is called empty.
const (
	emptyPageWait = 2500 * time.Millisecond
	emptyPageStep = 250 * time.Millisecond
)

// settleEmptyPage gives a page that looks empty a short while to draw. It re-runs the in-page audit every step and
// returns the first result that has more text or visible elements; a page that is not empty returns at once.
func settleEmptyPage(first DOMAudit, expectStatus int, rerun func() (DOMAudit, bool)) DOMAudit {
	if !pageLooksEmpty(first) || expectStatus >= 400 {
		return first
	}
	deadline := time.Now().Add(emptyPageWait)
	for time.Now().Before(deadline) {
		time.Sleep(emptyPageStep)
		next, ok := rerun()
		if !ok {
			continue
		}
		if next.TextLength > first.TextLength || next.VisibleCanvas > first.VisibleCanvas || next.VisibleElements > first.VisibleElements {
			return next
		}
	}
	return first
}

type indexedResult struct {
	idx int
	res ShotResult
}

func evaluateAudit(spec ShotSpec, audit DOMAudit, cErrs, pExcs, hFails, stepFailures []string) (string, []string) {
	status := "PASS"
	var issues []string
	if len(stepFailures) > 0 {
		status = "FAIL"
		issues = append(issues, stepFailures...)
	}
	if len(pExcs) > 0 {
		status = "FAIL"
		issues = append(issues, fmt.Sprintf("%d uncaught JS exception(s)", len(pExcs)))
	}
	expectedDenial := spec.ExpectStatus >= 400 && audit.NavigationStatus == spec.ExpectStatus
	if spec.ExpectStatus != 0 && audit.NavigationStatus != spec.ExpectStatus {
		status = "FAIL"
		issues = append(issues, fmt.Sprintf("expected HTTP %d for document, got %d", spec.ExpectStatus, audit.NavigationStatus))
	}
	failures := len(hFails)
	if expectedDenial {
		document := strings.SplitN(spec.URL, "#", 2)[0]
		for _, msg := range hFails {
			if msg == fmt.Sprintf("%d %s", spec.ExpectStatus, document) {
				failures--
				break
			}
		}
	}
	if failures > 0 {
		status = "FAIL"
		issues = append(issues, fmt.Sprintf("%d unexpected HTTP >=400 response(s)", failures))
	}
	if audit.TextLength < 20 && audit.VisibleCanvas == 0 && audit.VisibleElements < 20 && !expectedDenial {
		status = "FAIL"
		issues = append(issues, "page appears empty (text_length < 20)")
	}
	if spec.ExpectComponent != "" && audit.InertiaComponent != "" && audit.InertiaComponent != spec.ExpectComponent {
		status = "FAIL"
		issues = append(issues, fmt.Sprintf("expected Inertia component %q, got %q", spec.ExpectComponent, audit.InertiaComponent))
	}
	if len(spec.ExpectColumns) > 0 && len(audit.InertiaColumns) > 0 {
		if missing := missingStrings(spec.ExpectColumns, audit.InertiaColumns); len(missing) > 0 {
			if status == "PASS" {
				status = "WARN"
			}
			issues = append(issues, fmt.Sprintf("missing expected columns: %s", strings.Join(missing, ", ")))
		}
	}
	if len(spec.ExpectFields) > 0 && len(audit.InertiaFields) > 0 {
		if missing := missingStrings(spec.ExpectFields, audit.InertiaFields); len(missing) > 0 {
			if status == "PASS" {
				status = "WARN"
			}
			issues = append(issues, fmt.Sprintf("missing expected fields: %s", strings.Join(missing, ", ")))
		}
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
		issues = append(issues, overflowMessage(audit.ScrollWidth, audit.ClientWidth, audit.OverflowCulprits))
	}
	if audit.BrokenImages > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		msg := fmt.Sprintf("%d broken image(s)", audit.BrokenImages)
		if len(audit.BrokenImageURLs) > 0 {
			// The address usually names the cause (a wrong host or port in APP_URL, a missing storage link).
			msg += ", e.g. " + audit.BrokenImageURLs[0]
		}
		issues = append(issues, msg)
	}
	if audit.ClippedElements > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("%d clipped interactive element(s)", audit.ClippedElements))
	}
	if audit.DarkWhiteLeaks > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, "white background leak detected in dark mode")
	}
	if audit.StuckLoading {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, "loading indicator text still visible on screen")
	}
	if audit.A11yMissingAlt > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("a11y: %d image(s) missing alt attribute", audit.A11yMissingAlt))
	}
	if len(audit.UntranslatedKeys) > 0 {
		if status == "PASS" {
			status = "WARN"
		}
		issues = append(issues, fmt.Sprintf("untranslated keys: %s", strings.Join(audit.UntranslatedKeys, ", ")))
	}
	return status, issues
}

type hashCache struct {
	AssetsHash string `json:"assets_hash"`
	// Older caches used "routes" and included hashes for failed and untested pages.
	VerifiedRoutes map[string]string `json:"verified_routes"`
}

func filterAffectedRoutes(m *manifest.Manifest, cachePath string) ([]manifest.Route, func([]ShotResult) error) {
	var prev hashCache
	if raw, err := os.ReadFile(cachePath); err == nil {
		_ = json.Unmarshal(raw, &prev)
	}
	next := hashCache{AssetsHash: m.AssetsHash, VerifiedRoutes: make(map[string]string)}
	hashes := make(map[string]string, len(m.Routes))
	var affected []manifest.Route
	for _, r := range m.Routes {
		hashes[r.Name] = r.Hash
		if r.Hash != "" && m.AssetsHash == prev.AssetsHash && prev.VerifiedRoutes[r.Name] == r.Hash {
			next.VerifiedRoutes[r.Name] = r.Hash
		} else {
			affected = append(affected, r)
		}
	}

	save := func(shots []ShotResult) error {
		// A route is verified only if every captured variant and persona passed or warned.
		failed := make(map[string]bool)
		for _, shot := range shots {
			name := shot.Spec.RouteName
			failed[name] = failed[name] || (shot.Status != "PASS" && shot.Status != "WARN")
			for _, step := range shot.Steps {
				if step.Skipped != "" {
					failed[name] = true
					break
				}
			}
			if shot.Inputs != nil {
				for _, c := range shot.Inputs.Checks {
					if c.Status == "WARN" {
						failed[name] = true
						break
					}
				}
			}
		}
		for name, hasFailure := range failed {
			if !hasFailure && hashes[name] != "" {
				next.VerifiedRoutes[name] = hashes[name]
			}
		}
		f, err := os.CreateTemp(filepath.Dir(cachePath), ".manifest-hashes-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if err := json.NewEncoder(f).Encode(next); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return os.Rename(f.Name(), cachePath)
	}
	return affected, save
}

// tryInertiaNavigate attempts an in-page Inertia SPA link click for targetURL to avoid full HTML/JS reload.
// Returns true if an Inertia link was clicked and the URL changed.
func tryInertiaNavigate(ctx context.Context, cl *cdp.Client, targetURL string) bool {
	u, err := url.Parse(targetURL)
	if err != nil {
		return false
	}
	path := u.Path
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	expr := fmt.Sprintf(`(() => {
		const app = document.getElementById('app');
		if (!app || !app.dataset || !app.dataset.page) return false;
		const want = %s;
		const links = Array.from(document.querySelectorAll('a[href]'));
		for (const a of links) {
			const h = a.getAttribute('href') || '';
			if (h === want || h === window.location.origin + want) {
				a.click();
				return true;
			}
		}
		return false;
	})()`, jsStr(path))
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	})
	if err != nil {
		return false
	}
	var wrap struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &wrap)
	return wrap.Result.Value
}

func saveMHTMLSnapshot(ctx context.Context, cl *cdp.Client, outDir, name string) string {
	snapCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, err := cl.Call(snapCtx, "Page.captureSnapshot", map[string]any{"format": "mhtml"})
	if err != nil {
		return ""
	}
	var wrap struct {
		Data string `json:"data"`
	}
	if json.Unmarshal(raw, &wrap) != nil || wrap.Data == "" {
		return ""
	}
	p := filepath.Join(outDir, name+".mhtml")
	if err := os.WriteFile(p, []byte(wrap.Data), 0o644); err != nil {
		return ""
	}
	return p
}

func saveShotCookies(ctx context.Context, cl *cdp.Client, outDir, name, pageURL string) string {
	ckCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := cl.Call(ckCtx, "Network.getCookies", map[string]any{"urls": []string{pageURL}})
	if err != nil {
		return ""
	}
	var wrap struct {
		Cookies []cachedCookie `json:"cookies"`
	}
	if json.Unmarshal(raw, &wrap) != nil || len(wrap.Cookies) == 0 {
		return ""
	}
	b, err := json.Marshal(wrap.Cookies)
	if err != nil {
		return ""
	}
	p := filepath.Join(outDir, name+".cookies.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return ""
	}
	return p
}

func detectProjectMeta() (project, branch, commit string) {
	if wd, err := os.Getwd(); err == nil {
		project = filepath.Base(wd)
	}
	if out, err := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		commit = strings.TrimSpace(string(out))
	}
	return project, branch, commit
}

// dropResizeLoops removes "ResizeObserver loop" window errors recorded from index from on (after Loupe resized the page in
// place). from < 0 keeps everything.
func dropResizeLoops(errs []string, from int) []string {
	if from < 0 || from >= len(errs) {
		return errs
	}
	out := append([]string(nil), errs[:from]...)
	for _, e := range errs[from:] {
		if !strings.Contains(e, "ResizeObserver loop") {
			out = append(out, e)
		}
	}
	return out
}
