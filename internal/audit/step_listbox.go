package audit

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// pickMarker marks the option a select step is about to click, so the click can find it by selector.
const pickMarker = "data-loupe-pick"

// selectKind says how a select step's target works: "select" (a <select>), "listbox" (a button or combobox that
// opens a list of [role=option] items), "missing" or "other".
func selectKind(ctx context.Context, cl *cdp.Client, st manifest.Step) (kind, problem string, err error) {
	var out struct {
		Kind string `json:"kind"`
		Err  string `json:"err"`
	}
	expr := fmt.Sprintf(`(() => {
		%s
		const r = resolveEl(%s, %s, %s);
		if (r.err) return { err: r.err };
		const el = r.el;
		if (!el) return { kind: 'missing' };
		if (el.tagName === 'SELECT') return { kind: 'select' };
		const popup = el.getAttribute('aria-haspopup');
		const ctl = el.getAttribute('aria-controls') && document.getElementById(el.getAttribute('aria-controls'));
		if (popup === 'listbox' || popup === 'true' || el.getAttribute('role') === 'combobox' || el.getAttribute('role') === 'listbox' || (ctl && ctl.getAttribute('role') === 'listbox')) return { kind: 'listbox' };
		return { kind: 'other', err: describeEl_(el) };
	})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text))
	if err := readJS(ctx, cl, expr, &out); err != nil {
		return "", "", err
	}
	if out.Err != "" && out.Kind == "" {
		return "", "", fmt.Errorf("%s", out.Err)
	}
	return out.Kind, out.Err, nil
}

// listboxProbeJS reads the open list of the select target: its options (text, disabled), whether the list is open
// and whether it allows several choices. It returns {} when the target is gone.
func listboxProbeJS(st manifest.Step, want string) string {
	return fmt.Sprintf(`(() => {
		%s
		const trig = findEl(%s, %s, %s);
		if (!trig) return {};
		const id = trig.getAttribute('aria-controls');
		let list = id && document.getElementById(id);
		if (!list || list.getAttribute('role') !== 'listbox') {
			let scope = trig;
			list = null;
			for (let i = 0; i < 6 && scope && !list; i++, scope = scope.parentElement) {
				list = Array.from(scope.querySelectorAll('[role=listbox]')).find(l => l.getClientRects().length) || null;
			}
		}
		const lid = list && list.id;
		const panel = list && list.parentElement;
		let search = trig.tagName === 'INPUT' ? trig : null;
		if (!search && lid) search = Array.from(document.querySelectorAll('input')).find(i => i.getAttribute('aria-controls') === lid && i.getClientRects().length) || null;
		if (!search && panel) search = Array.from(panel.querySelectorAll('input:not([type=hidden]):not([type=checkbox]):not([type=radio])')).find(i => i.getClientRects().length) || null;
		const opts = list ? Array.from(list.querySelectorAll('[role=option]')).filter(o => o.getClientRects().length) : [];
		const norm = s => (s || '').replace(/\s+/g, ' ').trim();
		const texts = opts.map(o => norm(o.innerText || o.textContent));
		const want = norm(%s).toLowerCase();
		let hits = texts.map((t, i) => t.toLowerCase() === want ? i : -1).filter(i => i >= 0);
		if (!hits.length) hits = texts.map((t, i) => t.toLowerCase().includes(want) ? i : -1).filter(i => i >= 0);
		return {
			found: true,
			expanded: trig.getAttribute('aria-expanded') === 'true',
			hasSearch: !!search,
			searchValue: search ? search.value : '',
			multi: !!(list && list.getAttribute('aria-multiselectable') === 'true'),
			listVisible: !!(list && list.getClientRects().length),
			options: texts.slice(0, 12),
			count: texts.length,
			hits,
			disabled: hits.length ? opts[hits[0]].matches('[aria-disabled=true], :disabled') : false,
		};
	})()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), jsStr(want))
}

type listboxState struct {
	Found       bool     `json:"found"`
	Expanded    bool     `json:"expanded"`
	HasSearch   bool     `json:"hasSearch"`
	SearchValue string   `json:"searchValue"`
	Multi       bool     `json:"multi"`
	ListVisible bool     `json:"listVisible"`
	Options     []string `json:"options"`
	Count       int      `json:"count"`
	Hits        []int    `json:"hits"`
	Disabled    bool     `json:"disabled"`
}

// whyNone says why no option matched: the options that are shown, or whether the list never opened or the search
// found nothing.
func (s listboxState) whyNone(want string) string {
	switch {
	case s.Count > 0:
		return s.optionList()
	case !s.Expanded && !s.ListVisible:
		return "the list did not open"
	case s.HasSearch:
		return fmt.Sprintf("the list opened but the search for %q returned no options", want)
	}
	return "the list opened but shows no options"
}

func (s listboxState) optionList() string {
	if s.Count == 0 {
		return "no options are shown"
	}
	var shown []string
	for i, o := range s.Options {
		if i == 5 {
			break
		}
		shown = append(shown, fmt.Sprintf("%q", truncateText(o, 40)))
	}
	more := ""
	if s.Count > len(shown) {
		more = ", ..."
	}
	return "options: " + strings.Join(shown, ", ") + more
}

