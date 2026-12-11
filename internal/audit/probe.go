package audit

import (
	"context"
	"crypto/sha1"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// The edit probe finds things that can be edited, dragged or right-clicked on a page (including canvas-drawn ones, which
// the DOM does not describe) and checks the rules every editor shares: Esc cancels, a context menu closes on Esc and
// gives focus back, undo restores a committed value. It only uses what a browser shows: pointer, keys and focus.

//go:embed probe.js
var probeJS string

const (
	probeDefaultBudget   = 45 * time.Second // all fixed waits of one page, discovery included (probe_budget_sec changes it)
	probeDiscoveryBudget = 8 * time.Second  // the part of it that discovery may use
	probeMaxSurfaces     = 3
	probeMaxCells        = 8
	probeMaxClicks       = 60
	probeMenuCells       = 2
	probeIMECells        = 3
	probeCommitCells     = 4 // cells that get the commit, Tab and Delete checks (each takes about 2 s)
	probeDialogItems     = 4 // items that get the open and cancel check
	probeArrowCells      = 2
	probeClickAwayCells  = 2
	probePasteCells      = 2
)

// probeBudget is the fixed waiting time one page may use for the probe.
func (o Options) probeBudget() time.Duration {
	if o.ProbeBudgetSec > 0 {
		return time.Duration(o.ProbeBudgetSec) * time.Second
	}
	return probeDefaultBudget
}

// probeGroupExtra is the time a page gets on top of its capture deadline when the probe is on: its waits plus the time its
// calls take.
func (o Options) probeGroupExtra() time.Duration { return 2 * o.probeBudget() }

// ProbeCheck is one result of the edit probe.
type ProbeCheck struct {
	Target string `json:"target"`
	Check  string `json:"check"`
	Status string `json:"status"` // PASS, FAIL, WARN, SKIP, NOTE
	Detail string `json:"detail,omitempty"`
}

// ProbeReport is what the edit probe found on one page and what it checked.
type ProbeReport struct {
	Surfaces int          `json:"surfaces"`
	Cells    int          `json:"cells"`
	Items    int          `json:"items"`
	Checks   []ProbeCheck `json:"checks"`
}

// probeHooks give the probe the page's exceptions and non-GET requests seen so far (oldest first).
type probeHooks struct {
	exceptions    func() []string
	writes        func() []string
	pendingWrites func() int // non-GET requests that have started and not finished
}

// probeWanted says whether the probe runs on this shot: the first viewport of a route, light, without steps and not on a
// modal or anchor variant. The probe changes the page, so it never runs on a shot that other variants share a tab with
// before it is over (see runProbeAfterVariants).
func (o Options) probeWanted(spec ShotSpec) bool {
	if !o.Probe || len(spec.Steps) > 0 || spec.Modal != "" || spec.Lang != "" {
		return false
	}
	if spec.Dark || spec.Mobile || spec.RTL || strings.Contains(spec.URL, "#") {
		return false
	}
	return spec.Variant == "" || (len(o.Viewports) > 0 && spec.Variant == o.Viewports[0].Name)
}

type probeRect struct{ X, Y, W, H float64 }

type probeCell struct {
	surface int
	label   string
	rect    probeRect // relative to the surface's top-left corner
	px, py  float64   // the click that opened the editor, relative to the surface
	value   string
}

type probeItem struct {
	k, surface int
	label      string
}

type prober struct {
	ctx   context.Context
	cl    *cdp.Client
	opts  Options
	hooks probeHooks

	rep        ProbeReport
	cells      []probeCell
	items      []probeItem
	slept      time.Duration
	writeNotes map[string][]string
	writeOrder []string
}

// runProbe runs the edit probe on the page cl shows and stores the result on shot.
func runProbe(ctx context.Context, cl *cdp.Client, opts Options, shot *ShotResult, hooks probeHooks) {
	p := &prober{ctx: ctx, cl: cl, opts: opts, hooks: hooks, writeNotes: map[string][]string{}}
	p.rep.Checks = []ProbeCheck{}
	p.run()
	shot.Probe = &p.rep
	for _, c := range p.rep.Checks {
		if c.Status != "FAIL" && c.Status != "WARN" {
			continue
		}
		shot.Issues = append(shot.Issues, fmt.Sprintf("probe %s: %s", c.Check, c.Detail))
		if c.Status == "FAIL" || shot.Status == "PASS" {
			shot.Status = c.Status
		}
	}
}

func (p *prober) add(target, check, status, detail string) {
	p.rep.Checks = append(p.rep.Checks, ProbeCheck{Target: target, Check: check, Status: status, Detail: detail})
}

// phase runs fn and records what the page threw and which requests it made meanwhile.
func (p *prober) phase(name, target string, fn func()) {
	ex0, wr0 := len(p.hooks.exceptions()), len(p.hooks.writes())
	fn()
	if ex := p.hooks.exceptions(); len(ex) > ex0 {
		msg := strings.Join(strings.Fields(ex[ex0]), " ")
		p.add(target, "script exception", "FAIL", fmt.Sprintf("script exception during %s: %s", name, truncateProbe(msg, 100)))
	}
	// What discovery writes is noise (every click may save); only the checks' writes are worth a note.
	if wr := p.hooks.writes(); len(wr) > wr0 && name != "discovery" {
		if _, ok := p.writeNotes[name]; !ok {
			p.writeOrder = append(p.writeOrder, name)
		}
		p.writeNotes[name] = append(p.writeNotes[name], wr[wr0:]...)
	}
}

func truncateProbe(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// sleep waits ms milliseconds and counts it against the page's budget.
func (p *prober) sleep(ms int) {
	d := time.Duration(ms) * time.Millisecond
	p.slept += d
	select {
	case <-time.After(d):
	case <-p.ctx.Done():
	}
}

// afford says whether d more of waiting fits the budget (the discovery part of it, while discovering).
func (p *prober) afford(d time.Duration, limit time.Duration) bool { return p.slept+d <= limit }

func (p *prober) evalRaw(expr string, out any) error {
	raw, err := p.cl.Call(p.ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true})
	if err != nil {
		return err
	}
	var wrap struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return err
	}
	if wrap.ExceptionDetails != nil {
		return fmt.Errorf("js exception: %s", wrap.ExceptionDetails.Text)
	}
	if out == nil || wrap.Result.Value == "" {
		return nil
	}
	return json.Unmarshal([]byte(wrap.Result.Value), out)
}

