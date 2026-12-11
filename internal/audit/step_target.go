package audit

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"

	"github.com/qalainau/loupe/internal/cdp"
	"github.com/qalainau/loupe/internal/manifest"
)

// uniqueToken in a step's value or text is replaced by one short value per run of the steps, so a scenario that
// creates a record can be repeated ("probe-{{unique}}@example.com").
const uniqueToken = "{{unique}}"

// submitTarget is the selector the runner uses for a submit step without a target (see resolveEl).
const submitTarget = "@@submit"

func newUniqueValue() string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	out := make([]byte, 6)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			out[i] = alphabet[i]
			continue
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out)
}

// stepHasTarget says whether the step finds its element by selector, label or text.
func stepHasTarget(st manifest.Step) bool {
	switch st.Action {
	case "click", "dblclick", "right_click", "submit", "fill", "select", "check", "uncheck", "assert_value", "assert_valid", "assert_invalid", "drag", "assert_visible",
		"assert_required", "assert_optional", "assert_checked", "assert_unchecked", "assert_enabled", "assert_disabled",
		"assert_open", "assert_closed", "assert_expanded", "assert_collapsed", "assert_selected":
		return true
	case "type", "press", "wheel":
		return st.Selector != "" || st.Label != "" || st.Text != ""
	}
	return false
}

// checkStepTarget looks at the element a step is about to use. It returns an error when the step cannot name one
// element (an invalid selector, no element with the text, a submit without a button) and, when the label or text
// matches several elements, either the same kind of error (strict) or a note that the run reports as a warning.
func checkStepTarget(ctx context.Context, cl *cdp.Client, st manifest.Step, strict bool) (note string, err error) {
	sel := st.Selector
	if st.Action == "submit" && sel == "" && st.Label == "" && st.Text == "" {
		sel = submitTarget
	}
	expr := fmt.Sprintf(`(() => {
		%s
		const sel = %s, label = %s, text = %s;
		const r = resolveEl(sel, label, text);
		if (r.err) return JSON.stringify({ err: r.err });
		if (!r.el || r.cands.length < 2 || !r.by) return '{}';
		const list = r.cands.slice(0, 5).map(r.by === 'submit' ? (e => '"' + (elText_(e) || e.getAttribute('name') || 'unnamed') + '"') : describeEl_).join(', ') + (r.cands.length > 5 ? ', +' + (r.cands.length - 5) + ' more' : '');
		if (r.by === 'submit') {
			const first = elText_(r.cands[0]);
			return JSON.stringify({ amb: 'submit matches ' + r.cands.length + ' buttons: ' + list + '; ' + (first ? 'try {"action":"click","text":"' + first + '"}' : 'use selector') });
		}
		return JSON.stringify({ amb: r.by + ' "' + (r.by === 'label' ? label : text) + '" matches ' + r.cands.length + (r.by === 'label' ? ' controls: ' : ' elements: ') + list + '; use selector, or nth to pick one (1 to ' + r.cands.length + ')' });
	})()`, locateJS(st.Nth), jsStr(sel), jsStr(st.Label), jsStr(st.Text))
	var out struct {
		Err string `json:"err"`
		Amb string `json:"amb"`
	}
	var raw string
	if e := readJS(ctx, cl, expr, &raw); e != nil {
		return "", e
	}
	if e := json.Unmarshal([]byte(raw), &out); e != nil {
		return "", e
	}
	switch {
	case out.Err != "":
		return "", fmt.Errorf("%s", out.Err)
	case out.Amb != "" && strict:
		return "", fmt.Errorf("%s", out.Amb)
	}
	return out.Amb, nil
}
