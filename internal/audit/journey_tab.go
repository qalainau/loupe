package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

type journeyTab struct {
	originLocation, linkLocation string
	cl                           *cdp.Client
	network                      *networkInterceptor
	inflight                     func() int
	snap                         func(string) (string, error)
	checkpoint                   actionCheckpoint
	observations                 *outputObservations
	cleanup                      *manifest.Step
	scroll                       map[string][2]float64
	edited                       string
	recordValues                 map[string]map[string]string
	originalValues               map[string]string
}

func newJourneyTab(cl *cdp.Client, n *networkInterceptor, inflight func() int, snap func(string) (string, error)) *journeyTab {
	return &journeyTab{originalValues: map[string]string{}, cl: cl, network: n, inflight: inflight, snap: snap, observations: &outputObservations{outputs: map[string]outputSample{}, edited: map[string]bool{}}, scroll: map[string][2]float64{}}
}

type journeyTabs struct {
	browser  *cdp.Browser
	opts     Options
	spec     ShotSpec
	headers  map[string]string
	releases []func()
}

func (j *journeyTabs) close() {
	for i := len(j.releases) - 1; i >= 0; i-- {
		j.releases[i]()
	}
}
func (j *journeyTabs) open(ctx context.Context, st manifest.Step) (*journeyTab, error) {
	base, err := url.Parse(j.spec.URL)
	if err != nil {
		return nil, err
	}
	dest, err := base.Parse(st.Value)
	if err != nil || dest.User != nil || dest.Host != base.Host || dest.Scheme != base.Scheme {
		return nil, fmt.Errorf("open_tab needs a same-origin URL")
	}
	id := j.spec.BrowserContextID
	headers := j.headers
	var cookies []CookieSpec
	if st.Identity != "" {
		p, ok := j.opts.Peers[st.Identity]
		if !ok {
			return nil, fmt.Errorf("unknown peer identity %q", st.Identity)
		}
		id, err = j.browser.CreateContext(ctx)
		if err != nil {
			return nil, err
		}
		j.releases = append(j.releases, func() { j.browser.DisposeContext(context.Background(), id) })
		headers, cookies = p.Headers, p.Cookies
		if !p.Anonymous && (p.Email != "" || p.Password != "") {
			login := p.LoginURL
			if login == "" {
				login = j.opts.BaseURL + "/login"
			}
			u, e := base.Parse(login)
			if e != nil {
				return nil, e
			}
			if err := performFormLoginInContext(ctx, j.browser, id, u.String(), p.Email, p.Password, headers, cookies, false, j.opts.BaseURL, p.Name); err != nil {
				return nil, err
			}
		}
	}
	target, err := j.browser.NewTabInContext(id)
	if err != nil {
		return nil, err
	}
	j.releases = append(j.releases, func() { j.browser.CloseTab(target.ID) })
	cl, err := cdp.DialPage(target.WebSocketDebuggerURL)
	if err != nil {
		return nil, err
	}
	j.releases = append(j.releases, func() { cl.Close() })
	for _, domain := range []string{"Page", "Runtime", "Network"} {
		if _, err = cl.Call(ctx, domain+".enable", nil); err != nil {
			return nil, err
		}
	}
	if _, err = cl.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": j.spec.Width, "height": j.spec.Height, "mobile": j.spec.Mobile, "deviceScaleFactor": 1}); err != nil {
		return nil, err
	}
	scheme := "light"
	if j.spec.Dark {
		scheme = "dark"
	}
	if _, err = cl.Call(ctx, "Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": scheme}}}); err != nil {
		return nil, err
	}
	headers = prepareTabEmulation(ctx, cl, j.spec, headers)
	applyHeadersAndCookies(ctx, cl, dest.String(), headers, cookies)
	n := &networkInterceptor{}
	var count atomic.Int64
	evctx, cancel := context.WithCancel(ctx)
	j.releases = append(j.releases, cancel)
	go func() {
		active := map[string]bool{}
		for {
			select {
			case <-evctx.Done():
				return
			case ev, ok := <-cl.Events:
				if !ok {
					return
				}
				if ev.Method == "Fetch.requestPaused" {
					n.handlePaused(evctx, cl, ev.Params)
					continue
				}
				var e struct {
					RequestID, Type, ErrorText string
					Canceled                   bool
					Request                    struct{ Method, URL string }
				}
				if json.Unmarshal(ev.Params, &e) != nil || e.RequestID == "" {
					continue
				}
				switch ev.Method {
				case "Network.requestWillBeSent":
					n.noteRequest(e.Request.Method, e.Request.URL)
					if e.Type != "WebSocket" && e.Type != "EventSource" {
						active[e.RequestID] = true
					}
				case "Network.loadingFinished", "Network.loadingFailed":
					delete(active, e.RequestID)
					if e.Canceled {
						e.ErrorText = "canceled"
					}
					n.finished(e.RequestID, e.ErrorText)
				}
				count.Store(int64(len(active)))
			}
		}
	}()
	if j.opts.ReadOnly {
		if err = n.enableReadOnly(ctx, cl); err != nil {
			return nil, err
		}
	}
	if err = navigate(ctx, cl, dest.String()); err != nil {
		return nil, err
	}
	waitStable(ctx, cl, 70, 2500)
	waitNetworkIdle(ctx, func() int { return int(count.Load()) }, 80, 2500)
	return newJourneyTab(cl, n, func() int { return int(count.Load()) }, func(name string) (string, error) {
		path := filepath.Join(j.opts.OutDir, j.spec.Name+"-peer-"+name+".png")
		_, e := writeScreenshot(ctx, j.browser, cl, path, j.opts.IgnoreSelectors)
		return path, e
	}), nil
}