// call runs a function of the page-side helpers and decodes its JSON result into out.
func (p *prober) call(fn string, out any) error {
	return p.evalRaw("(() => {"+probeJS+"\nreturn JSON.stringify("+fn+"); })()", out)
}

func (p *prober) key(combo string) {
	_ = dispatchKeyCombo(p.ctx, p.cl, combo)
}

func (p *prober) typeText(text string) {
	for _, r := range text {
		_ = dispatchKeyCombo(p.ctx, p.cl, string(r))
	}
}

type probeFrame struct {
	Rect struct{ X, Y, W, H float64 } `json:"rect"`
	Vw   float64                      `json:"vw"`
	Vh   float64                      `json:"vh"`
	Sx   float64                      `json:"sx"`
	Sy   float64                      `json:"sy"`
}

// focus scrolls surface si to the middle of the screen and returns where it is.
func (p *prober) focus(si int) (probeFrame, bool) {
	var f *probeFrame
	if err := p.call(fmt.Sprintf("__lp.focusSurface(%d)", si), &f); err != nil || f == nil {
		return probeFrame{}, false
	}
	return *f, true
}

type probeEditor struct {
	X, Y, W, H float64
	Value      string
}

func (p *prober) editor(si int, near *probeRect) *probeEditor {
	arg := "null"
	if near != nil {
		b, _ := json.Marshal(map[string]float64{"x": near.X, "y": near.Y, "w": near.W, "h": near.H})
		arg = string(b)
	}
	var e *probeEditor
	_ = p.call(fmt.Sprintf("__lp.editor(%d, %s)", si, arg), &e)
	return e
}

func (p *prober) click(x, y float64, action string) {
	_ = dispatchClick(p.ctx, p.cl, point{X: x, Y: y}, action)
}

// cellPoint is the click point of a cell on the screen now (after the surface was brought into view).
func (p *prober) cellPoint(c probeCell) (x, y float64, rect probeRect, ok bool) {
	f, ok := p.focus(c.surface)
	if !ok {
		return 0, 0, probeRect{}, false
	}
	return f.Rect.X + c.px, f.Rect.Y + c.py, probeRect{f.Rect.X + c.rect.X, f.Rect.Y + c.rect.Y, c.rect.W, c.rect.H}, true
}

// openEditor clicks the cell and presses F2, then returns the edit field that appeared.
func (p *prober) openEditor(c probeCell) (*probeEditor, bool) {
	x, y, near, ok := p.cellPoint(c)
	if !ok {
		return nil, false
	}
	p.click(x, y, "click")
	p.sleep(60)
	p.key("F2")
	p.sleep(90)
	return p.editor(c.surface, &near), true
}

// read returns the value a cell's editor shows (click, F2, read, Esc). ok is false when no editor appeared.
func (p *prober) read(c probeCell) (string, bool) {
	e, ok := p.openEditor(c)
	p.key("Escape")
	p.sleep(100)
	if !ok || e == nil {
		return "", false
	}
	return e.Value, true
}

// clickCell selects the cell again without opening an editor.
func (p *prober) clickCell(c probeCell) bool {
	x, y, _, ok := p.cellPoint(c)
	if !ok {
		return false
	}
	p.click(x, y, "click")
	p.sleep(60)
	return true
}

func (p *prober) run() {
	p.phase("discovery", "page", p.discover)
	if p.rep.Surfaces == 0 {
		return
	}
	p.rep.Cells, p.rep.Items = len(p.cells), len(p.items)

	for i, c := range p.cells {
		target := cellTarget(i, c)
		p.phase("cancel typing", target, func() { p.cancelTyping(target, c) })
	}
	for i, c := range p.cells {
		if i >= probeIMECells {
			break
		}
		target := cellTarget(i, c)
		p.phase("ime confirm", target, func() { p.imeConfirm(target, c) })
	}
	for _, it := range p.items {
		target := fmt.Sprintf("item %q", it.label)
		p.phase("drag cancel", target, func() { p.dragCancel(target, it) })
	}
	for _, it := range p.items {
		target := fmt.Sprintf("item %q", it.label)
		p.phase("context menu", target, func() { p.contextMenu(target, &it, nil) })
	}
	for i, c := range p.cells {
		if i >= probeMenuCells {
			break
		}
		target := cellTarget(i, c)
		p.phase("context menu", target, func() { p.contextMenu(target, nil, &c) })
	}
	for i, it := range p.items {
		if i >= probeDialogItems {
			break
		}
		target := fmt.Sprintf("item %q", it.label)
		p.phase("open and cancel", target, func() { p.openCancel(target, it) })
	}
	for si := 0; si < p.rep.Surfaces; si++ {
		it, ok := p.firstItem(si)
		if !ok {
			continue
		}
		target := fmt.Sprintf("surface %d", si+1)
		p.phase("create and cancel", target, func() { p.createCancel(target, it) })
		p.phase("drag create cancel", target, func() { p.dragCreateCancel(target, it) })
	}
	for i, c := range p.cells {
		if i >= probeArrowCells {
			break
		}
		target := cellTarget(i, c)
		p.phase("arrow keys", target, func() { p.arrowKeys(target, c) })
	}
	if p.opts.ProbeCommit {
		for i, c := range p.cells {
			if i >= probeCommitCells {
				break
			}
			target := cellTarget(i, c)
			p.phase("commit and undo", target, func() { p.commitUndo(target, c) })
			p.phase("tab moves", target, func() { p.tabMoves(target, c) })
			p.phase("delete and undo", target, func() { p.deleteUndo(target, c) })
		}
		for i, c := range p.cells {
			if i >= probeClickAwayCells {
				break
			}
			target := cellTarget(i, c)
			p.phase("click away", target, func() { p.clickAway(target, c) })
		}
		for i, c := range p.cells {
			if i >= probePasteCells {
				break
			}
			target := cellTarget(i, c)
			p.phase("paste and undo", target, func() { p.pasteUndo(target, c) })
		}
	}
	p.phase("final state", "page", func() {
		p.key("Escape")
		p.sleep(150)
		if p.cellEditorOpen() {
			p.add("page", "final state", "FAIL", "an editor stayed open")
		}
	})
	for _, name := range p.writeOrder {
		list := p.writeNotes[name]
		seen := map[string]bool{}
		var uniq []string
		for _, w := range list {
			if !seen[w] {
				seen[w] = true
				uniq = append(uniq, w)
			}
		}
		shown := uniq
		if len(shown) > 3 {
			shown = shown[:3]
		}
		more := ""
		if len(uniq) > len(shown) {
			more = fmt.Sprintf(" (+%d more)", len(uniq)-len(shown))
		}
		p.add("page", "write requests", "NOTE", fmt.Sprintf("%d write request(s) during %s: %s%s", len(list), name, strings.Join(shown, ", "), more))
	}
}