func truncateText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// selectListbox opens a select that is not a <select>, types the value into its search field when it has one,
// clicks the option whose text matches and checks that the list closed.
func selectListbox(ctx context.Context, cl *cdp.Client, st manifest.Step) (err error) {
	read := func() (listboxState, error) {
		var s listboxState
		err := readJS(ctx, cl, listboxProbeJS(st, st.Value), &s)
		return s, err
	}
	state, err := read()
	if err != nil {
		return err
	}
	if !state.Found {
		return fmt.Errorf("select not found: %s", stepTargetSummary(st))
	}
	closeList := func() {
		if s, e := read(); e == nil && s.Expanded {
			_ = dispatchKeyCombo(ctx, cl, "Escape")
		}
	}
	defer func() {
		if err != nil {
			closeList()
		}
	}()
	isInput := false
	_ = readJS(ctx, cl, fmt.Sprintf(`(() => { %s const e = findEl(%s, %s, %s); return !!e && e.tagName === 'INPUT'; })()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text)), &isInput)
	if !state.Expanded {
		pt, perr := elementPointNth(ctx, cl, st.Selector, st.Label, st.Text, "", st.Nth)
		if perr != nil {
			return perr
		}
		if err = dispatchClick(ctx, cl, pt, "click"); err != nil {
			return err
		}
		if err = observeFor(ctx, 150*time.Millisecond); err != nil {
			return err
		}
		if state, err = read(); err != nil {
			return err
		}
	}
	if state.HasSearch {
		if !isInput {
			// The search field takes the focus when the list opens; focus it anyway so the text goes there.
			_ = evalStepJS(ctx, cl, fmt.Sprintf(`(() => { %s const t = findEl(%s, %s, %s); const id = t && t.getAttribute('aria-controls'); const i = Array.from(document.querySelectorAll('input')).find(i => i.getClientRects().length && ((id && i.getAttribute('aria-controls') === id) || (t && t.parentElement && t.parentElement.contains(i)))); if (i) { i.focus(); i.select(); } return ''; })()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text)))
		} else {
			_ = evalStepJS(ctx, cl, fmt.Sprintf(`(() => { %s const t = findEl(%s, %s, %s); if (t) { t.focus(); t.select(); } return ''; })()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text)))
		}
		if _, err = cl.Call(ctx, "Input.insertText", map[string]any{"text": st.Value}); err != nil {
			return err
		}
	}
	deadline := time.Now().Add(2500 * time.Millisecond)
	for {
		if state, err = read(); err != nil {
			return err
		}
		if len(state.Hits) > 0 || time.Now().After(deadline) {
			break
		}
		if err = observeFor(ctx, 60*time.Millisecond); err != nil {
			return err
		}
	}
	if len(state.Hits) == 0 {
		return fmt.Errorf("no option %q in the list of %s; %s", st.Value, stepTargetSummary(st), state.whyNone(st.Value))
	}
	if len(state.Hits) > 1 {
		var names []string
		for _, i := range state.Hits {
			if len(names) < 5 {
				names = append(names, fmt.Sprintf("%q", truncateText(state.Options[min(i, len(state.Options)-1)], 40)))
			}
		}
		return fmt.Errorf("option %q matches %d options: %s; use the full text", st.Value, len(state.Hits), strings.Join(names, ", "))
	}
	if state.Disabled {
		return fmt.Errorf("option %q is disabled", st.Value)
	}
	mark := fmt.Sprintf(`(() => { %s const t = findEl(%s, %s, %s); const id = t && t.getAttribute('aria-controls'); let list = id && document.getElementById(id); if (!list || list.getAttribute('role') !== 'listbox') list = Array.from(document.querySelectorAll('[role=listbox]')).find(l => l.getClientRects().length); const opts = list ? Array.from(list.querySelectorAll('[role=option]')).filter(o => o.getClientRects().length) : []; for (const o of document.querySelectorAll('[%s]')) o.removeAttribute('%s'); const o = opts[%d]; if (!o) return 'option vanished'; o.setAttribute('%s', '1'); return ''; })()`, locateJS(st.Nth), jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text), pickMarker, pickMarker, state.Hits[0], pickMarker)
	if err = evalStepJS(ctx, cl, mark); err != nil {
		return err
	}
	pt, err := elementPoint(ctx, cl, "["+pickMarker+"]", "", "", "")
	if err == nil {
		err = dispatchClick(ctx, cl, pt, "click")
	}
	_ = evalStepJS(ctx, cl, fmt.Sprintf(`(() => { for (const o of document.querySelectorAll('[%s]')) o.removeAttribute('%s'); return ''; })()`, pickMarker, pickMarker))
	if err != nil {
		return err
	}
	waitStable(ctx, cl, 40, 800)
	state, err = read()
	if err != nil {
		return err
	}
	if state.Expanded || state.ListVisible {
		if state.Multi {
			_ = dispatchKeyCombo(ctx, cl, "Escape")
			return nil
		}
		return fmt.Errorf("the list of %s stayed open after choosing %q (%s)", stepTargetSummary(st), st.Value, state.optionList())
	}
	return nil
}
