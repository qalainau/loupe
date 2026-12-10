package audit

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// looksStepChecks are the in-page checks a `looks` step runs (the ones that read the DOM as it is now). The page-level
// checks (errors, lang, keys, light-box, spa, modals, media features) belong to the settled page.
var looksStepChecks = []string{"clipped", "offscreen", "transparent", "cjk-space", "text-overlap", "covered"}

// finishAnimationsJS runs finite animations and transitions to their end so the colours measured are the final ones.
const finishAnimationsJS = `new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => {
	for (const animation of document.getAnimations()) {
		try { if (Number.isFinite(animation.effect?.getComputedTiming().endTime)) animation.finish(); } catch (_) {}
	}
	resolve(true);
})))`

// looksStepRun collects what the `looks` steps of one shot found.
type looksStepRun struct {
	findings []LooksFinding
	ran      map[string][]string // label -> variants measured
}

// results returns the findings and the labels (with the contrast variants) that ran. Safe on nil.
func (r *looksStepRun) results() ([]LooksFinding, map[string][]string) {
	if r == nil {
		return nil, nil
	}
	return r.findings, r.ran
}

// ValidateLooksStep checks a `looks` step: it needs a name (the label, unique per route; labels is the set seen so far
// and is updated) and valid colours.
func ValidateLooksStep(st manifest.Step, labels map[string]bool) error {
	label := strings.TrimSpace(st.Name)
	if label == "" {
		return fmt.Errorf("looks step needs a name (the label of the state it measures)")
	}
	if strings.ContainsAny(label, "|@") {
		return fmt.Errorf("looks step name %q must not contain '|' or '@'", label)
	}
	if labels[label] {
		return fmt.Errorf("looks step name %q is used twice on this route", label)
	}
	labels[label] = true
	for _, c := range st.Colors {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("looks step colors must not contain an empty name")
		}
	}
	return nil
}

// stepModes resolves the colour modes of a step: its colors, else as-is, dark and every recolor palette.
func (p *looksPlan) stepModes(st manifest.Step) ([]string, map[string]map[string]string, error) {
	palettes := map[string]map[string]string{}
	var all []string
	for _, r := range p.recolorPalettes() {
		palettes[r.Name] = r.Vars
		all = append(all, r.Name)
	}
	modes := st.Colors
	if len(modes) == 0 {
		modes = append([]string{"as-is", "dark"}, all...)
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range modes {
		m = strings.TrimSpace(m)
		if m != "as-is" && m != "dark" && palettes[m] == nil {
			return nil, nil, fmt.Errorf("looks step %q: unknown colour mode %q (as-is, dark, or a looks.contrast.recolor name)", st.Name, m)
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out, palettes, nil
}

// runLooksStep measures the current DOM: the text/layout checks once with the colours as they are, and axe
// color-contrast in each colour mode. Findings are keyed `<page>@<label>` and recorded on run.
func (p *looksPlan) runLooksStep(ctx context.Context, cl *cdp.Client, spec ShotSpec, st manifest.Step, run *looksStepRun) error {
	if p == nil {
		return fmt.Errorf("looks step needs looks checks enabled (a looks section in the config or the adapter manifest)")
	}
	label := strings.TrimSpace(st.Name)
	if label == "" {
		return fmt.Errorf("looks step needs a name (the label of the state it measures)")
	}
	if _, dup := run.ran[label]; dup {
		return fmt.Errorf("looks step name %q is used twice on this page", label)
	}
	modes, palettes, err := p.stepModes(st)
	if err != nil {
		return err
	}

	modalSelector := p.modalScope()
	if modalSelector == "" {
		modalSelector = ".fi-modal-window"
	}
	var inModal bool
	if err := evalValue(ctx, cl, `(() => { try { return [...document.querySelectorAll(`+jsStr(modalSelector)+`)].some((w) => { const b = w.getBoundingClientRect(); return b.width > 0 && b.height > 0; }); } catch { return false; } })()`, false, 10*time.Second, &inModal); err != nil {
		return err
	}
	scope := st.Selector
	switch {
	case scope != "":
	case inModal:
		scope = modalSelector
	default:
		scope = p.scope
	}
	page := looksPageOf(spec)

	if err := evalValue(ctx, cl, finishAnimationsJS, true, 10*time.Second, nil); err != nil {
		return err
	}
	if run.ran == nil {
		run.ran = map[string][]string{}
	}
	run.ran[label] = nil
	add := func(f LooksFinding) {
		f.Step = label
		run.findings = append(run.findings, f)
	}

	for _, mode := range modes {
		if mode == "as-is" {
			var checks []string
			for _, c := range looksStepChecks {
				if p.on(c) {
					checks = append(checks, c)
				}
			}
			if len(checks) > 0 {
				params := p.params(spec, false)
				covered := !inModal
				if st.Covered != nil {
					covered = *st.Covered
				}
				params["modal"], params["coverage"], params["scope"], params["checks"] = inModal, covered, scope, checks
				params["dark"], params["locale"], params["allow"] = false, false, p.allowFor(page)
				found, err := p.inspectWith(ctx, cl, params)
				if err != nil {
					return fmt.Errorf("looks step %q: %w", label, err)
				}
				for _, f := range found {
					add(f)
				}
			}
		}
		if !p.on("contrast") {
			continue
		}
		var present bool
		if err := evalValue(ctx, cl, `(() => { try { return document.querySelector(`+jsStr(scope)+`) !== null; } catch { return false; } })()`, false, 10*time.Second, &present); err != nil {
			return err
		}
		if !present {
			continue
		}
		var loaded bool
		_ = evalValue(ctx, cl, `typeof window.axe !== 'undefined'`, false, 10*time.Second, &loaded)
		if !loaded {
			if err := evalValue(ctx, cl, axeJS, false, 30*time.Second, nil); err != nil {
				return fmt.Errorf("looks step %q: axe-core could not be injected: %w", label, err)
			}
		}
		var vars map[string]string
		darkClass, kind := "", "color-contrast"
		switch mode {
		case "as-is":
		case "dark":
			darkClass, kind = p.darkClass(), kind+"@dark"
		default:
			vars, kind = palettes[mode], kind+"@"+mode
		}
		nodes, err := p.contrastPassIn(ctx, cl, scope, page, vars, darkClass, true)
		if err != nil {
			return fmt.Errorf("looks step %q: contrast (%s): %w", label, mode, err)
		}
		variant := "step-" + mode
		run.ran[label] = append(run.ran[label], variant)
		for _, n := range nodes {
			sample := n.Selector
			if n.Text != "" {
				sample += " " + fmt.Sprintf("%q", n.Text)
			}
			add(LooksFinding{Check: "contrast", Kind: kind, Sample: sample, Detail: fmt.Sprintf("contrast %.2f:1 < %g, %s [%s]", n.Ratio, p.contrastMin(), mode, label), Variant: variant})
		}
	}
	return evalValue(ctx, cl, finishAnimationsJS, true, 10*time.Second, nil)
}

// darkClass is the class that puts <html> in dark mode (looks.dark_class, default "dark").
func (p *looksPlan) darkClass() string {
	if p.cfg.DarkClass != "" {
		return p.cfg.DarkClass
	}
	return "dark"
}