// cellEditorOpen says whether an edit field is showing where one of the cells the probe found opened its editor. Fields
// that are always there (a plain input in a grid) and focus on them do not count; without cells nothing can stay open.
func (p *prober) cellEditorOpen() bool {
	done := map[int]bool{}
	for _, c := range p.cells {
		if done[c.surface] {
			continue
		}
		done[c.surface] = true
		f, ok := p.focus(c.surface)
		if !ok {
			continue
		}
		e := p.editor(c.surface, nil)
		if e == nil {
			continue
		}
		for _, k := range p.cells {
			if k.surface == c.surface && abs(e.X-(f.Rect.X+k.rect.X)) < 3 && abs(e.Y-(f.Rect.Y+k.rect.Y)) < 3 {
				return true
			}
		}
	}
	return false
}

func cellTarget(i int, c probeCell) string {
	if c.value == "" {
		return fmt.Sprintf("cell %d", i+1)
	}
	return fmt.Sprintf("cell %d %q", i+1, truncateProbe(c.value, 24))
}

// ---- discovery -----------------------------------------------------------------------------------------------------

func (p *prober) discover() {
	var surfaces []struct{ I int }
	if err := p.call("__lp.findSurfaces()", &surfaces); err != nil {
		p.add("page", "discovery", "NOTE", "probe not run: "+err.Error())
		return
	}
	p.rep.Surfaces = len(surfaces)
	_ = p.call("__lp.snapshotEditors()", nil)
	for _, s := range surfaces {
		if len(p.cells) < probeMaxCells {
			p.discoverCells(s.I)
		}
		p.discoverItems(s.I)
	}
	p.closeLeftoverDialogs()
}

// closeLeftoverDialogs closes dialogs that a double click of the discovery opened and left behind, so that the checks start
// from a page without them.
func (p *prober) closeLeftoverDialogs() {
	for i := 0; i < 3; i++ {
		var dlg *struct{ Label string }
		if err := p.call("__lp.leftoverDialog()", &dlg); err != nil || dlg == nil {
			return
		}
		p.key("Escape")
		p.sleep(300)
		if open := p.dialogOpen(); open {
			p.clickCloseButton()
		}
	}
}

func (p *prober) discoverItems(si int) {
	if _, ok := p.focus(si); !ok {
		return
	}
	var found []struct {
		K     int
		Label string
	}
	if err := p.call(fmt.Sprintf("__lp.findItems(%d)", si), &found); err != nil {
		return
	}
	for _, f := range found {
		p.items = append(p.items, probeItem{k: f.K, surface: si, label: f.Label})
	}
}

