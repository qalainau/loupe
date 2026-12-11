package audit

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/qalainau/loupe/internal/manifest"
)

//go:embed looks_inspect.js
var looksInspectJS string

//go:embed looks_canvas.js
var looksCanvasJS string

//go:embed looks_motion.js
var looksMotionJS string

//go:embed watch_errors.js
var watchErrorsJS string

// looksAllChecks lists every check name accepted in looks.checks. looks_inspect.js runs most of them in the page;
// contrast (axe-core), spa, modals (routes written path#action) and the media-feature checks motion, forced-focus and
// forced-selected (looks_a11y.js, only on variants that emulate the feature) have their own runners.
var looksAllChecks = []string{"errors", "lang", "keys", "clipped", "offscreen", "transparent", "covered", "cjk-space", "text-overlap", "light-box", "contrast", "spa", "modals", "motion", "forced-focus", "forced-selected"}

// The second shape is a namespaced key (`package::file.key`). It must start at a word boundary, so code in prose such as
// `CustomerResource::quickLook()` is not taken for a key, nor is a Blade or HTML tag written in text (`<x-shop::footer />`,
// `</x-shop::footer>`, `@shop::footer`): the name is not preceded by `<`, `</`, `@` or a hyphen of a longer tag name.
var looksDefaultKeyPatterns = []string{`^[a-z][a-z0-9_-]*(\.[a-z0-9_-]+)+$`, `(?<![A-Za-z0-9_\\@-]|<\/?)[a-z][a-z0-9-]*::[a-z0-9_-]`}

const looksDefaultBaseline = "looks-known.json"

// narrowWidth is the widest viewport that counts as a phone for the offscreen check.
const narrowWidth = 480

// LooksFinding is one looks problem found on a shot. Known is true when the baseline covers it.
type LooksFinding struct {
	Check  string `json:"check"`
	Kind   string `json:"kind"`
	Sample string `json:"sample,omitempty"`
	Detail string `json:"detail,omitempty"`
	Key    string `json:"key,omitempty"`
	// Variant is the variant name a contrast finding belongs to (`dark`, `narrow`, `desktop`, `desktop-<recolor name>`).
	Variant string `json:"variant,omitempty"`
	// Step is the label of the `looks` step that found it; the page part of its key is `<page>@<label>`.
	Step  string `json:"step,omitempty"`
	Known bool   `json:"known"`
}

// LooksTotal is the per-check count in the run summary.
type LooksTotal struct {
	Total int `json:"total"`
	Known int `json:"known"`
	New   int `json:"new"`
}

// looksPlan is the resolved looks configuration of one run (manifest defaults under loupe.yaml, minus flags).
type looksPlan struct {
	cfg          manifest.Looks
	scope        string
	checks       map[string]bool
	keyPatterns  []string
	defaultLang  string
	locales      []string
	baselinePath string
	update       bool
	keep         bool                      // --keep-looks-baseline: never lower the baseline after a passing run
	axe          map[string]map[string]int // optional contrast.axe_baseline file: "<variant> <page>" -> check id -> count
}

func (p *looksPlan) on(check string) bool { return p != nil && p.checks[check] }

func (p *looksPlan) checkList() []string {
	var out []string
	for _, c := range looksAllChecks {
		if p.checks[c] {
			out = append(out, c)
		}
	}
	return out
}

// resolveLooks decides whether looks runs and with which settings. m may be nil (no manifest).
func resolveLooks(opts Options, m *manifest.Manifest) *looksPlan {
	var defaults *manifest.Looks
	if m != nil {
		defaults = m.Looks
	}
	merged := manifest.MergeLooks(defaults, opts.Looks)
	enabled := merged != nil
	if merged != nil && merged.Enabled != nil {
		enabled = *merged.Enabled
	}
	if opts.UpdateLooksBaseline {
		enabled = true
	}
	if opts.LooksOverride != nil {
		enabled = *opts.LooksOverride
	}
	if !enabled {
		return nil
	}
	if merged == nil {
		merged = &manifest.Looks{}
	}
	p := &looksPlan{cfg: *merged, scope: merged.Scope, keyPatterns: merged.KeyPatterns, defaultLang: "en", baselinePath: merged.Baseline, update: opts.UpdateLooksBaseline, keep: opts.KeepLooksBaseline, checks: map[string]bool{}}
	if p.scope == "" {
		p.scope = "body"
	}
	if len(p.keyPatterns) == 0 {
		p.keyPatterns = looksDefaultKeyPatterns
	}
	if p.baselinePath == "" {
		p.baselinePath = looksDefaultBaseline
	}
	checks := merged.Checks
	if len(checks) == 0 {
		checks = looksAllChecks
	}
	for _, c := range checks {
		p.checks[looksCheckName(c)] = true
	}
	if m != nil && len(m.Locales) > 0 {
		p.defaultLang = m.Locales[0]
	}
	if merged.Locales != nil {
		p.locales = merged.Locales
	} else if m != nil && len(m.Locales) > 1 {
		p.locales = m.Locales[1:]
	}
	return p
}

