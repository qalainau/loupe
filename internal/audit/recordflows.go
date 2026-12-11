package audit

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

func (t *journeyTab) recordAssertion(ctx context.Context, st manifest.Step) error {
	sel := jsStr(st.Selector)
	if st.Action == "assert_error_message" {
		return evalStepPromiseJS(ctx, t.cl, fmt.Sprintf(`new Promise(resolve=>{const end=Date.now()+4000;function poll(){const e=document.querySelector(%s),text=e?.innerText?.trim(),expected=%s;if(e?.checkVisibility({opacityProperty:true,visibilityProperty:true,checkOpacity:true,checkVisibilityCSS:true}) && text && (!expected||text.includes(expected)))return resolve('');if(Date.now()>end)return resolve('expected visible validation message'+(expected?' containing '+JSON.stringify(expected):'')+', got '+(!e?'no element for the selector':JSON.stringify((text||'').slice(0,80))+(e.checkVisibility({opacityProperty:true,visibilityProperty:true,checkOpacity:true,checkVisibilityCSS:true})?'':' (not visible)')));setTimeout(poll,30)}poll()})`, sel, jsStr(st.Value)))
	}
	if st.Action == "assert_unique" || st.Action == "require_unique" {
		var n int
		if err := readJS(ctx, t.cl, "document.querySelectorAll("+sel+").length", &n); err != nil {
			return err
		}
		if n != 1 {
			if st.Action == "require_unique" {
				return errRecordIdentity
			}
			return fmt.Errorf("expected one record field, found %d", n)
		}
		return nil
	}
	key := st.Value
	if st.Action == "assert_attachments" {
		key = st.Name
	}
	var values []string
	expr := fmt.Sprintf(`Array.from(document.querySelectorAll(%s),e=>String(%s ? e.getAttribute(%s)??'' : e.textContent.trim()))`, sel, jsStr(key), jsStr(key))
	if err := readJS(ctx, t.cl, expr, &values); err != nil {
		return err
	}
	if st.Action == "assert_attachments" {
		var want []string
		if err := json.Unmarshal([]byte(st.Value), &want); err != nil {
			return err
		}
		if !slices.Equal(values, want) {
			return fmt.Errorf("expected persisted attachments %q, got %q", want, values)
		}
		return nil
	}
	seen := map[string]bool{}
	for _, v := range values {
		if v == "" || seen[v] {
			if st.Action == "assert_record_order" {
				return fmt.Errorf("drag changed or duplicated record identities")
			}
			return errRecordIdentity
		}
		seen[v] = true
	}
	if len(seen) < 2 {
		if st.Action == "assert_record_order" {
			return fmt.Errorf("drag removed records from the list")
		}
		return errRecordIdentity
	}
	if st.Action == "require_record_keys" {
		if !seen[st.Name] || !seen[st.Text] {
			return errRecordIdentity
		}
		return nil
	}
	b, _ := json.Marshal(values)
	id := "order:" + st.Selector + ":" + key
	if st.Action == "remember_record_order" {
		t.originalValues[id] = string(b)
		return nil
	}
	if t.originalValues[id] != string(b) {
		return fmt.Errorf("record order changed: expected %s, got %s", t.originalValues[id], b)
	}
	return nil
}

var errRecordIdentity = fmt.Errorf("unverified: record identity is absent or ambiguous")
var errDragUnobserved = fmt.Errorf("unverified: no active drag was observed")