// discoverCells clicks over the surface in a grid. A click that leaves a text field focused is followed by F2; when an
// edit field shows over the surface, the spot is an editable cell. Esc always follows. Enter is never tried: it commits.
func (p *prober) discoverCells(si int) {
	const cols, rows = 8, 7
	clicks := 0
	found := 0
	known := func(x, y float64, f probeFrame) bool {
		for _, c := range p.cells {
			if c.surface != si {
				continue
			}
			ax, ay := f.Rect.X+c.rect.X, f.Rect.Y+c.rect.Y
			if x >= ax && x <= ax+c.rect.W && y >= ay && y <= ay+c.rect.H {
				return true
			}
		}
		return false
	}
	try := func(x, y float64, f probeFrame, double bool) {
		action := "click"
		if double {
			action = "dblclick"
		}
		// A field that is already there under the click (a plain form input in a grid) is not an editor the click opens.
		var fieldThere bool
		_ = p.call(fmt.Sprintf("__lp.inputAt(%v, %v)", x, y), &fieldThere)
		if fieldThere {
			return
		}
		p.click(x, y, action)
		clicks++
		p.sleep(40)
		var active bool
		_ = p.call("__lp.activeEditable()", &active)
		if !active {
			if double {
				p.key("Escape") // a double click may have opened a dialog
				p.sleep(40)
			}
			return
		}
		if !double {
			p.key("F2")
			p.sleep(90)
		}
		ed := p.editor(si, nil)
		p.key("Escape")
		p.sleep(120)
		// An edit field that Esc does not take away is a plain input that is always there, not an editor of a cell.
		if ed != nil {
			if again := p.editor(si, &probeRect{ed.X, ed.Y, ed.W, ed.H}); again != nil && abs(again.X-ed.X) < 2 && abs(again.Y-ed.Y) < 2 {
				return
			}
		}
		// An edit field that is elsewhere (a search box in the page's toolbar that happens to take focus) is not this spot's editor.
		if ed == nil || x < ed.X-8 || x > ed.X+ed.W+8 || y < ed.Y-8 || y > ed.Y+ed.H+8 {
			return
		}
		rect := probeRect{ed.X - f.Rect.X, ed.Y - f.Rect.Y, ed.W, ed.H}
		for _, c := range p.cells {
			if c.surface == si && abs(c.rect.X-rect.X) < 2 && abs(c.rect.Y-rect.Y) < 2 {
				return
			}
		}
		p.cells = append(p.cells, probeCell{surface: si, rect: rect, px: x - f.Rect.X, py: y - f.Rect.Y, value: ed.Value})
		found++
	}
	grid := func(c, r int, double bool) bool {
		if clicks >= probeMaxClicks || len(p.cells) >= probeMaxCells || !p.afford(300*time.Millisecond, probeDiscoveryBudget) {
			return false
		}
		f, ok := p.focus(si)
		if !ok {
			return false
		}
		x0, y0 := max(f.Rect.X, 0), max(f.Rect.Y, 0)
		x1, y1 := min(f.Rect.X+f.Rect.W, f.Vw), min(f.Rect.Y+f.Rect.H, f.Vh)
		if x1-x0 < 20 || y1-y0 < 20 {
			return false
		}
		x := x0 + (x1-x0)*(float64(c)+0.5)/cols
		y := y0 + (y1-y0)*(float64(r)+0.5)/rows
		if !known(x, y, f) {
			try(x, y, f, double)
		}
		return true
	}
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if !grid(c, r, false) {
				return
			}
		}
	}
	if found > 0 {
		return
	}
	// Nothing opened with a click and F2: some editors only start on a double click.
	for r := 0; r < rows; r += 2 {
		for c := 0; c < cols; c += 2 {
			if !grid(c, r, true) {
				return
			}
		}
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// ---- checks --------------------------------------------------------------------------------------------------------

// affordCheck records a SKIP and returns false when the check's waits no longer fit the budget.
func (p *prober) affordCheck(target, check string, est time.Duration) bool {
	budget := p.opts.probeBudget()
	if p.afford(est, budget) {
		return true
	}
	p.add(target, check, "SKIP", fmt.Sprintf("probe time budget (%d s) reached", int(budget.Seconds())))
	return false
}

func (p *prober) cancelTyping(target string, c probeCell) {
	const check = "cancel typing"
	if !p.affordCheck(target, check, 1200*time.Millisecond) {
		return
	}
	before, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open again")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	p.typeText("q7")
	p.sleep(120)
	if p.editor(c.surface, nil) == nil {
		p.key("Escape")
		p.sleep(100)
		p.add(target, check, "SKIP", "typing did not open an editor")
		return
	}
	p.key("Escape")
	p.sleep(150)
	after, ok := p.read(c)
	switch {
	case !ok:
		p.add(target, check, "SKIP", "the cell's editor did not open after Esc")
	case after != before:
		p.add(target, check, "FAIL", fmt.Sprintf("Esc kept the typed text: %q -> %q", before, after))
	default:
		p.add(target, check, "PASS", "")
	}
}

type probeNode struct {
	Label string
	Attrs map[string]string
}

func (p *prober) signature(k int) ([]probeNode, bool) {
	var sig []probeNode
	if err := p.call(fmt.Sprintf("__lp.signature(%d)", k), &sig); err != nil || sig == nil {
		return nil, false
	}
	return sig, true
}

// diffSignature says what differs between two signatures of an item layer ("" when nothing does).
func diffSignature(a, b []probeNode) (label, change string) {
	if len(a) != len(b) {
		return "", fmt.Sprintf("the number of items changed %d -> %d", len(a), len(b))
	}
	for i := range a {
		keys := map[string]bool{}
		for k := range a[i].Attrs {
			keys[k] = true
		}
		for k := range b[i].Attrs {
			keys[k] = true
		}
		var names []string
		for k := range keys {
			if a[i].Attrs[k] != b[i].Attrs[k] {
				names = append(names, k)
			}
		}
		if len(names) == 0 {
			continue
		}
		sort.Strings(names)
		k := names[0]
		change = fmt.Sprintf("%s %s -> %s", k, truncateProbe(a[i].Attrs[k], 40), truncateProbe(b[i].Attrs[k], 40))
		if len(names) > 1 {
			change += fmt.Sprintf(" (+%d more)", len(names)-1)
		}
		return a[i].Label, change
	}
	return "", ""
}

func (p *prober) mouse(typ string, x, y float64, pressed bool) {
	params := map[string]any{"type": typ, "x": x, "y": y}
	switch {
	case typ == "mousePressed":
		params["button"], params["buttons"], params["clickCount"] = "left", 1, 1
	case typ == "mouseReleased":
		params["button"], params["buttons"], params["clickCount"] = "left", 0, 1
	case pressed:
		params["button"], params["buttons"] = "left", 1
	}
	_, _ = p.cl.Call(p.ctx, "Input.dispatchMouseEvent", params)
}

// itemPoint is the click point of an item on the screen now. An item that is off screen is brought into view first
// (scrollIntoView, or the scrollable elements around the surface when the item's layer does not follow it); it must then
// lie inside the visible part of its surface with the surface or its own layer on top.
func (p *prober) itemPoint(it probeItem) (probeFrame, point, bool) {
	f, ok := p.focus(it.surface)
	if !ok {
		return f, point{}, false
	}
	var pt *point
	if err := p.call(fmt.Sprintf("__lp.itemPoint(%d, false)", it.k), &pt); err == nil && pt != nil {
		return f, *pt, true
	}
	var revealed bool
	if err := p.call(fmt.Sprintf("__lp.revealItem(%d)", it.k), &revealed); err != nil {
		return f, point{}, false
	}
	p.sleep(150)
	pt = nil
	if err := p.call(fmt.Sprintf("__lp.itemPoint(%d, true)", it.k), &pt); err != nil || pt == nil {
		return f, point{}, false
	}
	var fr *probeFrame
	if err := p.call(fmt.Sprintf("__lp.frame(%d)", it.surface), &fr); err != nil || fr == nil {
		return f, point{}, false
	}
	return *fr, *pt, true
}

// firstItem is the first item found on surface si.
func (p *prober) firstItem(si int) (probeItem, bool) {
	for _, it := range p.items {
		if it.surface == si {
			return it, true
		}
	}
	return probeItem{}, false
}

// surfaceHash is a hash of the surface's pixels on screen. It only says that something was drawn differently (a drag
// began); it never says that something was restored, because selection frames and clocks change pixels too.
func (p *prober) surfaceHash(f probeFrame) string {
	x0, y0 := max(f.Rect.X, 0), max(f.Rect.Y, 0)
	x1, y1 := min(f.Rect.X+f.Rect.W, f.Vw), min(f.Rect.Y+f.Rect.H, f.Vh)
	if x1-x0 < 4 || y1-y0 < 4 {
		return ""
	}
	// The clip is in document coordinates.
	raw, err := p.cl.Call(p.ctx, "Page.captureScreenshot", map[string]any{
		"format": "png",
		"clip":   map[string]any{"x": x0 + f.Sx, "y": y0 + f.Sy, "width": x1 - x0, "height": y1 - y0, "scale": 1},
	})
	if err != nil {
		return ""
	}
	var wrap struct{ Data string }
	if json.Unmarshal(raw, &wrap) != nil || wrap.Data == "" {
		return ""
	}
	sum := sha1.Sum([]byte(wrap.Data))
	return hex.EncodeToString(sum[:])
}

// settleAfterRelease waits for what a mouse release can set going: a short while for a late handler to start a request,
// then for the requests that are not finished (up to 3 s in all) and a little longer for the page to apply the answer.
func (p *prober) settleAfterRelease() {
	wrote := 0
	if p.hooks.writes != nil {
		wrote = len(p.hooks.writes())
	}
	p.sleep(600)
	if p.hooks.pendingWrites != nil {
		for waited := 0; waited < 2100 && p.hooks.pendingWrites() > 0; waited += 50 {
			p.sleep(50)
		}
	}
	if p.hooks.writes != nil && len(p.hooks.writes()) > wrote {
		p.sleep(300)
	}
}

func (p *prober) dragCancel(target string, it probeItem) {
	const check = "drag cancel"
	if !p.affordCheck(target, check, 4500*time.Millisecond) {
		return
	}
	f, from, ok := p.itemPoint(it)
	if !ok {
		p.add(target, check, "SKIP", "item is not on screen")
		return
	}
	before, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer not found")
		return
	}
	hashBefore := p.surfaceHash(f)
	to := point{X: from.X + 90, Y: from.Y + 36}
	p.mouse("mouseMoved", from.X, from.Y, false)
	p.mouse("mousePressed", from.X, from.Y, true)
	for i := 1; i <= 8; i++ {
		t := float64(i) / 8
		p.mouse("mouseMoved", from.X+(to.X-from.X)*t, from.Y+(to.Y-from.Y)*t, true)
		p.sleep(12)
	}
	p.sleep(250)
	during, _ := p.signature(it.k)
	// The drag began when the layer changed, or, for parts that draw a drag only on the canvas, when the pixels did.
	_, layerMoved := diffSignature(before, during)
	began := layerMoved != "" || (hashBefore != "" && p.surfaceHash(f) != hashBefore)
	p.key("Escape")
	p.mouse("mouseReleased", to.X, to.Y, true)
	p.settleAfterRelease()
	after, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer disappeared")
		return
	}
	if label, change := diffSignature(before, after); change != "" {
		if label == "" {
			p.add(target, check, "FAIL", "Esc during a drag did not restore the layer: "+change)
		} else {
			p.add(target, check, "FAIL", fmt.Sprintf("Esc during a drag did not restore %q: %s", label, change))
		}
		return
	}
	if !began {
		p.add(target, check, "SKIP", "the item did not change while it was dragged")
		return
	}
	p.add(target, check, "PASS", "")
}