// looksCheckName maps the names older tooling used for allow entries and checks to the current ones.
func looksCheckName(name string) string {
	switch strings.TrimSpace(name) {
	case "key":
		return "keys"
	case "light":
		return "light-box"
	}
	return strings.TrimSpace(name)
}

// looksPage is the page part of a finding key: the route path without query or fragment.
func looksPage(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Path == "" {
		return "/"
	}
	return u.Path
}

// looksPageOf is the page part of a finding key of a shot: the route path, or `path#actionName` for a modal.
func looksPageOf(spec ShotSpec) string {
	page := looksPage(spec.URL)
	if spec.Modal != "" {
		return page + "#" + spec.Modal
	}
	return page
}

// looksKey builds `check|page|lang|width|kind`, the shape used by looks-known.json.
func looksKey(check, page, lang string, width int, kind string) string {
	return fmt.Sprintf("%s|%s|%s|%d|%s", check, page, lang, width, kind)
}

func (p *looksPlan) langOf(spec ShotSpec) string {
	if spec.Lang != "" {
		return spec.Lang
	}
	return p.defaultLang
}

type looksAllowJS struct {
	Check    string `json:"check"`
	Selector string `json:"selector,omitempty"`
	Text     string `json:"text,omitempty"`
}

// allowFor returns the allow entries that carry a reason and apply to a page key (`/path` or `/path#action`). An entry
// for `/path` also covers the modals of that page.
func (p *looksPlan) allowFor(page string) []looksAllowJS {
	var out []looksAllowJS
	path, _, _ := strings.Cut(page, "#")
	for _, a := range p.cfg.Allow {
		if strings.TrimSpace(a.Reason) == "" || (a.Page != "" && a.Page != page && a.Page != path) {
			continue
		}
		out = append(out, looksAllowJS{Check: looksCheckName(a.Check), Selector: a.Selector, Text: a.Text})
	}
	return out
}

// scopeFor is the selector whose elements count on a shot: the page scope, or the open modal for a modal shot.
func (p *looksPlan) scopeFor(spec ShotSpec) string {
	if spec.Modal != "" && p.modalScope() != "" {
		return p.modalScope()
	}
	return p.scope
}

// params is what looks_inspect.js receives.
func (p *looksPlan) params(spec ShotSpec, darkClassMissing bool) map[string]any {
	return map[string]any{
		"modal":            spec.Modal != "",
		"lang":             p.langOf(spec),
		"locale":           spec.Lang != "",
		"width":            spec.Width,
		"narrow":           spec.Mobile || spec.Width <= narrowWidth,
		"coverage":         !spec.Dark && !spec.Mobile && !spec.RTL && (spec.Variant == "" || spec.Variant == "desktop"),
		"dark":             spec.Dark,
		"darkClass":        p.cfg.DarkClass,
		"darkClassMissing": darkClassMissing,
		"scope":            p.scopeFor(spec),
		"checks":           p.checkList(),
		"keyPatterns":      p.keyPatterns,
		"textSelectors":    p.cfg.TextSelectors,
		"allow":            p.allowFor(looksPageOf(spec)),
		"vendorTexts":      p.vendorSources(p.langOf(spec)),
	}
}

// ---- locale variants ---------------------------------------------------------------------------------------------

// localeURL points a page URL at a locale, through the locale_url template or the locale_param query parameter.
func (p *looksPlan) localeURL(pageURL, locale string) (string, bool) {
	if t := p.cfg.LocaleURL; t != "" {
		out := strings.NewReplacer("{url}", pageURL, "{locale}", url.QueryEscape(locale)).Replace(t)
		if first := strings.Index(out, "?"); first >= 0 {
			out = out[:first+1] + strings.ReplaceAll(out[first+1:], "?", "&")
		}
		return out, true
	}
	if p.cfg.LocaleParam == "" {
		return pageURL, false
	}
	u, err := url.Parse(pageURL)
	if err != nil {
		return pageURL, false
	}
	q := u.Query()
	q.Set(p.cfg.LocaleParam, locale)
	u.RawQuery = q.Encode()
	return u.String(), true
}

