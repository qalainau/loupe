package audit

import (
	"context"
	_ "embed"
	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
	"strings"
	"time"
)

//go:embed discover_form.js
var discoverFormJS string

// DiscoverForm extracts controls and relationships from the rendered DOM without editing.
func DiscoverForm(ctx context.Context, url string, opts Options, budget, depth int) (manifest.Route, error) {
	var r manifest.Route
	b, err := cdp.Launch(ctx, "")
	if err != nil {
		return r, err
	}
	defer b.Close()
	if opts.Email != "" && opts.Password != "" {
		login := opts.LoginURL
		if login == "" {
			login = strings.TrimRight(opts.BaseURL, "/") + "/login"
		}
		if err := performFormLoginInContext(ctx, b, "", login, opts.Email, opts.Password, opts.Headers, opts.Cookies, false, opts.BaseURL, ""); err != nil {
			return r, err
		}
	}
	tab, err := b.NewTab()
	if err != nil {
		return r, err
	}
	cl, err := cdp.Dial(tab.WebSocketDebuggerURL)
	if err != nil {
		return r, err
	}
	defer cl.Close()
	if _, err = cl.Call(ctx, "Page.enable", nil); err != nil {
		return r, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	snapshot := recordResponses(ctx, cl)
	if _, err = cl.Call(ctx, "Network.enable", nil); err != nil {
		return r, err
	}
	if _, err = cl.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": 1440, "height": 900, "deviceScaleFactor": 1, "mobile": false}); err != nil {
		return r, err
	}
	applyHeadersAndCookies(ctx, cl, url, opts.Headers, opts.Cookies)
	if err = navigate(ctx, cl, url); err != nil {
		return r, err
	}
	if err = evalStepPromiseJS(ctx, cl, `new Promise(resolve=>document.readyState==="complete"?resolve(""):window.addEventListener("load",()=>resolve(""),{once:true}))`); err != nil {
		return r, err
	}
	waitStable(ctx, cl, 200, 2500)
	err = readJS(ctx, cl, discoverFormJS, &r)
	if err == nil && r.Form != nil {
		probe, cancel := context.WithTimeout(ctx, 180*time.Second)
		defer cancel()
		err = discoverTransitions(probe, b, cl, &r, snapshot(), budget, depth)
	}
	return r, err
}
