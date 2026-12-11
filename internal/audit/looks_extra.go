package audit

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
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

// recolorPalettes are the usable contrast.recolor palettes (a name and vars). A recolor pass checks a plugin's own
// elements under other palettes, so it needs looks.scope: over the whole page it would count the framework's own
// primary buttons, which the app's palette choice already covers.
func (p *looksPlan) recolorPalettes() []manifest.LooksRecolor {
	var out []manifest.LooksRecolor
	if p.recolorNeedsScope() {
		return nil
	}
	if c := p.cfg.Contrast; c != nil {
		for _, r := range c.Recolor {
			if r.Name != "" && len(r.Vars) > 0 {
				out = append(out, r)
			}
		}
	}
	return out
}

// recolorNeedsScope is true when recolor palettes are configured but looks.scope is not.
func (p *looksPlan) recolorNeedsScope() bool {
	c := p.cfg.Contrast
	return c != nil && len(c.Recolor) > 0 && (p.scope == "" || p.scope == "body")
}

// recolorsFor are the palettes whose extra contrast pass runs on a shot: desktop, no modal.
func (p *looksPlan) recolorsFor(spec ShotSpec) []manifest.LooksRecolor {
	if spec.Modal != "" || spec.Dark || spec.Mobile || variantName(spec) != "desktop" {
		return nil
	}
	return p.recolorPalettes()
}

type contrastNode struct {
	Selector string  `json:"selector"`
	Ratio    float64 `json:"ratio"`
	Text     string  `json:"text"`
}

func (p *looksPlan) contrastPass(ctx context.Context, cl *cdp.Client, spec ShotSpec, vars map[string]string) ([]contrastNode, error) {
	return p.contrastPassIn(ctx, cl, p.scopeFor(spec), looksPageOf(spec), vars, "", false)
}