func (p *prober) contextMenu(target string, it *probeItem, c *probeCell) {
	const check = "context menu"
	if !p.affordCheck(target, check, 900*time.Millisecond) {
		return
	}
	var x, y float64
	var before []probeNode
	if it != nil {
		_, pt, ok := p.itemPoint(*it)
		if !ok {
			p.add(target, check, "SKIP", "item is not on screen")
			return
		}
		x, y = pt.X, pt.Y
		before, _ = p.signature(it.k)
	} else {
		cx, cy, _, ok := p.cellPoint(*c)
		if !ok {
			p.add(target, check, "SKIP", "surface not found")
			return
		}
		x, y = cx, cy
	}
	_ = p.call("__lp.markOpen()", nil)
	p.click(x, y, "right_click")
	p.sleep(450)
	var menu *struct{ Label string }
	_ = p.call("__lp.findMenu()", &menu)
	if menu == nil {
		p.key("Escape")
		p.sleep(100)
		p.add(target, check, "SKIP", "no menu opened")
		return
	}
	p.key("Escape")
	p.sleep(350)
	var st struct {
		Open   bool
		Active string
	}
	_ = p.call("__lp.menuState()", &st)
	failed := false
	if st.Open {
		failed = true
		p.add(target, check, "FAIL", menu.Label+" stayed open after Esc")
		p.key("Escape")
		p.sleep(100)
	} else if st.Active == "body" {
		p.add(target, check, "WARN", "focus was lost after the menu closed")
		failed = true
	}
	if it != nil && before != nil {
		if after, ok := p.signature(it.k); ok {
			if label, change := diffSignature(before, after); change != "" {
				failed = true
				if label == "" {
					p.add(target, check, "FAIL", "the context menu changed the layer: "+change)
				} else {
					p.add(target, check, "FAIL", fmt.Sprintf("the context menu changed %q: %s", label, change))
				}
			}
		}
	}
	if !failed {
		p.add(target, check, "PASS", "")
	}
}

func undoKeys() []string {
	if runtime.GOOS == "darwin" {
		return []string{"Meta+Z", "Control+Z"}
	}
	return []string{"Control+Z", "Meta+Z"}
}

func (p *prober) commitUndo(target string, c probeCell) {
	const check = "commit and undo"
	if !p.affordCheck(target, check, 2200*time.Millisecond) {
		return
	}
	a, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	p.typeText("q7")
	p.sleep(120)
	if p.editor(c.surface, nil) == nil {
		p.key("Escape")
		p.sleep(100)
		p.add(target, check, "SKIP", "typing did not open an editor")
		return
	}
	p.key("Enter")
	p.sleep(200)
	b, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open after Enter")
		return
	}
	if b == a {
		p.add(target, check, "NOTE", "Enter did not change the value (validation or read-only?)")
		return
	}
	cval, ok := p.tryUndo(c, b)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open after undo")
		return
	}
	if cval == a {
		p.add(target, check, "PASS", "")
		return
	}
	p.add(target, check, "FAIL", fmt.Sprintf("undo did not restore: %q -> %q -> %q", a, b, cval))
	p.restore(c, a)
}