// localeViewport picks the viewport the locale variants run at: the named one, else the narrowest.
func (p *looksPlan) localeViewport(views []Viewport) (Viewport, string) {
	name := p.cfg.LocaleViewport
	if len(views) == 0 {
		switch name {
		case "desktop":
			return Viewport{Name: "desktop", Width: 1440, Height: 900}, ""
		case "", "mobile", "narrow":
			return Viewport{Name: "mobile", Width: 390, Height: 844, Mobile: true}, ""
		}
		return Viewport{Name: "mobile", Width: 390, Height: 844, Mobile: true}, fmt.Sprintf("looks: locale_viewport %q is not a defined viewport, using the built-in mobile one", name)
	}
	note := ""
	if name != "" {
		for _, v := range views {
			if v.Name == name {
				return v, ""
			}
		}
		note = fmt.Sprintf("looks: locale_viewport %q is not a defined viewport, using the narrowest", name)
	}
	best := views[0]
	for _, v := range views[1:] {
		if v.Width < best.Width {
			best = v
		}
	}
	return best, note
}

// localeSpecs makes one spec per page and configured locale (at the locale viewport), plus desktop_locales at the
// viewport named `desktop`. base are the plain page specs; steps and expectations are not carried over.
func (p *looksPlan) localeSpecs(base []ShotSpec, views []Viewport) ([]ShotSpec, []string) {
	if p == nil {
		return nil, nil
	}
	return p.localeSpecsFor(base, views, p.locales, p.cfg.DesktopLocales)
}

// localeSpecsFor is localeSpecs for an explicit locale list (the modal variants use their own).
func (p *looksPlan) localeSpecsFor(base []ShotSpec, views []Viewport, locales, desktopLocales []string) ([]ShotSpec, []string) {
	var notes []string
	if p == nil || (len(locales) == 0 && len(desktopLocales) == 0) {
		return nil, nil
	}
	if p.cfg.LocaleURL == "" && p.cfg.LocaleParam == "" {
		return nil, []string{"looks: locales are configured but neither locale_param nor locale_url is set, so locale variants were skipped"}
	}
	var pages []ShotSpec
	index := map[string]int{}
	for _, s := range base {
		key := s.URL + "\x00" + s.Persona
		plain := !s.Dark && !s.Mobile && !s.RTL
		if i, ok := index[key]; ok {
			if plain && (pages[i].Dark || pages[i].Mobile || pages[i].RTL) {
				pages[i] = s
			}
			continue
		}
		index[key] = len(pages)
		pages = append(pages, s)
	}
	vp, note := p.localeViewport(views)
	if note != "" {
		notes = append(notes, note)
	}
	var desktop *Viewport
	for i := range views {
		if views[i].Name == "desktop" {
			desktop = &views[i]
		}
	}
	var out []ShotSpec
	add := func(page ShotSpec, locale string, v Viewport, suffix string) {
		target, ok := p.localeURL(page.URL, locale)
		if !ok {
			return
		}
		out = append(out, ShotSpec{
			RouteName: page.RouteName, ExpectStatus: page.ExpectStatus, Name: page.Name + "-" + locale + suffix, URL: target,
			Width: v.Width, Height: v.Height, Dark: v.Dark, RTL: v.RTL, Mobile: v.Mobile, Touch: v.touchOn(), Media: v.Media, WaitMs: page.WaitMs,
			Persona: page.Persona, BrowserContextID: page.BrowserContextID, ExtraHeaders: page.ExtraHeaders, ExtraCookies: page.ExtraCookies,
			Lang: locale, Variant: v.Name, Modal: page.Modal, skipViewports: true,
		})
	}
	for _, page := range pages {
		for _, loc := range locales {
			if loc != p.defaultLang {
				add(page, loc, vp, "")
			}
		}
		if desktop != nil {
			for _, loc := range desktopLocales {
				if loc != p.defaultLang {
					add(page, loc, *desktop, "-desktop")
				}
			}
		}
	}
	return out, notes
}

// ---- baseline ----------------------------------------------------------------------------------------------------

func loadLooksBaseline(path string) (map[string]int, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]int{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("read looks baseline %s: %w", path, err)
	}
	return out, nil
}

// loadAxeBaseline reads a counts file in the shape {"<variant> <page>": {"color-contrast": n}}. A missing file is empty.
func loadAxeBaseline(path string) (map[string]map[string]int, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]map[string]int{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]int{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("read contrast axe_baseline %s: %w", path, err)
	}
	return out, nil
}

