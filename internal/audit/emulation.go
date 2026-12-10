package audit

import (
	"context"
	"encoding/json"
	"mime"
	"net/url"
	"strings"

	"github.com/qalainau/loupe/internal/cdp"
)

// defaultLocale is the browser locale of a shot that has no looks locale. Without it Chrome follows the operating system, so the
// same page would render dates and Intl output differently on a Japanese and an English machine.
const defaultLocale = "en-US"

// touchOn reports whether the shot runs as a touch device: every mobile shot does, and a viewport can ask for touch alone.
func (s ShotSpec) touchOn() bool { return s.Touch || s.Mobile }

// localeOf is the BCP 47 tag the shot's tab uses: its looks locale (pt_BR becomes pt-BR) or defaultLocale.
func (s ShotSpec) localeOf() string {
	if s.Lang == "" {
		return defaultLocale
	}
	return strings.ReplaceAll(s.Lang, "_", "-")
}

// withAcceptLanguage returns headers plus an Accept-Language for locale. A header the user set (any case) wins.
func withAcceptLanguage(headers map[string]string, locale string) map[string]string {
	out := make(map[string]string, len(headers)+1)
	for k, v := range headers {
		if strings.EqualFold(k, "Accept-Language") {
			return headers
		}
		out[k] = v
	}
	out["Accept-Language"] = locale
	return out
}

// applyTouch switches touch emulation on or off. It only affects documents loaded afterwards, so call it before navigating.
func applyTouch(ctx context.Context, cl *cdp.Client, on bool) {
	params := map[string]any{"enabled": on}
	if on {
		params["maxTouchPoints"] = 5
	}
	_, _ = cl.Call(ctx, "Emulation.setTouchEmulationEnabled", params)
}

// applyLocale sets the tab's locale for Intl, form controls and the Accept-Language header. Emulation.setLocaleOverride alone
// leaves navigator.language on the OS language, so the user-agent override carries the language list too. Chrome refuses a
// second locale override with a different value, so a kept tab clears it first (an empty locale); resetPage does that.
func applyLocale(ctx context.Context, cl *cdp.Client, locale, acceptLanguage string) {
	_, _ = cl.Call(ctx, "Emulation.setLocaleOverride", map[string]any{"locale": locale})
	ua := ""
	if locale != "" {
		// The override replaces the user agent, so hand back the one the tab already has.
		if raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "navigator.userAgent", "returnByValue": true}); err == nil {
			var r struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			if json.Unmarshal(raw, &r) == nil {
				ua = r.Result.Value
			}
		}
		if ua == "" {
			return
		}
	}
	_, _ = cl.Call(ctx, "Emulation.setUserAgentOverride", map[string]any{"userAgent": ua, "acceptLanguage": acceptLanguage})
}

// clearTabEmulation undoes applyTouch and applyLocale on a tab that is about to be reused.
func clearTabEmulation(ctx context.Context, cl *cdp.Client) {
	applyTouch(ctx, cl, false)
	applyLocale(ctx, cl, "", "")
}

// prepareTabEmulation applies the touch and locale of spec to a fresh or reset tab and returns headers with Accept-Language.
func prepareTabEmulation(ctx context.Context, cl *cdp.Client, spec ShotSpec, headers map[string]string) map[string]string {
	applyTouch(ctx, cl, spec.touchOn())
	headers = withAcceptLanguage(headers, spec.localeOf())
	// The user-agent override sends its own Accept-Language and beats the extra headers, so it carries the winning value.
	accept := ""
	for k, v := range headers {
		if strings.EqualFold(k, "Accept-Language") {
			accept = v
		}
	}
	applyLocale(ctx, cl, spec.localeOf(), accept)
	return headers
}

// isHTMLContentType reports whether a document's content type is a page worth inspecting. An empty value (the audit script did
// not run) counts as HTML so nothing is skipped by accident.
func isHTMLContentType(ct string) bool {
	if ct == "" {
		return true
	}
	if m, _, err := mime.ParseMediaType(ct); err == nil {
		ct = m
	}
	ct = strings.ToLower(strings.TrimSpace(ct))
	return ct == "text/html" || ct == "application/xhtml+xml"
}

// loginPaths lists the paths the run treats as login pages: the configured login URL and each persona's.
func (o Options) loginPaths() []string {
	var out []string
	add := func(u string) {
		if p := urlPath(u); p != "" {
			out = append(out, p)
		}
	}
	add(o.LoginURL)
	for _, p := range o.Personas {
		add(p.LoginURL)
	}
	for _, p := range o.Peers {
		add(p.LoginURL)
	}
	return out
}

func urlPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimRight(u.Path, "/")
}

// isLoginPath reports whether path is a login page: a configured login path or one whose last segment is login, signin or sign-in.
func isLoginPath(path string, loginPaths []string) bool {
	path = strings.TrimRight(path, "/")
	for _, lp := range loginPaths {
		if path == lp {
			return true
		}
	}
	last := strings.ToLower(path[strings.LastIndex(path, "/")+1:])
	return last == "login" || last == "signin" || last == "sign-in"
}

// loginRedirectIssue returns the failure message when a page that was not a login page ended up on one, and "" otherwise.
// A shot that asks for a redirect or denial (expect_status 301/302/303/307/308/401/403) is not failed.
func loginRedirectIssue(requested, final string, expectStatus int, loginPaths []string) string {
	switch expectStatus {
	case 301, 302, 303, 307, 308, 401, 403:
		return ""
	}
	if final == "" {
		return ""
	}
	reqPath, finalPath := urlPath(requested), urlPath(final)
	if reqPath == finalPath || isLoginPath(reqPath, loginPaths) || !isLoginPath(finalPath, loginPaths) {
		return ""
	}
	return "redirected to the login page (" + finalPath + ")"
}

// evaluateDocument is evaluateAudit plus the checks that depend on what the main document is. A response that is not HTML
// (JSON, a manifest, an image) has no page to inspect, so only its HTTP contract is checked. A redirect to the login page fails
// the shot. skipLogin is true for shots whose steps may legitimately navigate to the login page.
func evaluateDocument(spec ShotSpec, audit DOMAudit, opts Options, skipLogin bool, cErrs, pExcs, hFails, stepFailures []string) (status string, issues []string, nonHTML bool) {
	if !isHTMLContentType(audit.ContentType) {
		plain := DOMAudit{NavigationStatus: audit.NavigationStatus, TextLength: 20}
		status, issues = evaluateAudit(spec, plain, nil, pExcs, hFails, stepFailures)
		return status, issues, true
	}
	status, issues = evaluateAudit(spec, audit, cErrs, pExcs, hFails, stepFailures)
	if !skipLogin {
		if msg := loginRedirectIssue(spec.URL, audit.FinalURL, spec.ExpectStatus, opts.loginPaths()); msg != "" {
			status = "FAIL"
			issues = append(issues, msg)
		}
	}
	return status, issues, false
}