// tryUndo presses the undo shortcut on the cell and reads it. When the value is still b it tries the other platform's
// shortcut too. ok is false when the cell could not be read.
func (p *prober) tryUndo(c probeCell, b string) (string, bool) {
	var cval string
	var ok bool
	for i, combo := range undoKeys() {
		if i > 0 && cval != b {
			break // the first key already changed the value
		}
		p.clickCell(c)
		p.key(combo)
		p.sleep(200)
		if cval, ok = p.read(c); !ok {
			return "", false
		}
	}
	return cval, true
}

// imeConfirm types through an IME composition and presses the Enter that confirms the conversion: the cell must stay in
// edit mode, keep the converted text, and Esc must still cancel.
func (p *prober) imeConfirm(target string, c probeCell) {
	const check = "ime confirm"
	if !p.affordCheck(target, check, 1800*time.Millisecond) {
		return
	}
	a, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	_, _ = p.cl.Call(p.ctx, "Input.imeSetComposition", map[string]any{"text": "にほん", "selectionStart": 3, "selectionEnd": 3})
	p.sleep(150)
	if p.editor(c.surface, nil) == nil {
		p.key("Escape")
		p.sleep(100)
		p.add(target, check, "SKIP", "typing through an IME did not open the editor")
		return
	}
	const committed = "the Enter that confirms an IME conversion committed the cell"
	enter := map[string]any{"key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13}
	down := map[string]any{"type": "rawKeyDown"}
	up := map[string]any{"type": "keyUp"}
	for k, v := range enter {
		down[k], up[k] = v, v
	}
	_, _ = p.cl.Call(p.ctx, "Input.dispatchKeyEvent", down)
	p.sleep(100)
	if p.editor(c.surface, nil) == nil {
		p.add(target, check, "FAIL", committed)
		return
	}
	_, _ = p.cl.Call(p.ctx, "Input.insertText", map[string]any{"text": "日本"})
	_, _ = p.cl.Call(p.ctx, "Input.dispatchKeyEvent", up)
	p.sleep(200)
	e := p.editor(c.surface, nil)
	switch {
	case e == nil:
		p.add(target, check, "FAIL", committed)
		return
	case !strings.Contains(e.Value, "日本"):
		p.key("Escape")
		p.sleep(100)
		p.add(target, check, "FAIL", fmt.Sprintf("the confirmed IME text was lost: editor has %q", e.Value))
		return
	}
	p.key("Escape")
	p.sleep(150)
	after, ok := p.read(c)
	switch {
	case !ok:
		p.add(target, check, "SKIP", "the cell's editor did not open after Esc")
	case after != a:
		p.add(target, check, "FAIL", fmt.Sprintf("Esc after an IME conversion kept the text: %q -> %q", a, after))
	default:
		p.add(target, check, "PASS", "")
	}
}

// tabMoves checks that Tab leaves the cell for another one and does not change the value it leaves.
func (p *prober) tabMoves(target string, c probeCell) {
	const check = "tab moves"
	if !p.affordCheck(target, check, 1200*time.Millisecond) {
		return
	}
	a, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	p.key("Tab")
	p.sleep(100)
	p.key("F2")
	p.sleep(90)
	_, _, here, _ := p.cellPoint(c)
	e := p.editor(c.surface, nil)
	p.key("Escape")
	p.sleep(100)
	if e == nil {
		// The last column of a row may leave the table.
		p.add(target, check, "SKIP", "no editor opened after Tab")
		return
	}
	after, ok := p.read(c)
	switch {
	case ok && after != a:
		p.add(target, check, "FAIL", "Tab changed the value")
	case abs(e.X-here.X) < 2 && abs(e.Y-here.Y) < 2:
		p.add(target, check, "WARN", "Tab did not move to another cell")
	default:
		p.add(target, check, "PASS", "")
	}
}

// deleteUndo clears the cell with Delete and undoes it.
func (p *prober) deleteUndo(target string, c probeCell) {
	const check = "delete and undo"
	if !p.affordCheck(target, check, 2200*time.Millisecond) {
		return
	}
	a, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	p.key("Delete")
	p.sleep(250)
	b, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open after Delete")
		return
	}
	if b == a {
		p.add(target, check, "SKIP", "Delete did not clear the cell")
		return
	}
	cval, ok := p.tryUndo(c, b)
	switch {
	case !ok:
		p.add(target, check, "SKIP", "the cell's editor did not open after undo")
	case cval == a:
		p.add(target, check, "PASS", "")
	default:
		p.add(target, check, "FAIL", fmt.Sprintf("undo did not restore after Delete: %q -> %q -> %q", a, b, cval))
		p.restore(c, a)
	}
}

// restore types the original value back into a cell, as well as it can.
func (p *prober) restore(c probeCell, value string) {
	if _, ok := p.openEditor(c); !ok {
		return
	}
	_ = p.evalRaw(`(() => { const a = document.activeElement; if (a && a.select) a.select(); })()`, nil)
	if value == "" {
		p.key("Backspace")
	} else {
		_, _ = p.cl.Call(p.ctx, "Input.insertText", map[string]any{"text": value})
	}
	p.sleep(60)
	p.key("Enter")
	p.sleep(150)
}

// probeWriteTarget turns a request URL into "METHOD /path" for the write notes.
func probeWriteTarget(method, raw string) string {
	path := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		path = u.Path
	}
	return method + " " + path
}

// ---- dialogs, empty slots, arrow keys, click away, paste ---------------------------------------------------------------

func (p *prober) dialogOpen() bool {
	var open bool
	_ = p.call("__lp.dialogOpen()", &open)
	return open
}

func (p *prober) clickCloseButton() {
	var pt *point
	if err := p.call("__lp.closeButton()", &pt); err != nil || pt == nil {
		return
	}
	p.click(pt.X, pt.Y, "click")
	p.sleep(300)
}

