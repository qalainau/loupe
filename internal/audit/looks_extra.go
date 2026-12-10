package audit

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

//go:embed third_party/axe-core/axe.min.js
var axeJS string

//go:embed looks_contrast.js
var looksContrastJS string

//go:embed looks_a11y.js
var looksA11yJS string

//go:embed looks_animate.js
var looksAnimateJS string

// evalValue evaluates a JS expression and decodes its value into out. A JS exception comes back as an error.
func evalValue(ctx context.Context, cl *cdp.Client, expression string, await bool, timeout time.Duration, out any) error {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := cl.Call(callCtx, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true, "awaitPromise": await})
	if err != nil {
		return err
	}
	var wrap struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return err
	}
	if wrap.ExceptionDetails != nil {
		msg := wrap.ExceptionDetails.Exception.Description
		if msg == "" {
			msg = wrap.ExceptionDetails.Text
		}
		return fmt.Errorf("%s", msg)
	}
	if out == nil || len(wrap.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(wrap.Result.Value, out)
}

// ---- variants ----------------------------------------------------------------------------------------------------

// variantName is the name of a shot's variant: the viewport name, else dark / narrow / desktop.
func variantName(spec ShotSpec) string {
	switch {
	case spec.Variant != "":
		return spec.Variant
	case spec.Dark:
		return "dark"
	case spec.Mobile || spec.Width <= narrowWidth:
		return "narrow"
	}
	return "desktop"
}

// ---- document readiness ------------------------------------------------------------------------------------------