// Only the two built-in images are accepted. The file remains available until the journey ends.
func attachTestImage(ctx context.Context, cl *cdp.Client, st manifest.Step) (func(), error) {
	if st.Value != "loupe-a.png" && st.Value != "loupe-b.png" {
		return nil, fmt.Errorf("unknown synthetic image %q", st.Value)
	}
	dir, err := os.MkdirTemp("", "loupe-upload-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	path := filepath.Join(dir, st.Value)
	f, err := os.Create(path)
	if err != nil {
		return cleanup, err
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	c := color.RGBA{R: 255, A: 255}
	if st.Value == "loupe-b.png" {
		c = color.RGBA{B: 255, A: 255}
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	err = png.Encode(f, img)
	closeErr := f.Close()
	if err != nil {
		return cleanup, err
	}
	if closeErr != nil {
		return cleanup, closeErr
	}
	raw, err := cl.Call(ctx, "Runtime.evaluate", map[string]any{"expression": fmt.Sprintf(`(()=>{const nodes=document.querySelectorAll(%s);const e=nodes[0];return nodes.length===1&&e?.matches('input[type=file]:enabled')?e:null})()`, jsStr(st.Selector))})
	if err != nil {
		return cleanup, err
	}
	var eval struct {
		Result struct {
			ObjectID string `json:"objectId"`
		}
	}
	if err = json.Unmarshal(raw, &eval); err != nil {
		return cleanup, err
	}
	if eval.Result.ObjectID == "" {
		return cleanup, fmt.Errorf("unique file input unavailable")
	}
	defer cl.Call(ctx, "Runtime.releaseObject", map[string]string{"objectId": eval.Result.ObjectID})
	_, err = cl.Call(ctx, "DOM.setFileInputFiles", map[string]any{"objectId": eval.Result.ObjectID, "files": []string{path}})
	return cleanup, err
}

func cancelRecordDrag(ctx context.Context, cl *cdp.Client, st manifest.Step) error {
	from, err := elementCenter(ctx, cl, st.Selector, "", "")
	if err != nil {
		return err
	}
	visible := fmt.Sprintf(`(()=>{const e=%s&&document.querySelector(%s);return !!e?.getClientRects().length && getComputedStyle(e).visibility!=='hidden'})()`, jsStr(st.Name), jsStr(st.Name))
	if st.Name != "" {
		var already bool
		if err = readJS(ctx, cl, visible, &already); err != nil {
			return err
		}
		if already {
			return errDragUnobserved
		}
	}
	err = evalStepJS(ctx, cl, fmt.Sprintf(`(()=>{const state={started:false};window.__loupeDragProbe=state;const root=document.querySelector(%s);state.listen=e=>{if(root?.contains(e.target)){state.started=true;if(e.type==='dragstart')state.native=true}};for(const t of ['dragstart','gotpointercapture'])document.addEventListener(t,state.listen,true);return ''})()`, jsStr(st.Selector)))
	if err != nil {
		return err
	}
	defer evalStepJS(ctx, cl, `(()=>{const s=window.__loupeDragProbe;if(s)for(const t of ['dragstart','gotpointercapture'])document.removeEventListener(t,s.listen,true);delete window.__loupeDragProbe;return ''})()`)
	pos := from
	mouse := func(kind string, p point, pressed bool) error {
		buttons := 0
		if pressed {
			buttons = 1
		}
		pos = p
		_, err := cl.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": kind, "button": "left", "buttons": buttons, "x": p.X, "y": p.Y, "clickCount": 1})
		return err
	}
	move := func(to point) error {
		start := pos
		for i := 1; i <= 6; i++ {
			f := float64(i) / 6
			if e := mouse("mouseMoved", point{start.X + (to.X-start.X)*f, start.Y + (to.Y-start.Y)*f}, true); e != nil {
				return e
			}
			if e := observeFor(ctx, 12*time.Millisecond); e != nil {
				return e
			}
		}
		return nil
	}
	if err = mouse("mousePressed", from, true); err != nil {
		return err
	}
	released := false
	defer func() {
		if !released {
			_ = mouse("mouseReleased", pos, false)
		}
	}()
	if err = move(point{from.X + 10, from.Y}); err != nil {
		return err
	}
	to, err := elementCenter(ctx, cl, st.ToSelector, "", "")
	if err != nil {
		return err
	}
	if err = move(to); err != nil {
		return err
	}
	var active bool
	if err = readJS(ctx, cl, "!!window.__loupeDragProbe?.started || "+visible, &active); err != nil {
		return err
	}
	if !active {
		return errDragUnobserved
	}
	switch st.Position {
	case "outside":
		outside, err := elementCenter(ctx, cl, st.Value, "", "")
		if err != nil {
			return err
		}
		if err = move(outside); err != nil {
			return err
		}
	case "autoscroll":
		// Measure before moving to the edge. Resolving the edge must not scroll the container.
		var edge struct{ X, Y, Top float64 }
		if err = readJS(ctx, cl, fmt.Sprintf(`(()=>{const e=document.querySelector(%s),r=e.getBoundingClientRect();return {X:(r.left+r.right)/2,Y:Math.min(innerHeight,r.bottom)-4,Top:e.scrollTop}})()`, jsStr(st.Value)), &edge); err != nil {
			return err
		}
		if err = move(point{edge.X, edge.Y}); err != nil {
			return err
		}
		if err = evalStepPromiseJS(ctx, cl, fmt.Sprintf(`new Promise(resolve=>{const end=Date.now()+2000;function poll(){if(document.querySelector(%s).scrollTop!==%f)return resolve('');if(Date.now()>end)return resolve('drag did not autoscroll');setTimeout(poll,20)}poll()})`, jsStr(st.Value), edge.Top)); err != nil {
			return err
		}
		fallthrough
	case "escape":
		var native bool
		if err = readJS(ctx, cl, "!!window.__loupeDragProbe?.native", &native); err != nil {
			return err
		}
		if err = dispatchKeyCombo(ctx, cl, "Escape"); err != nil {
			return err
		}
		if native {
			if _, err = cl.Call(ctx, "Input.cancelDragging", nil); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unknown drag cancellation mode %q", st.Position)
	}
	if err = mouse("mouseReleased", pos, false); err != nil {
		return err
	}
	released = true
	if st.Name != "" {
		return evalStepPromiseJS(ctx, cl, `new Promise(resolve=>{const end=Date.now()+1500;function poll(){if(!(`+visible+`))return resolve('');if(Date.now()>end)return resolve('drag is still active');setTimeout(poll,20)}poll()})`)
	}
	return nil
}

//go:embed record_fields.js
var recordFieldsJS string

func (t *journeyTab) recordFields(ctx context.Context, st manifest.Step) error {
	r := st.Record
	if r == nil || r.Key == "" || r.Target == "" || r.Neighbor == "" || r.Target == r.Neighbor || r.Field == "" {
		return fmt.Errorf("invalid record selection")
	}
	raw, _ := json.Marshal(r)
	var scan struct {
		Values map[string]string
		Reason string
	}
	if err := readJS(ctx, t.cl, fmt.Sprintf("(%s)(%s,%s,%t)", recordFieldsJS, jsStr(st.Selector), raw, st.Action == "reveal_record"), &scan); err != nil {
		return err
	}
	if scan.Reason != "" {
		if st.Action == "assert_records" {
			return fmt.Errorf("persisted record scan: %s", scan.Reason)
		}
		return errRecordIdentity
	}
	if st.Action == "reveal_record" {
		return nil
	}
	checkpoint := st.Selector + string(raw)
	if st.Action == "remember_records" {
		value, ok := scan.Values[r.Target]
		if _, neighbor := scan.Values[r.Neighbor]; !ok || !neighbor {
			return errRecordIdentity
		}
		if value == st.Value {
			return errWorkflowPrecondition
		}
		if t.recordValues == nil {
			t.recordValues = map[string]map[string]string{}
		}
		t.recordValues[checkpoint] = scan.Values
		return nil
	}
	before := t.recordValues[checkpoint]
	if before == nil {
		return fmt.Errorf("missing record snapshot")
	}
	if len(scan.Values) != len(before) {
		return fmt.Errorf("persisted record count changed: %d to %d", len(before), len(scan.Values))
	}
	for _, id := range slices.Sorted(maps.Keys(before)) {
		want := before[id]
		if id == r.Target {
			want = st.Value
		}
		if got, ok := scan.Values[id]; !ok || got != want {
			return fmt.Errorf("record %q: expected %q, got %q (present=%t)", id, want, got, ok)
		}
	}
	return nil
}
