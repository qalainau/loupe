package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// readStep runs a `read` step: it reports what the page holds without checking anything. value is a JS expression
// (its JSON, at most 300 characters), selector counts the matching elements and quotes the first 5, text lists the
// clickable elements that contain it (at most 8).
func readStep(ctx context.Context, cl *cdp.Client, st manifest.Step) (string, error) {
	valueExpr := "undefined"
	if st.Value != "" {
		valueExpr = st.Value
	}
	expr := fmt.Sprintf(`(async () => {
		%s
		const value = %s, sel = %s, text = %s;
		const cut = (s, n) => { s = String(s == null ? '' : s).replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n) + '…' : s; };
		if (value) {
			let v;
			try { v = await (%s); } catch (e) { return { err: 'read threw ' + cut(e, 120) + ': ' + cut(value, 100) }; }
			let shown;
			try { shown = JSON.stringify(v); } catch (_) { shown = String(v); }
			return { out: cut(shown === undefined ? 'undefined' : shown, 300) };
		}
		if (sel) {
			let els;
			try { els = Array.from(document.querySelectorAll(sel)); } catch (e) { return { err: 'selector is not valid CSS: ' + sel }; }
			if (text) els = els.filter(e => normT_(e.innerText || e.textContent).includes(normT_(text)));
			const first = els.slice(0, 5).map(e => '"' + cut(e.innerText || e.value || e.textContent, 60) + '"');
			return { out: els.length + (els.length === 1 ? ' match' : ' matches') + (first.length ? ': ' + first.join(', ') + (els.length > 5 ? ', ...' : '') : '') };
		}
		const needle = normT_(text);
		const found = [];
		for (const e of document.querySelectorAll(SHOWN_BUTTONS_)) {
			if (!visibleEl_(e)) continue;
			const t = cut(e.innerText || e.value || e.getAttribute('aria-label') || e.textContent, 60);
			if (t && normT_(t).includes(needle) && !found.includes(t)) found.push(t);
		}
		return { out: found.length + ' clickable: ' + found.slice(0, 8).map(t => '"' + t + '"').join(', ') + (found.length > 8 ? ', ...' : '') };
	})()`, locateJS(0), jsStr(st.Value), jsStr(st.Selector), jsStr(st.Text), valueExpr)
	var out struct {
		Out string `json:"out"`
		Err string `json:"err"`
	}
	if err := readJS(ctx, cl, expr, &out); err != nil {
		return "", err
	}
	if out.Err != "" {
		return "", fmt.Errorf("%s", out.Err)
	}
	return out.Out, nil
}

// assertCountJS counts the visible elements that match the selector (and contain text, when given) and compares the
// number with value: "10", "0", ">=1", "<=3", ">2", "<5" or "!=0".
func assertCountJS(st manifest.Step) string {
	return fmt.Sprintf(`(() => {
		%s
		const sel = %s, text = %s, want = %s.trim();
		let els;
		try { els = Array.from(document.querySelectorAll(sel)); } catch (e) { return 'selector is not valid CSS: ' + sel; }
		els = els.filter(e => e.getClientRects().length && getComputedStyle(e).visibility !== 'hidden');
		if (text) els = els.filter(e => normT_(e.innerText || e.textContent).includes(normT_(text)));
		const m = /^(>=|<=|!=|==|=|>|<)?\s*(\d+)$/.exec(want);
		if (!m) return 'assert_count value must be a number such as 10, 0, >=1 or <3: ' + want;
		const n = els.length, k = parseInt(m[2], 10), op = m[1] || '=';
		const ok = op === '>=' ? n >= k : op === '<=' ? n <= k : op === '>' ? n > k : op === '<' ? n < k : op === '!=' ? n !== k : n === k;
		return ok ? '' : 'expected ' + (op === '=' || op === '==' ? '' : op + ' ') + k + ' visible ' + sel + (text ? ' containing ' + JSON.stringify(text) : '') + ', got ' + n;
	})()`, locateJS(0), jsStr(st.Selector), jsStr(st.Text), jsStr(st.Value))
}