// contrastPassIn runs the axe pass inside a scope with optional CSS variables and, for darkClass, the dark class on <html>.
func (p *looksPlan) contrastPassIn(ctx context.Context, cl *cdp.Client, scope, page string, vars map[string]string, darkClass string, settle bool) ([]contrastNode, error) {
	params, err := json.Marshal(map[string]any{
		"scope": scope, "exclude": p.contrastExclude(), "min": p.contrastMin(), "vars": vars, "allow": p.allowFor(page), "darkClass": darkClass, "settle": settle,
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
	recolors := p.recolorsFor(spec)
	for _, r := range recolors {
		res.contrastRan = append(res.contrastRan, name+"-"+r.Name)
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
	for _, r := range recolors {
		nodes, err := p.contrastPass(ctx, cl, spec, r.Vars)
		if err != nil {
			res.Issues = append(res.Issues, "looks contrast (recolor "+r.Name+") failed: "+err.Error())
			continue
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

// modalTablePrefix marks a modal fragment that names a table action: `path#table:name` opens `path?<table_param>=name`.
const modalTablePrefix = "table:"

// modalURL is the URL that opens a modal fragment (`name` or `table:name`) on a page, or "" when the fragment needs a
// table_param that is not configured.
func (p *looksPlan) modalURL(base, fragment string) string {
	if name, ok := strings.CutPrefix(fragment, modalTablePrefix); ok {
		if p.cfg.Modals == nil || p.cfg.Modals.TableParam == "" || name == "" {
			return ""
		}
		return withQueryParam(base, p.cfg.Modals.TableParam, name)
	}
	return withQueryParam(base, p.modalParam(), fragment)
}

// modalKind is the kind a fragment opens: "tableAction" for `table:name`, else "action".
func modalKind(fragment string) string {
	if strings.HasPrefix(fragment, modalTablePrefix) {
		return "tableAction"
	}
	return "action"
}

// modalSkipped says whether modals.skip excludes a fragment. An entry matches the name with or without `table:`.
func (p *looksPlan) modalSkipped(fragment string) bool {
	if p == nil || p.cfg.Modals == nil {
		return false
	}
	for _, s := range p.cfg.Modals.Skip {
		if strings.TrimSpace(s.Reason) == "" || s.Action == "" {
			continue
		}
		if s.Action == fragment || s.Action == strings.TrimPrefix(fragment, modalTablePrefix) {
			return true
		}
	}
	return false
}

// splitModalRoutes takes the specs of routes written `path#actionName` (or `path#table:actionName`) out of the page
// list. They come back as base specs that open `path?<param>=actionName`; every other spec is returned unchanged.
// Without a usable modals configuration nothing is split when the check is off, and modal routes are dropped with a
// note when it is on. Actions in modals.skip are dropped silently.
func (p *looksPlan) splitModalRoutes(specs []ShotSpec) (plain, modal []ShotSpec, notes []string) {
	if p == nil || !p.on("modals") {
		return specs, nil, nil
	}
	seen := map[string]bool{}
	dropped, droppedTable := 0, 0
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
		if p.modalSkipped(fragment) {
			continue
		}
		u := p.modalURL(base, fragment)
		if u == "" {
			droppedTable++
			continue
		}
		key := s.Persona + "\x00" + s.URL
		if seen[key] {
			continue
		}
		seen[key] = true
		s.URL = u
		s.Modal = fragment
		s.Steps = nil
		s.Dark, s.Mobile, s.Touch, s.RTL, s.Media = false, false, false, false, nil
		s.Width, s.Height = 1440, 900
		modal = append(modal, s)
	}
	if dropped > 0 {
		notes = append(notes, fmt.Sprintf("looks: %d modal route(s) (path#action) were skipped because looks.modals needs both param and scope", dropped))
	}
	if droppedTable > 0 {
		notes = append(notes, fmt.Sprintf("looks: %d table action route(s) (path#table:action) were skipped because looks.modals needs table_param", droppedTable))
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

// discoverFilament is the reserved modals.discover value for the Filament mountAction scan.
const discoverFilament = "filament"

// discovering says whether modal actions are discovered on the pages. The Filament scan opens actions it did not see
// listed, so it needs none_state: without it a modal-less action could not be told from one that ran.
func (p *looksPlan) discovering() bool {
	if !p.modalsReady() || p.cfg.Modals.Discover == "" {
		return false
	}
	return p.cfg.Modals.Discover != discoverFilament || p.cfg.Modals.NoneState != ""
}

// discoverRefusal is the run note for a Filament scan that is configured but not allowed to run.
func (p *looksPlan) discoverRefusal() string {
	if p.modalsReady() && p.cfg.Modals.Discover == discoverFilament && p.cfg.Modals.NoneState == "" {
		return "looks: modals.discover filament was not run because looks.modals needs none_state (an action without a modal could execute)"
	}
	return ""
}

// filamentScanJS finds the Filament actions named by wire:click / x-on:click outside a modal. It keeps buttons with
// exactly one mountAction('name') call and no arguments (page action) or only the context {table:true} (table action).
// It returns `name` or `table:name`. %s is the modal scope selector as a JS string.
const filamentScanJS = `(() => { try {
  const decode = (raw) => { try { return JSON.parse(JSON.parse('"' + raw.replace(/"/g, '\\"') + '"')); } catch { return null; } };
  const found = [];
  for (const element of document.querySelectorAll('[wire\\:click], [x-on\\:click]')) {
    if (element.closest('.fi-modal') || element.closest(%s)) continue;
    // ?action= and ?tableAction= open the actions of the page itself. A button inside a nested Livewire component
    // (a relation manager's Attach, a widget's action) cannot be opened from the URL, so it is not listed.
    const component = element.closest('[wire\\:id]');
    if (component && component.parentElement && component.parentElement.closest('[wire\\:id]')) continue;
    const code = element.getAttribute('wire:click') || element.getAttribute('x-on:click') || '';
    const match = code.match(/mountAction\('([A-Za-z0-9_.-]+)'(?:\s*,\s*(\{\}|\[\]))?(?:\s*,\s*JSON\.parse\('((?:[^'\\]|\\.)*)'\))?\s*\)/);
    if (!match || (code.match(/mountAction\(/g) || []).length > 1) continue;
    const context = match[3] === undefined ? {} : decode(match[3]);
    if (!context || typeof context !== 'object') continue;
    const keys = Object.keys(context);
    if (keys.length === 0) found.push(match[1]);
    else if (keys.length === 1 && context.table === true) found.push('table:' + match[1]);
  }
  return [...new Set(found)];
} catch { return []; } })()`

// discoverActions reads the action names found on the page (outside any open modal): by modals.discover elements and
// their attribute, or with discover "filament" by the mountAction scan.
func (p *looksPlan) discoverActions(ctx context.Context, cl *cdp.Client) []string {
	if !p.discovering() {
		return nil
	}
	var expr string
	if p.cfg.Modals.Discover == discoverFilament {
		expr = fmt.Sprintf(filamentScanJS, jsStr(p.modalScope()))
	} else {
		expr = fmt.Sprintf(`(() => { try { return [...new Set([...document.querySelectorAll(%s)].filter((e) => !e.closest(%s)).map((e) => e.getAttribute(%s)).filter((v) => v && /^[A-Za-z0-9_.:-]+$/.test(v)))]; } catch { return []; } })()`,
			jsStr(p.cfg.Modals.Discover), jsStr(p.modalScope()), jsStr(p.discoverAttribute()))
	}
	var names []string
	if err := evalValue(ctx, cl, expr, false, 10*time.Second, &names); err != nil {
		return nil
	}
	return names
}

// discoveredModalBases turns the actions found by modals.discover into base specs, skipping the ones already planned
// and modals.skip. With the Filament scan an action is opened once (on the first page it is seen on); with a selector
// it is opened once per page.
func (p *looksPlan) discoveredModalBases(shots []ShotResult, planned []ShotSpec) []ShotSpec {
	seen := map[string]bool{}
	filament := p.cfg.Modals != nil && p.cfg.Modals.Discover == discoverFilament
	for _, s := range planned {
		if s.Modal != "" {
			if filament {
				seen[s.Persona+"\x00"+s.Modal] = true
			}
			seen[s.Persona+"\x00"+looksPageOf(s)] = true
		}
	}
	var out []ShotSpec
	for _, shot := range shots {
		if shot.Status == "SKIPPED" {
			continue
		}
		for _, action := range shot.modalActions {
			if !modalFragment.MatchString(action) || p.modalSkipped(action) {
				continue
			}
			if filament && strings.TrimPrefix(action, modalTablePrefix) == "viewCode" {
				continue
			}
			page := looksPage(shot.Spec.URL) + "#" + action
			key := shot.Spec.Persona + "\x00" + page
			if filament {
				key = shot.Spec.Persona + "\x00" + action
			}
			if seen[key] {
				continue
			}
			u := p.modalURL(shot.Spec.URL, action)
			if u == "" {
				continue
			}
			seen[key] = true
			name := sanitizeName(page)
			if shot.Spec.Persona != "" {
				name = shot.Spec.Persona + "-" + name
			}
			out = append(out, ShotSpec{
				RouteName: shot.Spec.RouteName, Name: name, URL: u, Width: 1440, Height: 900,
				WaitMs: shot.Spec.WaitMs, Persona: shot.Spec.Persona, BrowserContextID: shot.Spec.BrowserContextID,
				ExtraHeaders: shot.Spec.ExtraHeaders, ExtraCookies: shot.Spec.ExtraCookies, Modal: action,
			})
		}
	}
	return out
}

// modalNoneTimeout is how long a modal action may stay undecided when none_state is configured.
const modalNoneTimeout = 5 * time.Second

// waitModalState polls until the modal scope is visible ("open"), none_state is true ("none") or the time is up (""). Without
// none_state only "open" is possible.
func (p *looksPlan) waitModalState(ctx context.Context, cl *cdp.Client, spec ShotSpec, within time.Duration) string {
	none := "false"
	if p.cfg.Modals != nil && p.cfg.Modals.NoneState != "" {
		none = "(" + strings.ReplaceAll(p.cfg.Modals.NoneState, "{kind}", jsStr(modalKind(spec.Modal))) + ")"
	}
	expr := fmt.Sprintf(`(() => { try { if ([...document.querySelectorAll(%s)].some((e) => { const b = e.getBoundingClientRect(); const s = getComputedStyle(e); return b.width > 0 && b.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; })) return 'open'; } catch {} try { if (%s) return 'none'; } catch {} return ''; })()`, jsStr(p.modalScope()), none)
	deadline := time.Now().Add(within)
	for {
		var state string
		if err := evalValue(ctx, cl, expr, false, 5*time.Second, &state); err == nil && state != "" {
			return state
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// modalNotes is the run note that tells how many modal actions opened and how many had no modal (none_state).
func (p *looksPlan) modalNotes(shots []ShotResult) []string {
	if p == nil || p.cfg.Modals == nil || p.cfg.Modals.NoneState == "" {
		return nil
	}
	opened, none := map[string]bool{}, map[string]bool{}
	for _, s := range shots {
		if s.Spec.Modal == "" {
			continue
		}
		page := looksPageOf(s.Spec)
		if s.modalNone {
			none[page] = true
		} else if s.modalOpened {
			opened[page] = true
		}
	}
	if len(opened)+len(none) == 0 {
		return nil
	}
	list := func(m map[string]bool) string {
		names := make([]string, 0, len(m))
		for k := range m {
			names = append(names, k)
		}
		sort.Strings(names)
		if len(names) > 20 {
			names = append(names[:20], "...")
		}
		return strings.Join(names, ", ")
	}
	return []string{fmt.Sprintf("modals: opened %d (%s), no modal %d (%s)", len(opened), list(opened), len(none), list(none))}
}

// prepare runs before the audit and the screenshot of a shot. For a modal shot it waits for the modal to be visible (or,
// with none_state, for the app to dismiss the action) and returns the issue text when neither happens, plus the state:
// "open", "none" or "" (not a modal shot, or timed out).
func (p *looksPlan) prepare(ctx context.Context, cl *cdp.Client, spec ShotSpec) (string, string) {
	if p == nil || spec.Modal == "" {
		return "", ""
	}
	within := 8 * time.Second
	if p.cfg.Modals != nil && p.cfg.Modals.NoneState != "" {
		within = modalNoneTimeout
	}
	state := p.waitModalState(ctx, cl, spec, within+time.Duration(spec.WaitMs)*time.Millisecond)
	if state == "" {
		return fmt.Sprintf("modal action %s did not open (no visible %s at %s)", spec.Modal, p.modalScope(), looksPage(spec.URL)), ""
	}
	if state == "open" {
		waitStable(ctx, cl, 40, 1500)
	}
	return "", state
}