// opened is what a double click brought up: a dialog (dlg) or an edit field over the surface.
func (p *prober) opened(si int) (dlg *struct{ Label string }, editor bool) {
	_ = p.call("__lp.findDialog()", &dlg)
	if dlg != nil {
		return dlg, false
	}
	return nil, p.editor(si, nil) != nil
}

// closeOpened closes what a double click opened with Esc, and records a FAIL when it stayed open. A dialog that ignores Esc
// is then closed with a second Esc or its own close or cancel button, so that the checks after this one start clean.
// It returns whether a FAIL was recorded.
func (p *prober) closeOpened(target, check string, si int, dlg *struct{ Label string }) bool {
	p.key("Escape")
	if dlg == nil {
		p.sleep(150)
		if p.editor(si, nil) == nil {
			return false
		}
		p.add(target, check, "FAIL", "the editor stayed open after Esc")
		p.key("Escape")
		p.sleep(100)
		return true
	}
	p.sleep(500)
	if !p.dialogOpen() {
		return false
	}
	p.add(target, check, "FAIL", dlg.Label+" stayed open after Esc")
	p.key("Escape")
	p.sleep(300)
	if p.dialogOpen() {
		p.clickCloseButton()
	}
	return true
}

// layerChange compares two signatures of an item layer and records a FAIL that starts with what happened (prefix).
func (p *prober) layerChange(target, check, what string, before, after []probeNode) bool {
	label, change := diffSignature(before, after)
	if change == "" {
		return false
	}
	if label == "" {
		p.add(target, check, "FAIL", what+" changed the layer: "+change)
	} else {
		p.add(target, check, "FAIL", fmt.Sprintf("%s changed %q: %s", what, label, change))
	}
	return true
}

// openCancel double clicks an item, which usually opens a dialog or an inline editor, and cancels it with Esc: the dialog
// must close and the item must be as it was.
func (p *prober) openCancel(target string, it probeItem) {
	const check = "open and cancel"
	if !p.affordCheck(target, check, 1800*time.Millisecond) {
		return
	}
	_, pt, ok := p.itemPoint(it)
	if !ok {
		p.add(target, check, "SKIP", "item is not on screen")
		return
	}
	before, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer not found")
		return
	}
	_ = p.call("__lp.markDialogs()", nil)
	p.click(pt.X, pt.Y, "dblclick")
	p.sleep(500)
	dlg, editor := p.opened(it.surface)
	if dlg == nil && !editor {
		p.add(target, check, "SKIP", "double click opened nothing")
		return
	}
	failed := p.closeOpened(target, check, it.surface, dlg)
	after, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer disappeared")
		return
	}
	what := "opening and cancelling the dialog"
	if dlg == nil {
		what = "opening and cancelling the editor"
	}
	if label, change := diffSignature(before, after); change != "" {
		failed = true
		if label == "" {
			p.add(target, check, "FAIL", what+" changed the layer: "+change)
		} else {
			p.add(target, check, "FAIL", fmt.Sprintf("%s changed %q: %s", what, label, change))
		}
	}
	if !failed {
		p.add(target, check, "PASS", "")
	}
}

// emptyPoint finds a point on surface si that no item covers, with span pixels free to its right.
func (p *prober) emptyPoint(si int, span int) (point, probeFrame, bool) {
	f, ok := p.focus(si)
	if !ok {
		return point{}, f, false
	}
	var pt *point
	if err := p.call(fmt.Sprintf("__lp.emptyPoint(%d, %d)", si, span), &pt); err != nil || pt == nil {
		return point{}, f, false
	}
	return *pt, f, true
}

// createdItems records a FAIL when the layer has more items than before, or has changed in another way.
func (p *prober) createdItems(target, check, what string, before, after []probeNode) bool {
	if len(after) > len(before) {
		p.add(target, check, "FAIL", fmt.Sprintf("%s created an item: %d -> %d items", what, len(before), len(after)))
		return true
	}
	return p.layerChange(target, check, what, before, after)
}

// createCancel double clicks an empty slot of a schedule (which usually opens a "new item" dialog) and cancels it with
// Esc: nothing may be created.
func (p *prober) createCancel(target string, it probeItem) {
	const check = "create and cancel"
	if !p.affordCheck(target, check, 3000*time.Millisecond) {
		return
	}
	pt, _, ok := p.emptyPoint(it.surface, 0)
	if !ok {
		p.add(target, check, "SKIP", "no empty slot found")
		return
	}
	before, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer not found")
		return
	}
	_ = p.call("__lp.markDialogs()", nil)
	p.click(pt.X, pt.Y, "dblclick")
	p.sleep(500)
	dlg, editor := p.opened(it.surface)
	if dlg == nil && !editor {
		p.settleAfterRelease()
		after, ok := p.signature(it.k)
		if ok {
			if _, change := diffSignature(before, after); change != "" {
				p.add(target, check, "NOTE", fmt.Sprintf("a double click on an empty slot changed the layer without opening anything: %s", change))
				return
			}
		}
		p.add(target, check, "SKIP", "double click on an empty slot did nothing")
		return
	}
	failed := p.closeOpened(target, check, it.surface, dlg)
	p.settleAfterRelease()
	after, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer disappeared")
		return
	}
	if p.createdItems(target, check, "a cancelled double click", before, after) {
		failed = true
	}
	if !failed {
		p.add(target, check, "PASS", "")
	}
}