// liveWaitJS says how long a fill or type step waits before it looks for a reaction, in ms: 0 for an ordinary field, 350
// for a field that probably reacts after a delay (a search box, a live-updating field), and the declared debounce plus
// a margin when the field names one (wire:model.live.debounce.500ms), at most 1500.
func liveWaitJS(st manifest.Step, focused bool) string {
	return fmt.Sprintf(`(() => {
		%s
		const el = %t ? document.activeElement : findEl(%s, %s, %s);
		if (!el || !el.getAttribute) return 0;
		let wait = 0;
		for (const a of Array.from(el.attributes)) {
			if (!/^(wire:model\.(live|debounce|lazy)|x-on:input|@input|x-model|v-model|hx-|data-live)/.test(a.name)) continue;
			wait = Math.max(wait, 350);
			const d = /\.debounce\.(\d+)(ms|s)?/.exec(a.name);
			if (d) wait = Math.max(wait, Math.min(1500, parseInt(d[1], 10) * (d[2] === 's' ? 1000 : 1) + 120));
		}
		if (el.type === 'search' || /^(searchbox|combobox)$/.test(el.getAttribute('role') || '')) wait = Math.max(wait, 350);
		if (/search|filter|query|keyword|(^|[^a-z])q($|[^a-z])/i.test([el.name, el.id, el.getAttribute('placeholder'), el.getAttribute('aria-label')].join(' '))) wait = Math.max(wait, 350);
		return wait;
	})()`, locateJS(st.Nth), focused, jsStr(st.Selector), jsStr(st.Label), jsStr(st.Text))
}

// settleInput waits for what a fill, select, check or type step set going: a debounced search first (see liveWaitJS),
// then until no request is open and the DOM has been quiet for 150 ms, at most 2 s. A page where nothing happens
// costs about 150 ms.
func settleInput(ctx context.Context, cl *cdp.Client, st manifest.Step, inflightCount func() int, netIntercept *networkInterceptor) {
	if netIntercept.recordGateActive() {
		waitStable(ctx, cl, 40, 350)
		return
	}
	if st.Action == "fill" || st.Action == "type" {
		var wait int
		if readJS(ctx, cl, liveWaitJS(st, st.Action == "type" && st.Selector == "" && st.Label == "" && st.Text == ""), &wait) == nil && wait > 0 {
			_ = observeFor(ctx, time.Duration(wait)*time.Millisecond)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return
		}
		waitStable(ctx, cl, 150, int(left.Milliseconds()))
		if inflightCount == nil || inflightCount() == 0 {
			return
		}
		waitNetworkIdle(ctx, inflightCount, 40, int(time.Until(deadline).Milliseconds()))
	}
}

// EndState is what a page shows once the steps are done (for the reply of loupe_try).
type EndState struct {
	URL       string   `json:"url"` // path and query
	Title     string   `json:"title"`
	Notices   []string `json:"notices"`    // visible [role=status] and [role=alert] texts, at most 3
	TableRows *int     `json:"table_rows"` // rows of the first visible table, nil when there is none
}

const endStateJS = `(() => {
	const cut = (s, n) => { s = String(s == null ? '' : s).replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n) + '…' : s; };
	const notices = [];
	for (const e of document.querySelectorAll('[role=status], [role=alert]')) {
		if (!e.getClientRects().length) continue;
		const t = cut(e.innerText || e.textContent, 80);
		if (t && !notices.includes(t) && notices.length < 3) notices.push(t);
	}
	const tbl = Array.from(document.querySelectorAll('table')).find(t => t.getClientRects().length && t.querySelector('tbody tr'));
	return { url: location.pathname + location.search, title: cut(document.title, 80), notices, table_rows: tbl ? tbl.querySelectorAll('tbody tr').length : null };
})()`

func captureEndState(ctx context.Context, cl *cdp.Client) *EndState {
	var st EndState
	if err := readJS(ctx, cl, endStateJS, &st); err != nil {
		return nil
	}
	return &st
}

// captureInspect reads the page the way loupe_inspect does, after the steps have run.
func captureInspect(ctx context.Context, cl *cdp.Client) *PageInspect {
	var page PageInspect
	if err := readJS(ctx, cl, inspectPageJS, &page); err != nil {
		return nil
	}
	page.Final = page.Path
	return &page
}
