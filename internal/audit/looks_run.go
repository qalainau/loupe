package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
)

// installInitScripts registers the scripts that must run before the page's own: the JS error watch (always), and for
// looks the canvas text hook, the element.animate() recorder on reduced-motion variants (motion check) and, except on
// reduced-motion variants (which measure the motion that is left), finishMotion.
func installInitScripts(ctx context.Context, cl *cdp.Client, plan *looksPlan, media map[string]string, modal bool) []string {
	var ids []string
	add := func(source string) {
		raw, err := cl.Call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": source})
		if err != nil {
			return
		}
		var res struct {
			Identifier string `json:"identifier"`
		}
		if json.Unmarshal(raw, &res) == nil && res.Identifier != "" {
			ids = append(ids, res.Identifier)
		}
	}
	_, _ = cl.Call(ctx, "Runtime.addBinding", map[string]any{"name": "__loupeReportError"})
	add(watchErrorsJS)
	if plan != nil {
		if plan.on("text-overlap") {
			add(looksCanvasJS)
		}
		if modal && plan.cfg.Modals != nil && plan.cfg.Modals.Watch != "" {
			add(plan.cfg.Modals.Watch)
		}
		if media["prefers-reduced-motion"] != "reduce" {
			add(looksMotionJS)
		} else if plan.on("motion") {
			add(looksAnimateJS)
		}
	}
	return ids
}

// windowErrorFromEvent turns a Runtime.bindingCalled event of the error watch into a report line ("" for other bindings).
func windowErrorFromEvent(params json.RawMessage) string {
	var ev struct {
		Name    string `json:"name"`
		Payload string `json:"payload"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.Name != "__loupeReportError" {
		return ""
	}
	var entry struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(ev.Payload), &entry) != nil || strings.TrimSpace(entry.Message) == "" {
		return ""
	}
	if entry.Type == "unhandledrejection" {
		return "unhandled rejection: " + entry.Message
	}
	return "window error: " + entry.Message
}

// newWindowErrors returns the window errors that the console and exception lists do not already carry. An uncaught
// exception fires both Runtime.exceptionThrown and a window "error" event; it must be counted once.
func newWindowErrors(window []string, known ...[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range window {
		body := w[strings.Index(w, ": ")+2:]
		first := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.SplitN(body, "\n", 2)[0]), "Uncaught "))
		if first == "" || seen[first] {
			continue
		}
		dup := false
		for _, list := range known {
			for _, k := range list {
				if strings.Contains(k, first) {
					dup = true
				}
			}
		}
		if dup {
			continue
		}
		seen[first] = true
		out = append(out, w)
	}
	return out
}

// emulatedFeatures lists the media features to emulate for a variant: the colour scheme plus the viewport's own.
func emulatedFeatures(dark bool, media map[string]string) []map[string]string {
	scheme := "light"
	if dark {
		scheme = "dark"
	}
	features := []map[string]string{{"name": "prefers-color-scheme", "value": scheme}}
	names := make([]string, 0, len(media))
	for name := range media {
		if name != "prefers-color-scheme" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		features = append(features, map[string]string{"name": name, "value": media[name]})
	}
	if v, ok := media["prefers-color-scheme"]; ok {
		features[0]["value"] = v
	}
	return features
}

func mediaKey(media map[string]string) string {
	if len(media) == 0 {
		return ""
	}
	names := make([]string, 0, len(media))
	for name := range media {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		b.WriteString(name + "=" + media[name] + ";")
	}
	return b.String()
}

// probeDarkClass reports whether <html> lacks the configured dark class once the page had two frames to react to the
// emulated colour scheme. It must run before Loupe forces the class for the variant.
func probeDarkClass(ctx context.Context, cl *cdp.Client, class string) bool {
	expr := fmt.Sprintf(`new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(document.documentElement.classList.contains(%s)))))`, jsStr(class))
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true, "returnByValue": true})
	if err != nil {
		return false
	}
	var wrap struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(raw, &wrap)
	return !wrap.Result.Value
}

// needsDarkProbe says whether the dark class check applies to a variant.
func (p *looksPlan) needsDarkProbe(spec ShotSpec) bool {
	return p != nil && spec.Dark && p.cfg.DarkClass != "" && p.on("light-box")
}

// inspect runs the in-page checks on the settled page of one variant.
func (p *looksPlan) inspect(ctx context.Context, cl *cdp.Client, spec ShotSpec, darkClassMissing bool) ([]LooksFinding, error) {
	return p.inspectWith(ctx, cl, p.params(spec, darkClassMissing))
}

// inspectWith runs looks_inspect.js with explicit params.
func (p *looksPlan) inspectWith(ctx context.Context, cl *cdp.Client, values map[string]any) ([]LooksFinding, error) {
	params, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	raw, err := cl.Call(callCtx, "Runtime.evaluate", map[string]any{
		"expression":    "(" + looksInspectJS + ")(" + string(params) + ")",
		"returnByValue": true,
	})
	if err != nil {
		return nil, err
	}
	var wrap struct {
		Result struct {
			Value []LooksFinding `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, err
	}
	if wrap.ExceptionDetails != nil {
		msg := wrap.ExceptionDetails.Exception.Description
		if msg == "" {
			msg = wrap.ExceptionDetails.Text
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return wrap.Result.Value, nil
}

// runLooks inspects one settled variant and stores the findings on the result.
func (p *looksPlan) runLooks(ctx context.Context, cl *cdp.Client, spec ShotSpec, darkClassMissing bool, res *ShotResult) {
	// The document must be the navigated one and complete; otherwise this is a timing problem, not a looks finding.
	endReady := stage("looks waitReady")
	why := waitReady(ctx, cl, spec)
	endReady()
	if why != "" {
		res.Issues = append(res.Issues, "capture timing: the page was not ready for the looks inspection ("+why+"); looks checks were not run")
		res.Status = "FAIL"
		return
	}
	endInspect := stage("looks inspect")
	found, err := p.inspect(ctx, cl, spec, darkClassMissing)
	endInspect()
	if err != nil {
		res.Issues = append(res.Issues, "looks inspection failed: "+err.Error())
		if res.Status == "PASS" {
			res.Status = "WARN"
		}
		return
	}
	res.Looks = append(res.Looks, found...)
	res.looksRan = true
	if checks := p.mediaChecks(spec); len(checks) > 0 {
		media, err := p.runA11y(ctx, cl, spec, checks)
		if err != nil {
			res.Issues = append(res.Issues, "looks media-feature inspection failed: "+err.Error())
			if res.Status == "PASS" {
				res.Status = "WARN"
			}
		}
		res.Looks = append(res.Looks, media...)
	}
	if p.on("spa") && spec.Modal == "" && spec.Lang == "" {
		res.spa = p.spaCounts(ctx, cl, spec)
	}
	if spec.Modal == "" && spec.Lang == "" && p.discovering() {
		res.modalActions = p.discoverActions(ctx, cl)
	}
	if p.contrastApplies(spec) {
		defer stage("looks contrast")()
		p.runContrast(ctx, cl, spec, res)
	}
}