func writeLooksBaseline(path string, counts map[string]int) error {
	if len(counts) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(counts); err != nil { // map keys are sorted by encoding/json
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// keyOf builds the finding key. With a contrast.axe_baseline file, contrast findings carry the variant name where the
// width would be (that file has no widths), and a recolor pass counts under its own variant name.
func (p *looksPlan) keyOf(f *LooksFinding, spec ShotSpec, page, lang string) string {
	if p.axe != nil && f.Check == "contrast" {
		kind, _, _ := strings.Cut(f.Kind, "@")
		return fmt.Sprintf("%s|%s|%s|%s|%s", f.Check, page, lang, f.Variant, kind)
	}
	return looksKey(f.Check, page, lang, spec.Width, f.Kind)
}

// axeCounts turns the axe_baseline file ("<variant> <page>": {"color-contrast": n}) into finding keys.
func (p *looksPlan) axeCounts() map[string]int {
	out := map[string]int{}
	for entry, ids := range p.axe {
		variant, page, ok := strings.Cut(entry, " ")
		if !ok {
			continue
		}
		for id, n := range ids {
			out[fmt.Sprintf("contrast|%s|%s|%s|%s", page, p.defaultLang, variant, id)] = n
		}
	}
	return out
}

// keyVariant is the (page, lang, width) part of a key: the unit "which variants ran".
func keyVariant(key string) string {
	parts := strings.SplitN(key, "|", 5)
	if len(parts) < 4 {
		return key
	}
	return strings.Join(parts[1:4], "|")
}

// looksVerdict compares found counts with the baseline. over lists keys above the baseline; lower counts keys below it
// among the variants that ran.
func looksVerdict(counts, baseline map[string]int, ran map[string]bool) (over map[string]bool, lower int) {
	over = map[string]bool{}
	for key, n := range counts {
		if n > baseline[key] {
			over[key] = true
		}
	}
	for key, base := range baseline {
		if ran[keyVariant(key)] && counts[key] < base {
			lower++
		}
	}
	return over, lower
}

// looksMergeBaseline keeps the baseline entries of variants that did not run and takes the new counts for the rest.
func looksMergeBaseline(baseline, counts map[string]int, ran map[string]bool) map[string]int {
	out := map[string]int{}
	for key, n := range baseline {
		if !ran[keyVariant(key)] {
			out[key] = n
		}
	}
	for key, n := range counts {
		out[key] = n
	}
	return out
}

const looksMaxIssuesPerShot = 20

// finalizeLooks counts findings per key across the run, applies the baseline (or rewrites it) and turns findings above
// the baseline into FAIL issues. It returns the per-check totals and run-level notes.
func finalizeLooks(p *looksPlan, shots []ShotResult) (map[string]LooksTotal, []string, error) {
	if c := p.cfg.Contrast; c != nil && c.AxeBaseline != "" && p.axe == nil {
		axe, err := loadAxeBaseline(c.AxeBaseline)
		if err != nil {
			return nil, nil, err
		}
		p.axe = axe
	}
	counts := map[string]int{}
	ran := map[string]bool{}
	for i := range shots {
		s := &shots[i]
		if !s.looksRan && len(s.looksStepRan) == 0 {
			continue
		}
		page, lang := looksPageOf(s.Spec), p.langOf(s.Spec)
		if s.looksRan {
			ran[strings.Join([]string{page, lang, fmt.Sprint(s.Spec.Width)}, "|")] = true
			for _, v := range s.contrastRan {
				if p.axe != nil {
					ran[strings.Join([]string{page, lang, v}, "|")] = true
				}
			}
		}
		for label, variants := range s.looksStepRan {
			stepPage := page + "@" + label
			ran[strings.Join([]string{stepPage, lang, fmt.Sprint(s.Spec.Width)}, "|")] = true
			for _, v := range variants {
				if p.axe != nil {
					ran[strings.Join([]string{stepPage, lang, v}, "|")] = true
				}
			}
		}
		for j := range s.Looks {
			f := &s.Looks[j]
			keyPage := page
			if f.Step != "" {
				keyPage = page + "@" + f.Step
			}
			f.Key = p.keyOf(f, s.Spec, keyPage, lang)
			counts[f.Key]++
		}
	}
	baseline, err := loadLooksBaseline(p.baselinePath)
	if err != nil {
		return nil, nil, err
	}
	unified := baseline
	baseline = map[string]int{}
	for key, n := range p.axeCounts() {
		baseline[key] = n
	}
	for key, n := range unified { // the unified file wins over the axe file
		baseline[key] = n
	}
	var notes []string
	if p.recolorNeedsScope() {
		notes = append(notes, "looks: contrast.recolor was skipped because looks.scope is not set (a recolor pass checks your own elements under other palettes)")
	}
	over := map[string]bool{}
	if p.update {
		if err := writeLooksBaseline(p.baselinePath, looksMergeBaseline(unified, counts, ran)); err != nil {
			return nil, nil, err
		}
		notes = append(notes, fmt.Sprintf("looks: baseline written to %s (%d keys from this run)", p.baselinePath, len(counts)))
	} else {
		var lower int
		over, lower = looksVerdict(counts, baseline, ran)
		switch {
		case lower > 0 && len(over) == 0 && p.baselinePath != "" && !p.keep:
			lowered := map[string]int{}
			for key, n := range unified {
				lowered[key] = n
			}
			for key, base := range baseline {
				if ran[keyVariant(key)] && counts[key] < base {
					if counts[key] == 0 {
						delete(lowered, key)
					} else {
						lowered[key] = counts[key]
					}
				}
			}
			if err := writeLooksBaseline(p.baselinePath, lowered); err != nil {
				return nil, nil, err
			}
			notes = append(notes, fmt.Sprintf("looks: lowered %d baseline entries in %s to what this run found", lower, p.baselinePath))
		case lower > 0:
			notes = append(notes, fmt.Sprintf("looks: %d baseline entries are higher than what was found (run --update-looks-baseline to lower them)", lower))
		}
	}
	totals := map[string]LooksTotal{}
	for i := range shots {
		s := &shots[i]
		reported := 0
		for j := range s.Looks {
			f := &s.Looks[j]
			f.Known = !over[f.Key]
			t := totals[f.Check]
			t.Total++
			if f.Known {
				t.Known++
			} else {
				t.New++
				if reported < looksMaxIssuesPerShot {
					line := fmt.Sprintf("looks %s %s", f.Check, f.Sample)
					if f.Detail != "" {
						line += " (" + f.Detail + ")"
					}
					if counts[f.Key] > 1 || baseline[f.Key] > 0 {
						line += fmt.Sprintf(" [x%d, baseline %d]", counts[f.Key], baseline[f.Key])
					}
					s.Issues = append(s.Issues, line)
				}
				reported++
			}
			totals[f.Check] = t
		}
		if reported > looksMaxIssuesPerShot {
			s.Issues = append(s.Issues, fmt.Sprintf("looks: %d more finding(s) above the baseline on this shot", reported-looksMaxIssuesPerShot))
		}
		if reported > 0 {
			s.Status = "FAIL"
		}
	}
	return totals, notes, nil
}

// ValidateLooks reports unknown check names and a locale_viewport that names no configured viewport.
func ValidateLooks(l *manifest.Looks, views []Viewport) error {
	if l == nil {
		return nil
	}
	known := map[string]bool{}
	for _, c := range looksAllChecks {
		known[c] = true
	}
	var problems []error
	for _, c := range l.Checks {
		if !known[looksCheckName(c)] {
			problems = append(problems, fmt.Errorf("looks.checks: unknown check %q", c))
		}
	}
	for i, a := range l.Allow {
		if !known[looksCheckName(a.Check)] {
			problems = append(problems, fmt.Errorf("looks.allow[%d].check: unknown check %q", i, a.Check))
		}
	}
	if c := l.Contrast; c != nil {
		if c.Min < 0 {
			problems = append(problems, errors.New("looks.contrast.min must not be negative"))
		}
		seen := map[string]bool{}
		for _, r := range c.Recolor {
			name := strings.TrimSpace(r.Name)
			switch {
			case name == "" || len(r.Vars) == 0:
				problems = append(problems, errors.New("looks.contrast.recolor needs a name and vars"))
			case name == "as-is" || name == "dark":
				problems = append(problems, fmt.Errorf("looks.contrast.recolor: %q is a reserved colour mode name", name))
			case seen[name]:
				problems = append(problems, fmt.Errorf("looks.contrast.recolor: duplicate name %q", name))
			}
			seen[name] = true
		}
	}
	if s := l.SPA; s != nil && (s.Detect != "") != (s.Navigate != "") {
		problems = append(problems, errors.New("looks.spa needs both detect and navigate"))
	}
	if s := l.SPA; s != nil && s.Navigate != "" && !strings.Contains(s.Navigate, "{url}") {
		problems = append(problems, errors.New("looks.spa.navigate must contain {url}"))
	}
	if l.LocaleViewport != "" && len(views) > 0 {
		found := false
		for _, v := range views {
			found = found || v.Name == l.LocaleViewport
		}
		if !found {
			problems = append(problems, fmt.Errorf("looks.locale_viewport: no viewport named %q", l.LocaleViewport))
		}
	}
	return errors.Join(problems...)
}