func (t *journeyTab) scrollStep(ctx context.Context, st manifest.Step) error {
	var xy [2]float64
	err := readJS(ctx, t.cl, fmt.Sprintf(`(()=>{const s=%s,e=s?document.querySelector(s):document.scrollingElement;if(!e)throw Error('scroll target missing');return [e.scrollLeft,e.scrollTop]})()`, jsStr(st.Selector)), &xy)
	if err != nil {
		return err
	}
	if st.Action == "remember_scroll" {
		t.scroll[st.Selector] = xy
		return nil
	}
	before, ok := t.scroll[st.Selector]
	if !ok {
		return fmt.Errorf("missing remember_scroll")
	}
	if math.Abs(before[0]-xy[0]) > 2 || math.Abs(before[1]-xy[1]) > 2 {
		return fmt.Errorf("scroll position changed: expected %v, got %v", before, xy)
	}
	return nil
}

type historyList struct {
	CurrentIndex int
	Entries      []struct{ ID int }
}

func historyStep(ctx context.Context, cl *cdp.Client, action string) error {
	if action == "reload_page" {
		var origin float64
		if err := readJS(ctx, cl, "performance.timeOrigin", &origin); err != nil {
			return err
		}
		if _, err := cl.Call(ctx, "Page.reload", nil); err != nil {
			return err
		}
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
			var done bool
			if readJS(ctx, cl, fmt.Sprintf("document.readyState==='complete' && performance.timeOrigin!==%.17g", origin), &done) == nil && done {
				return nil
			}
			if err := observeFor(ctx, 25*time.Millisecond); err != nil {
				return err
			}
		}
		return fmt.Errorf("reload did not replace the document")
	}
	get := func() (historyList, error) {
		var h historyList
		raw, e := cl.Call(ctx, "Page.getNavigationHistory", nil)
		if e == nil {
			e = json.Unmarshal(raw, &h)
		}
		return h, e
	}
	h, err := get()
	if err != nil {
		return err
	}
	i := h.CurrentIndex - 1
	if action == "history_forward" {
		i = h.CurrentIndex + 1
	}
	if i < 0 || i >= len(h.Entries) {
		return fmt.Errorf("no entry for %s", action)
	}
	want := h.Entries[i].ID
	if _, err = cl.Call(ctx, "Page.navigateToHistoryEntry", map[string]int{"entryId": want}); err != nil {
		return err
	}
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		v, e := get()
		if e != nil {
			return e
		}
		if v.CurrentIndex >= 0 && v.CurrentIndex < len(v.Entries) && v.Entries[v.CurrentIndex].ID == want {
			return nil
		}
		if err = observeFor(ctx, 25*time.Millisecond); err != nil {
			return err
		}
	}
	return fmt.Errorf("browser did not reach requested history entry")
}
