package audit

import (
	"context"
	"strings"
	"sync"

	"github.com/qalainau/loupe/internal/cdp"
)

// pooledPage is a tab a worker keeps between URL groups of the same browser context. A tab that navigates straight to the next
// page keeps its renderer process (warm scripts and styles), so the next load is much cheaper than a new tab.
type pooledPage struct {
	tab     cdp.Target
	cl      *cdp.Client
	ctxID   string
	docURL  string   // document URL (without fragment) the tab loaded last
	scripts []string // identifiers of the init scripts registered for the last group
}

func (p *pooledPage) close(browser *cdp.Browser) {
	p.cl.Close()
	browser.CloseTab(p.tab.ID)
}

// pageSlot hands a worker's tab to captureGroupOn and takes it back: page is the tab to reuse on the way in and the tab
// to keep on the way out (nil when it was closed). keep is false for the one-tab-per-group mode.
type pageSlot struct {
	page *pooledPage
	keep bool
}

// docKey is the URL without its fragment. A navigation that only changes the fragment (or not at all) does not load a new
// document, so such a group cannot reuse the tab.
func docKey(u string) string { return strings.SplitN(u, "#", 2)[0] }

// canReusePages reports whether groups may share tabs. Read-only guards and automatic input checks intercept requests per tab,
// so they keep one fresh tab per group.
func canReusePages(opts Options) bool { return !opts.ReadOnly && !opts.AutoInputs }

// resetPage returns a kept tab to the state of a new one before the next group: no init scripts of the last group, no emulated
// media, no touch or locale override, no extra headers, no session storage of the last page, and none of the last page's events.
func resetPage(ctx context.Context, cl *cdp.Client, page *pooledPage) {
	// Session storage belongs to the tab (a new tab starts without it). Clearing it through the page only touches this tab;
	// Storage.clearDataForOrigin would also clear the other workers' tabs of the same context.
	_, _ = cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "try { sessionStorage.clear() } catch (e) {}"})
	for _, id := range page.scripts {
		_, _ = cl.Call(ctx, "Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": id})
	}
	page.scripts = nil
	_, _ = cl.Call(ctx, "Emulation.setEmulatedMedia", map[string]any{"media": "", "features": []map[string]string{}})
	_, _ = cl.Call(ctx, "Network.setExtraHTTPHeaders", map[string]any{"headers": map[string]string{}})
	// Touch and locale belong to the last group; the next one sets its own before it navigates.
	clearTabEmulation(ctx, cl)
	for {
		select {
		case <-cl.Events:
		default:
			return
		}
	}
}

// runGroupsReusingPages runs the groups on `workers` workers. Every worker keeps one tab and takes the groups of its browser
// context in order, skipping a group whose document it just loaded; when its context has none left it moves to the context
// with the most groups left. Results are stored by shot index, so the order groups run in does not matter.
func runGroupsReusingPages(ctx context.Context, browser *cdp.Browser, groups []shotGroup, opts Options, workers int, store func(indexedResult), skip func(shotGroup)) {
	buckets := map[string][]shotGroup{}
	var keys []string
	for _, g := range groups {
		if _, ok := buckets[g.browserContextID]; !ok {
			keys = append(keys, g.browserContextID)
		}
		buckets[g.browserContextID] = append(buckets[g.browserContextID], g)
	}
	var mu sync.Mutex
	take := func(key, avoid string) shotGroup {
		q := buckets[key]
		at := 0
		for i, g := range q {
			if docKey(g.url) != avoid {
				at = i
				break
			}
		}
		g := q[at]
		buckets[key] = append(q[:at:at], q[at+1:]...)
		return g
	}
	next := func(lastCtx, lastDoc string, has bool) (shotGroup, bool) {
		mu.Lock()
		defer mu.Unlock()
		if has && len(buckets[lastCtx]) > 0 {
			return take(lastCtx, lastDoc), true
		}
		best, most := "", 0
		for _, k := range keys {
			if len(buckets[k]) > most {
				best, most = k, len(buckets[k])
			}
		}
		if most == 0 {
			return shotGroup{}, false
		}
		return take(best, ""), true
	}
	if workers > len(groups) {
		workers = len(groups)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slot := &pageSlot{keep: true}
			defer func() {
				if slot.page != nil {
					slot.page.close(browser)
				}
			}()
			var lastCtx, lastDoc string
			has := false
			for {
				g, ok := next(lastCtx, lastDoc, has)
				if !ok {
					return
				}
				lastCtx, lastDoc, has = g.browserContextID, docKey(g.url), true
				if ctx.Err() != nil {
					skip(g)
					continue
				}
				for _, r := range captureGroupOn(ctx, browser, g, opts, slot) {
					store(r)
				}
			}
		}()
	}
	wg.Wait()
}