// dragCreateCancel drags over an empty slot (which usually draws a range to create an item from) and presses Esc before
// the release: nothing may be created.
func (p *prober) dragCreateCancel(target string, it probeItem) {
	const check = "drag create cancel"
	if !p.affordCheck(target, check, 4500*time.Millisecond) {
		return
	}
	const span = 120
	from, f, ok := p.emptyPoint(it.surface, span+10)
	if !ok {
		p.add(target, check, "SKIP", "no empty slot found")
		return
	}
	before, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer not found")
		return
	}
	hashBefore := p.surfaceHash(f)
	_ = p.call("__lp.markDialogs()", nil)
	to := point{X: from.X + span, Y: from.Y}
	p.mouse("mouseMoved", from.X, from.Y, false)
	p.mouse("mousePressed", from.X, from.Y, true)
	for i := 1; i <= 8; i++ {
		t := float64(i) / 8
		p.mouse("mouseMoved", from.X+(to.X-from.X)*t, from.Y, true)
		p.sleep(12)
	}
	p.sleep(250)
	during, _ := p.signature(it.k)
	_, layerMoved := diffSignature(before, during)
	began := layerMoved != "" || (hashBefore != "" && p.surfaceHash(f) != hashBefore)
	p.key("Escape")
	p.mouse("mouseReleased", to.X, to.Y, true)
	p.settleAfterRelease()
	failed := false
	if dlg, editor := p.opened(it.surface); dlg != nil || editor {
		failed = p.closeOpened(target, check, it.surface, dlg)
		p.sleep(100)
	}
	after, ok := p.signature(it.k)
	if !ok {
		p.add(target, check, "SKIP", "item layer disappeared")
		return
	}
	if p.createdItems(target, check, "a drag cancelled with Esc", before, after) {
		failed = true
	}
	switch {
	case failed:
	case !began:
		p.add(target, check, "SKIP", "dragging on an empty slot showed nothing")
	default:
		p.add(target, check, "PASS", "")
	}
}

// arrowKeys moves the selection one cell right and back left with the arrow keys: an editor opened with F2 must show up on
// the next cell and then on the first again, and the first cell's value must not have changed.
func (p *prober) arrowKeys(target string, c probeCell) {
	const check = "arrow keys"
	if !p.affordCheck(target, check, 2000*time.Millisecond) {
		return
	}
	a, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	_, _, here, _ := p.cellPoint(c)
	p.key("ArrowRight")
	p.sleep(100)
	p.key("F2")
	p.sleep(90)
	right := p.editor(c.surface, nil)
	p.key("Escape")
	p.sleep(100)
	if right == nil || (abs(right.X-here.X) < 2 && abs(right.Y-here.Y) < 2) {
		p.add(target, check, "SKIP", "ArrowRight did not move to another cell with an editor")
		return
	}
	p.key("ArrowLeft")
	p.sleep(100)
	p.key("F2")
	p.sleep(90)
	left := p.editor(c.surface, nil)
	p.key("Escape")
	p.sleep(100)
	failed := false
	if left == nil || abs(left.X-here.X) >= 2 || abs(left.Y-here.Y) >= 2 {
		failed = true
		p.add(target, check, "WARN", "ArrowRight then ArrowLeft did not return to the same cell")
	}
	if after, ok := p.read(c); ok && after != a {
		failed = true
		p.add(target, check, "FAIL", fmt.Sprintf("arrow keys changed the value: %q -> %q", a, after))
		p.restore(c, a)
	}
	if !failed {
		p.add(target, check, "PASS", "")
	}
}

// clickAway types into a cell and clicks on an empty part of the page outside the surface: the editor must close. A part
// that commits the text on the way is fine as long as undo takes it back (a note when it does not).
func (p *prober) clickAway(target string, c probeCell) {
	const check = "click away"
	if !p.affordCheck(target, check, 3000*time.Millisecond) {
		return
	}
	a, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	var away *point
	if err := p.call("__lp.outsidePoint()", &away); err != nil || away == nil {
		p.add(target, check, "SKIP", "no empty spot outside the surface found")
		return
	}
	p.typeText("q7")
	p.sleep(120)
	if p.editor(c.surface, nil) == nil {
		p.key("Escape")
		p.sleep(100)
		p.add(target, check, "SKIP", "typing did not open an editor")
		return
	}
	p.click(away.X, away.Y, "click")
	p.sleep(300)
	stuck := p.editor(c.surface, nil) != nil
	if stuck {
		p.add(target, check, "FAIL", "the editor stayed open after a click outside")
		p.key("Escape")
		p.sleep(150)
	}
	b, ok := p.read(c)
	switch {
	case !ok:
		if !stuck {
			p.add(target, check, "SKIP", "the cell's editor did not open after the click outside")
		}
		return
	case b == a:
		if !stuck {
			p.add(target, check, "PASS", "")
		}
		return
	}
	cval, ok := p.tryUndo(c, b)
	if ok && cval != a {
		p.restore(c, a)
		p.add(target, check, "NOTE", "a click outside committed the text and undo did not restore it")
		return
	}
	if !stuck {
		p.add(target, check, "PASS", "")
	}
}

// paste sends a trusted paste of text to whatever has the focus, the way the paste step of a journey does.
func (p *prober) paste(text string) error {
	if err := p.evalRaw(`(() => { const e = document.activeElement || document.body; e.setAttribute('data-lp-paste', ''); })()`, nil); err != nil {
		return err
	}
	defer p.evalRaw(`document.querySelectorAll('[data-lp-paste]').forEach((e) => e.removeAttribute('data-lp-paste'))`, nil)
	return pasteText(p.ctx, p.cl, manifest.Step{Selector: "[data-lp-paste]", Value: text})
}

// pasteUndo pastes text into a cell and undoes it: the cell must show its old value again.
func (p *prober) pasteUndo(target string, c probeCell) {
	const check = "paste and undo"
	if !p.affordCheck(target, check, 2400*time.Millisecond) {
		return
	}
	a, ok := p.read(c)
	if !ok {
		p.add(target, check, "SKIP", "the cell's editor did not open")
		return
	}
	if !p.clickCell(c) {
		p.add(target, check, "SKIP", "surface not found")
		return
	}
	_ = p.paste("p8")
	p.sleep(300)
	b, ok := p.read(c)
	switch {
	case !ok:
		p.add(target, check, "SKIP", "the cell's editor did not open after the paste")
		return
	case b == a:
		p.add(target, check, "SKIP", "paste did not change the cell")
		return
	}
	cval, ok := p.tryUndo(c, b)
	switch {
	case !ok:
		p.add(target, check, "SKIP", "the cell's editor did not open after undo")
	case cval == a:
		p.add(target, check, "PASS", "")
	default:
		p.add(target, check, "FAIL", fmt.Sprintf("undo did not restore after paste: %q -> %q -> %q", a, b, cval))
		p.restore(c, a)
	}
}
