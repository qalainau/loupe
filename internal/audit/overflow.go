package audit

import (
	"fmt"
	"strings"
)

// overflowCulpritsJS runs inside auditJS. When the document scrolls horizontally it names the outermost elements that
// extend past the viewport, and it skips elements that cannot add to the scrollable area (position:fixed, or clipped by an
// ancestor with overflow other than visible that is their containing block or sits between them and it).
// The result is a list of strings like "div.foo (right edge 11440, position:absolute left:-9999px)".
const overflowCulpritsJS = `(() => {
    const de = document.documentElement;
    const cw = de.clientWidth;
    if (!document.body || de.scrollWidth <= cw + 2) return [];
    const positioned = (s) => s.position !== 'static' || s.transform !== 'none' || s.perspective !== 'none' || s.filter !== 'none' || s.contain === 'paint' || s.contain === 'layout' || s.contain === 'strict' || s.contain === 'content';
    const found = new Map();
    for (const el of document.body.querySelectorAll('*')) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 && r.height === 0) continue;
      const over = Math.max(r.right - cw, -r.left);
      if (over <= 2) continue;
      const s = getComputedStyle(el);
      if (s.display === 'none' || s.position === 'fixed') continue;
      let contained = false;
      let escapes = s.position === 'absolute';
      for (let p = el.parentElement; p && p !== document.body && p !== de; p = p.parentElement) {
        const ps = getComputedStyle(p);
        if (ps.position === 'fixed') { contained = true; break; }
        if (!escapes && ps.overflowX !== 'visible') { contained = true; break; }
        if (escapes && positioned(ps)) escapes = false;
      }
      if (contained) continue;
      found.set(el, { over, r, s });
    }
    const out = [];
    const items = Array.from(found.entries()).filter(([el]) => !found.has(el.parentElement)).sort((a, b) => b[1].over - a[1].over).slice(0, 5);
    for (const [el, { r, s }] of items) {
      const cls = Array.from(el.classList).slice(0, 3).map(c => '.' + c).join('');
      const where = r.right - cw >= -r.left ? 'right edge ' + Math.round(r.right) : 'left edge ' + Math.round(r.left);
      let pos = 'position:' + s.position;
      if (s.position !== 'static') pos += ' left:' + s.left;
      if (s.visibility === 'hidden') pos += ' visibility:hidden';
      out.push(el.tagName.toLowerCase() + (el.id ? '#' + el.id : '') + cls + ' (' + where + ', ' + pos + ', ' + Math.round(r.width) + 'x' + Math.round(r.height) + ')');
    }
    return out;
  })()`

// overflowMessage names the elements behind a horizontal overflow when the page reported them.
func overflowMessage(scrollWidth, clientWidth int, culprits []string) string {
	msg := fmt.Sprintf("horizontal overflow %d > %d", scrollWidth, clientWidth)
	if len(culprits) == 0 {
		return msg
	}
	return msg + ": " + strings.Join(culprits, "; ")
}