// waitReady waits until the shot's document is complete on an http(s) page (not about:blank, not an error page). It
// returns "" when ready, else a description of what was there. Inspecting before that finds the previous document's
// state (an empty <html lang>), which is a timing problem and not a finding.
func waitReady(ctx context.Context, cl *cdp.Client, spec ShotSpec) string {
	deadline := time.Now().Add(5*time.Second + time.Duration(spec.WaitMs)*time.Millisecond)
	state := "no document"
	for {
		var doc struct {
			State string `json:"state"`
			Href  string `json:"href"`
			Root  bool   `json:"root"`
		}
		if err := evalValue(ctx, cl, `({ state: document.readyState, href: location.href, root: !!document.documentElement && !!document.body })`, false, 5*time.Second, &doc); err == nil {
			if doc.State == "complete" && doc.Root && (strings.HasPrefix(doc.Href, "http://") || strings.HasPrefix(doc.Href, "https://")) {
				return ""
			}
			state = fmt.Sprintf("readyState %s at %s", doc.State, truncate(doc.Href, 80))
		} else if ctx.Err() != nil {
			return "capture was interrupted"
		}
		if time.Now().After(deadline) {
			return state
		}
		select {
		case <-ctx.Done():
			return "capture was interrupted"
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ---- contrast ----------------------------------------------------------------------------------------------------

const contrastDefaultMin = 3.0

func (p *looksPlan) contrastMin() float64 {
	if c := p.cfg.Contrast; c != nil && c.Min > 0 {
		return c.Min
	}
	return contrastDefaultMin
}

// contrastApplies says whether axe runs on a shot: the dark, narrow and desktop variants in the default locale (modals:
// the dark variant only). Locale variants and variants that emulate media features are not measured.
func (p *looksPlan) contrastApplies(spec ShotSpec) bool {
	if !p.on("contrast") || spec.Lang != "" || len(spec.Media) > 0 || spec.RTL {
		return false
	}
	return spec.Modal == "" || spec.Dark
}

// recolorApplies says whether the second contrast pass (overridden CSS custom properties) runs: desktop, no modal.
func (p *looksPlan) recolorApplies(spec ShotSpec) bool {
	r := p.cfg.Contrast
	return r != nil && r.Recolor != nil && r.Recolor.Name != "" && len(r.Recolor.Vars) > 0 && spec.Modal == "" && !spec.Dark && !spec.Mobile && variantName(spec) == "desktop"
}

type contrastNode struct {
	Selector string  `json:"selector"`
	Ratio    float64 `json:"ratio"`
	Text     string  `json:"text"`
}

func (p *looksPlan) contrastPass(ctx context.Context, cl *cdp.Client, spec ShotSpec, vars map[string]string) ([]contrastNode, error) {
	params, err := json.Marshal(map[string]any{
		"scope": p.scopeFor(spec), "exclude": p.contrastExclude(), "min": p.contrastMin(), "vars": vars, "allow": p.allowFor(looksPageOf(spec)),
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Error string         `json:"error"`
		Nodes []contrastNode `json:"nodes"`
	}
	if err := evalValue(ctx, cl, "("+looksContrastJS+")("+string(params)+")", true, 60*time.Second, &out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, fmt.Errorf("%s", out.Error)
	}
	return out.Nodes, nil
}

func (p *looksPlan) contrastExclude() []string {
	if c := p.cfg.Contrast; c != nil {
		return c.Exclude
	}
	return nil
}

// runContrast injects axe-core when the scope exists on the page, runs color-contrast inside it (minus
// contrast.exclude) and records one finding per node below the minimum ratio. At the desktop variant it then repeats
// the pass with contrast.recolor applied, recorded under the variant name desktop-<name>.
func (p *looksPlan) runContrast(ctx context.Context, cl *cdp.Client, spec ShotSpec, res *ShotResult) {
	scope := p.scopeFor(spec)
	var present bool
	if err := evalValue(ctx, cl, `(() => { try { return document.querySelector(`+jsStr(scope)+`) !== null; } catch { return false; } })()`, false, 10*time.Second, &present); err != nil {
		res.Issues = append(res.Issues, "looks contrast failed: "+err.Error())
		return
	}
	name := variantName(spec)
	res.contrastRan = append(res.contrastRan, name)
	recolor := p.recolorApplies(spec)
	if recolor {
		res.contrastRan = append(res.contrastRan, name+"-"+p.cfg.Contrast.Recolor.Name)
	}
	if !present {
		return
	}
	var loaded bool
	_ = evalValue(ctx, cl, `typeof window.axe !== 'undefined'`, false, 10*time.Second, &loaded)
	if !loaded {
		endAxe := stage("axe inject")
		err := evalValue(ctx, cl, axeJS, false, 30*time.Second, nil)
		endAxe()
		if err != nil {
			res.Issues = append(res.Issues, "looks contrast failed: axe-core could not be injected: "+err.Error())
			return
		}
	}
	add := func(nodes []contrastNode, variant, kind string) {
		for _, n := range nodes {
			sample := n.Selector
			if n.Text != "" {
				sample += " " + fmt.Sprintf("%q", n.Text)
			}
			res.Looks = append(res.Looks, LooksFinding{Check: "contrast", Kind: kind, Sample: sample, Detail: fmt.Sprintf("contrast %.2f:1 < %g, %s", n.Ratio, p.contrastMin(), variant), Variant: variant})
		}
	}
	endPass := stage("contrast pass")
	nodes, err := p.contrastPass(ctx, cl, spec, nil)
	endPass()
	if err != nil {
		res.Issues = append(res.Issues, "looks contrast failed: "+err.Error())
		return
	}
	add(nodes, name, "color-contrast")
	if recolor {
		r := p.cfg.Contrast.Recolor
		nodes, err := p.contrastPass(ctx, cl, spec, r.Vars)
		if err != nil {
			res.Issues = append(res.Issues, "looks contrast (recolor "+r.Name+") failed: "+err.Error())
			return
		}
		add(nodes, name+"-"+r.Name, "color-contrast@"+r.Name)
	}
}

// ---- media-feature checks ----------------------------------------------------------------------------------------

// mediaChecks lists the checks that apply to a variant because of the media features it emulates.
func (p *looksPlan) mediaChecks(spec ShotSpec) []string {
	var out []string
	if spec.Media["prefers-reduced-motion"] == "reduce" && p.on("motion") {
		out = append(out, "motion")
	}
	if spec.Media["forced-colors"] == "active" {
		for _, c := range []string{"forced-focus", "forced-selected"} {
			if p.on(c) {
				out = append(out, c)
			}
		}
	}
	return out
}

func (p *looksPlan) runA11y(ctx context.Context, cl *cdp.Client, spec ShotSpec, checks []string) ([]LooksFinding, error) {
	for _, c := range checks {
		if strings.HasPrefix(c, "forced-") {
			// Keyboard use makes :focus-visible match.
			for _, t := range []string{"keyDown", "keyUp"} {
				_, _ = cl.Call(ctx, "Input.dispatchKeyEvent", map[string]any{"type": t, "key": "Shift", "code": "ShiftLeft", "windowsVirtualKeyCode": 16})
			}
			break
		}
	}
	params, err := json.Marshal(map[string]any{"scope": p.scopeFor(spec), "checks": checks, "allow": p.allowFor(looksPageOf(spec))})
	if err != nil {
		return nil, err
	}
	var found []LooksFinding
	if err := evalValue(ctx, cl, "("+looksA11yJS+")("+string(params)+")", false, 30*time.Second, &found); err != nil {
		return nil, err
	}
	return found, nil
}

// ---- modals ------------------------------------------------------------------------------------------------------

var modalFragment = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)

func (p *looksPlan) modalParam() string {
	if p != nil && p.cfg.Modals != nil {
		return p.cfg.Modals.Param
	}
	return ""
}

func (p *looksPlan) modalScope() string {
	if p != nil && p.cfg.Modals != nil {
		return p.cfg.Modals.Scope
	}
	return ""
}

func (p *looksPlan) modalsReady() bool {
	return p != nil && p.on("modals") && p.modalParam() != "" && p.modalScope() != ""
}

// modalLocales are the locales modal pages run in: modals.locales, else ja, zh_CN, zh_TW and de among the looks locales.
func (p *looksPlan) modalLocales() []string {
	if p.cfg.Modals != nil && p.cfg.Modals.Locales != nil {
		return p.cfg.Modals.Locales
	}
	var out []string
	for _, want := range []string{"ja", "zh_CN", "zh_TW", "de"} {
		for _, have := range p.locales {
			if have == want {
				out = append(out, want)
			}
		}
	}
	return out
}

// withQueryParam sets one query parameter on a URL and drops the fragment.
func withQueryParam(rawURL, name, value string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Set(name, value)
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String()
}

// splitModalRoutes takes the specs of routes written `path#actionName` out of the page list. They come back as base
// specs that open `path?<param>=actionName`; every other spec is returned unchanged. Without a usable modals
// configuration nothing is split when the check is off, and modal routes are dropped with a note when it is on.
func (p *looksPlan) splitModalRoutes(specs []ShotSpec) (plain, modal []ShotSpec, notes []string) {
	if p == nil || !p.on("modals") {
		return specs, nil, nil
	}
	seen := map[string]bool{}
	dropped := 0
	for _, s := range specs {
		base, fragment, ok := strings.Cut(s.URL, "#")
		if !ok || !modalFragment.MatchString(fragment) {
			plain = append(plain, s)
			continue
		}
		if !p.modalsReady() {
			dropped++
			continue
		}
		key := s.Persona + "\x00" + s.URL
		if seen[key] {
			continue
		}
		seen[key] = true
		s.URL = withQueryParam(base, p.modalParam(), fragment)
		s.Modal = fragment
		s.Steps = nil
		s.Dark, s.Mobile, s.Touch, s.RTL, s.Media = false, false, false, false, nil
		s.Width, s.Height = 1440, 900
		modal = append(modal, s)
	}
	if dropped > 0 {
		notes = append(notes, fmt.Sprintf("looks: %d modal route(s) (path#action) were skipped because looks.modals needs both param and scope", dropped))
	}
	return plain, modal, notes
}

// modalVariants makes the shots of modal pages: the dark variant (the first dark viewport without media, else 1440x900)
// and the modal locales at the locale viewport.
func (p *looksPlan) modalVariants(base []ShotSpec, views []Viewport) ([]ShotSpec, []string) {
	var out []ShotSpec
	for _, b := range base {
		d := b
		d.Dark, d.Mobile, d.Touch, d.RTL, d.Media = true, false, false, false, nil
		d.Width, d.Height, d.Variant = 1440, 900, ""
		d.Name = b.Name + "-dark"
		for _, v := range views {
			if v.Dark && len(v.Media) == 0 {
				d.Width, d.Height, d.Mobile, d.Touch, d.RTL, d.Variant = v.Width, v.Height, v.Mobile, v.touchOn(), v.RTL, v.Name
				d.Name = b.Name + "-" + v.Name
				break
			}
		}
		d.skipViewports = true
		out = append(out, d)
	}
	locales, notes := p.localeSpecsFor(base, views, p.modalLocales(), nil)
	return append(out, locales...), notes
}

func (p *looksPlan) discoverAttribute() string {
	if p.cfg.Modals != nil && p.cfg.Modals.DiscoverAttribute != "" {
		return p.cfg.Modals.DiscoverAttribute
	}
	return "data-action"
}

// discoverActions reads the action names named by modals.discover elements on the page (outside any open modal).
func (p *looksPlan) discoverActions(ctx context.Context, cl *cdp.Client) []string {
	if !p.modalsReady() || p.cfg.Modals.Discover == "" {
		return nil
	}
	expr := fmt.Sprintf(`(() => { try { return [...new Set([...document.querySelectorAll(%s)].filter((e) => !e.closest(%s)).map((e) => e.getAttribute(%s)).filter((v) => v && /^[A-Za-z0-9_.:-]+$/.test(v)))]; } catch { return []; } })()`,
		jsStr(p.cfg.Modals.Discover), jsStr(p.modalScope()), jsStr(p.discoverAttribute()))
	var names []string
	if err := evalValue(ctx, cl, expr, false, 10*time.Second, &names); err != nil {
		return nil
	}
	return names
}

// discoveredModalBases turns the actions found by modals.discover into base specs, skipping the ones already planned.
func (p *looksPlan) discoveredModalBases(shots []ShotResult, planned []ShotSpec) []ShotSpec {
	seen := map[string]bool{}
	for _, s := range planned {
		if s.Modal != "" {
			seen[s.Persona+"\x00"+looksPageOf(s)] = true
		}
	}
	var out []ShotSpec
	for _, shot := range shots {
		if shot.Status == "SKIPPED" {
			continue
		}
		for _, action := range shot.modalActions {
			page := looksPage(shot.Spec.URL) + "#" + action
			key := shot.Spec.Persona + "\x00" + page
			if seen[key] {
				continue
			}
			seen[key] = true
			name := sanitizeName(page)
			if shot.Spec.Persona != "" {
				name = shot.Spec.Persona + "-" + name
			}
			out = append(out, ShotSpec{
				RouteName: shot.Spec.RouteName, Name: name, URL: withQueryParam(shot.Spec.URL, p.modalParam(), action), Width: 1440, Height: 900,
				WaitMs: shot.Spec.WaitMs, Persona: shot.Spec.Persona, BrowserContextID: shot.Spec.BrowserContextID,
				ExtraHeaders: shot.Spec.ExtraHeaders, ExtraCookies: shot.Spec.ExtraCookies, Modal: action,
			})
		}
	}
	return out
}

// waitModalOpen waits until the modal scope has a visible element.
func (p *looksPlan) waitModalOpen(ctx context.Context, cl *cdp.Client, spec ShotSpec, within time.Duration) bool {
	expr := fmt.Sprintf(`(() => { try { return [...document.querySelectorAll(%s)].some((e) => { const b = e.getBoundingClientRect(); const s = getComputedStyle(e); return b.width > 0 && b.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; }); } catch { return false; } })()`, jsStr(p.modalScope()))
	deadline := time.Now().Add(within)
	for {
		var open bool
		if err := evalValue(ctx, cl, expr, false, 5*time.Second, &open); err == nil && open {
			return true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// prepare runs before the audit and the screenshot of a shot. For a modal shot it waits for the modal to be visible and
// returns the issue text when it never opens.
func (p *looksPlan) prepare(ctx context.Context, cl *cdp.Client, spec ShotSpec) string {
	if p == nil || spec.Modal == "" {
		return ""
	}
	if !p.waitModalOpen(ctx, cl, spec, 8*time.Second+time.Duration(spec.WaitMs)*time.Millisecond) {
		return fmt.Sprintf("modal action %s did not open (no visible %s at %s)", spec.Modal, p.modalScope(), looksPage(spec.URL))
	}
	waitStable(ctx, cl, 40, 1500)
	return ""
}
