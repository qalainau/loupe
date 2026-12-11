// Page-side helpers of the edit probe. Installed once per document as window.__lp; every function takes and returns
// plain data (the Go side calls them through Runtime.evaluate and reads JSON). Elements are kept in lp.* by index.
if (!window.__lp) {
  const lp = (window.__lp = { surfaces: [], items: [], itemSurface: [], menu: null, before: [], baseEditors: [], dialog: null, dialogsBefore: [], baseDialogs: [] });
  const R = (r) => ({ x: r.left, y: r.top, w: r.width, h: r.height });
  const faded = (el) => {
    for (let n = el; n && n.nodeType === 1; n = n.parentElement) {
      if (parseFloat(getComputedStyle(n).opacity) === 0) return true;
    }
    return false;
  };
  const shown = (el) => {
    if (!el || !el.isConnected) return false;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    const cs = getComputedStyle(el);
    return cs.visibility !== 'hidden' && cs.display !== 'none' && !faded(el);
  };
  const clean = (s, n) => (s || '').replace(/\s+/g, ' ').trim().slice(0, n);
  const label = (el) => clean(el.getAttribute('aria-label') || el.textContent, 40) || el.tagName.toLowerCase();
  const inside = (r, o, slack) =>
    r.left >= o.left - slack && r.right <= o.right + slack && r.top >= o.top - slack && r.bottom <= o.bottom + slack;
  const centerIn = (r, o) => {
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    return x >= o.left && x <= o.right && y >= o.top && y <= o.bottom;
  };
  const centerOnScreen = (r) => {
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    return x >= 0 && y >= 0 && x < innerWidth && y < innerHeight;
  };

  lp.findSurfaces = () => {
    const found = [];
    const add = (el) => {
      if (!found.includes(el)) found.push(el);
    };
    for (const c of document.querySelectorAll('canvas')) {
      const r = c.getBoundingClientRect();
      if (!shown(c) || r.width < 200 || r.height < 80) continue;
      add(c.closest('[role=application],[role=grid],[role=treegrid]') || c);
    }
    for (const el of document.querySelectorAll('[role=grid],[role=treegrid],[role=application]')) {
      if (shown(el)) add(el);
    }
    const outer = found.filter((a) => !found.some((b) => b !== a && b.contains(a)));
    lp.surfaces = outer.slice(0, 3);
    return lp.surfaces.map((el, i) => ({ i, tag: el.tagName.toLowerCase(), role: el.getAttribute('role') || '' }));
  };

  // Brings a surface to the middle of the screen and returns its rectangle and the viewport size.
  lp.focusSurface = (i) => {
    const s = lp.surfaces[i];
    if (!s || !s.isConnected) return null;
    s.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
    return { rect: R(s.getBoundingClientRect()), vw: innerWidth, vh: innerHeight, sx: scrollX, sy: scrollY };
  };

  lp.activeEditable = () => {
    const a = document.activeElement;
    return !!a && (a.tagName === 'INPUT' || a.tagName === 'TEXTAREA' || a.isContentEditable === true);
  };

  const dialogSelector = '[role=dialog],dialog[open]';
  const editorSelector = 'input,textarea,[contenteditable=""],[contenteditable="true"]';
  const editorSized = (e) => {
    const r = e.getBoundingClientRect();
    return r.width >= 20 && r.height >= 10 && shown(e);
  };
  // Edit fields that are already visible before the probe touches anything (a filter box in a toolbar) are not editors the
  // probe opened, and are never reported as one.
  lp.snapshotEditors = () => {
    lp.baseEditors = Array.from(document.querySelectorAll(editorSelector)).filter(editorSized);
    lp.baseDialogs = Array.from(document.querySelectorAll(dialogSelector)).filter(shown);
    return lp.baseEditors.length;
  };

  // The visible edit field over surface i (the one nearest to `near`, a {x,y,w,h} or null).
  lp.editor = (i, near) => {
    const s = lp.surfaces[i];
    if (!s || !s.isConnected) return null;
    const sr = s.getBoundingClientRect();
    let best = null;
    let bestD = Infinity;
    for (const e of document.querySelectorAll(editorSelector)) {
      if (lp.baseEditors.includes(e)) continue;
      if (e.tagName === 'INPUT' && ['hidden', 'checkbox', 'radio', 'button', 'submit'].includes(e.type)) continue;
      const r = e.getBoundingClientRect();
      if (r.width < 20 || r.height < 10 || !shown(e)) continue;
      if (r.right <= sr.left || r.left >= sr.right || r.bottom <= sr.top || r.top >= sr.bottom) continue;
      const d = near ? Math.hypot(r.left - near.x, r.top - near.y) : 0;
      if (d < bestD) {
        bestD = d;
        best = { x: r.left, y: r.top, w: r.width, h: r.height, value: 'value' in e ? e.value : e.innerText };
      }
    }
    return best;
  };

  // Whether an edit field is under the point (a plain input that is always there).
  lp.inputAt = (x, y) => {
    const el = document.elementFromPoint(x, y);
    return !!el && !!el.closest('input:not([type=checkbox]):not([type=radio]):not([type=button]):not([type=submit]),textarea,[contenteditable=""],[contenteditable="true"]');
  };

  // Any visible edit field anywhere (used for the final "nothing is left open" check).
  lp.anyEditor = () => {
    for (let i = 0; i < lp.surfaces.length; i++) {
      const e = lp.editor(i, null);
      if (e) return e;
    }
    return null;
  };

  const itemSelector = '[role=list] > *, [role=listitem], [role=gridcell], [role=row], [role=option], [role=button]';
  const grabbing = ['grab', 'grabbing', 'move', 'all-scroll'];
  lp.findItems = (si) => {
    const s = lp.surfaces[si];
    if (!s || !s.isConnected) return [];
    const sr = s.getBoundingClientRect();
    const sArea = sr.width * sr.height;
    const out = [];
    const take = (el) => {
      if (out.length >= 6 || lp.items.includes(el) || out.some((o) => lp.items[o.k].contains(el) || el.contains(lp.items[o.k]))) return;
      const k = lp.items.length;
      lp.items.push(el);
      lp.itemSurface.push(si);
      out.push({ k, si, label: label(el) });
    };
    const sized = (r) => r.width >= 20 && r.height >= 10;
    for (const el of document.querySelectorAll(itemSelector)) {
      if (el === s || el.contains(s) || !shown(el)) continue;
      const r = el.getBoundingClientRect();
      if (!sized(r) || !inside(r, sr, 1) || !centerOnScreen(r) || !clean(el.textContent, 5)) continue;
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      if (!hit || hit.tagName !== 'CANVAS' || !(hit === s || s.contains(hit))) continue;
      take(el);
    }
    for (const el of document.querySelectorAll('[draggable=true]')) {
      const r = el.getBoundingClientRect();
      if (el === s || el.contains(s) || !shown(el) || !sized(r) || !centerIn(r, sr) || !centerOnScreen(r)) continue;
      take(el);
    }
    let seen = 0;
    for (const el of document.querySelectorAll('*')) {
      if (++seen > 4000) break;
      if (out.length >= 6) break;
      if (el === s || el.contains(s)) continue;
      if (el.tagName === 'CANVAS' || el.tagName === 'HTML' || el.tagName === 'BODY') continue;
      const r = el.getBoundingClientRect();
      if (!sized(r) || r.width * r.height > sArea * 0.5 || !centerIn(r, sr) || !centerOnScreen(r) || !shown(el)) continue;
      if (grabbing.includes(getComputedStyle(el).cursor)) take(el);
    }
    return out;
  };

  const visibleRect = (el) => {
    const r = el.getBoundingClientRect();
    return { left: Math.max(r.left, 0), top: Math.max(r.top, 0), right: Math.min(r.right, innerWidth), bottom: Math.min(r.bottom, innerHeight) };
  };

  // The click point of an item. strict (after the item was brought into view) also wants the point inside the visible part of
  // its surface and the topmost element there to belong to the surface or the item's own layer.
  lp.itemPoint = (k, strict) => {
    const el = lp.items[k];
    if (!el || !el.isConnected) return null;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0 || !centerOnScreen(r)) return null;
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    if (strict) {
      const s = lp.surfaces[lp.itemSurface[k]];
      if (!s || !s.isConnected) return null;
      const v = visibleRect(s);
      if (x < v.left || x > v.right || y < v.top || y > v.bottom) return null;
      const hit = document.elementFromPoint(x, y);
      const layer = el.parentElement;
      const layerOk = layer && layer !== document.body && layer !== document.documentElement && layer.contains(hit);
      if (!hit || !(s.contains(hit) || el.contains(hit) || layerOk)) return null;
    }
    return { x, y };
  };

  // Brings an item that is off screen into view: scrollIntoView first; when the item's layer is placed with a transform that
  // does not follow it, the scrollable elements around the surface are moved to the item's position.
  lp.revealItem = (k) => {
    const el = lp.items[k];
    const s = lp.surfaces[lp.itemSurface[k]];
    if (!el || !el.isConnected || !s || !s.isConnected) return false;
    el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
    const off = () => {
      const r = el.getBoundingClientRect();
      const v = visibleRect(s);
      const x = r.left + r.width / 2;
      const y = r.top + r.height / 2;
      return { dx: x - (v.left + v.right) / 2, dy: y - (v.top + v.bottom) / 2, inside: x >= v.left && x <= v.right && y >= v.top && y <= v.bottom };
    };
    if (off().inside) return true;
    const cands = new Set();
    for (let n = el.parentElement; n; n = n.parentElement) cands.add(n);
    for (let n = s.parentElement; n; n = n.parentElement) cands.add(n);
    let seen = 0;
    for (const n of (s.parentElement || document.body).querySelectorAll('*')) {
      if (++seen > 300) break;
      cands.add(n);
    }
    for (const n of cands) {
      if (n === document.body || n === document.documentElement) continue;
      const cs = getComputedStyle(n);
      const canX = n.scrollWidth > n.clientWidth + 1 && /auto|scroll/.test(cs.overflowX);
      const canY = n.scrollHeight > n.clientHeight + 1 && /auto|scroll/.test(cs.overflowY);
      if (!canX && !canY) continue;
      const o = off();
      if (o.inside) break;
      if (canX) n.scrollLeft += o.dx;
      if (canY) n.scrollTop += o.dy;
    }
    return off().inside;
  };

  // The surface's rectangle and the viewport size without scrolling anything.
  lp.frame = (i) => {
    const s = lp.surfaces[i];
    if (!s || !s.isConnected) return null;
    return { rect: R(s.getBoundingClientRect()), vw: innerWidth, vh: innerHeight, sx: scrollX, sy: scrollY };
  };

  // A point on the surface that no item covers (with room for `span` pixels to its right), as far from the items as the
  // visible part of the surface allows. null when there is none.
  lp.emptyPoint = (si, span) => {
    const s = lp.surfaces[si];
    if (!s || !s.isConnected) return null;
    const v = visibleRect(s);
    if (v.right - v.left < 40 || v.bottom - v.top < 40) return null;
    const rects = lp.items.filter((e, k) => lp.itemSurface[k] === si && e.isConnected).map((e) => e.getBoundingClientRect());
    const M = 8;
    const owns = (x, y) => {
      const hit = document.elementFromPoint(x, y);
      if (!hit) return false;
      if (s.contains(hit)) return true;
      return hit !== document.body && hit !== document.documentElement && lp.items.some((e) => e.isConnected && hit.contains(e));
    };
    const cols = 16;
    const rows = 9;
    let best = null;
    let bestD = -1;
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < cols; c++) {
        const x = v.left + 4 + (v.right - v.left - 8 - span) * (c / (cols - 1));
        const y = v.top + 4 + (v.bottom - v.top - 8) * (r / (rows - 1));
        let d = 1000;
        let hit = false;
        for (const q of rects) {
          if (q.left - M < x + span && q.right + M > x && q.top - M < y + 4 && q.bottom + M > y - 4) hit = true;
          const dx = Math.max(q.left - (x + span), x - q.right, 0);
          const dy = Math.max(q.top - y, y - q.bottom, 0);
          d = Math.min(d, Math.hypot(dx, dy));
        }
        if (hit || d <= bestD || !owns(x, y) || (span > 0 && !owns(x + span, y))) continue;
        best = { x, y };
        bestD = d;
      }
    }
    return best;
  };

  // A point on the page outside every surface where a click does nothing: not a link, button, field or other control.
  lp.outsidePoint = () => {
    const rects = lp.surfaces.map((s) => s.getBoundingClientRect());
    const interactive = 'a,button,input,select,textarea,label,summary,canvas,[role],[tabindex],[contenteditable],[draggable=true],[onclick]';
    let best = null;
    let bestScore = 9;
    for (let c = 23; c >= 0; c--) {
      for (let r = 0; r < 14; r++) {
        const x = 4 + (innerWidth - 8) * (c / 23);
        const y = 4 + (innerHeight - 8) * (r / 13);
        if (rects.some((q) => x > q.left - 8 && x < q.right + 8 && y > q.top - 8 && y < q.bottom + 8)) continue;
        const hit = document.elementFromPoint(x, y);
        if (!hit || hit.closest(interactive) || getComputedStyle(hit).cursor === 'pointer') continue;
        const score = hit === document.body || hit === document.documentElement ? 0 : 1;
        if (score < bestScore) {
          best = { x, y };
          bestScore = score;
        }
      }
    }
    return best;
  };

  // The state of the layer an item lives in: every sibling with its data-*, aria-*, a few style properties and its text.
  lp.signature = (k) => {
    const el = lp.items[k];
    if (!el || !el.isConnected || !el.parentElement) return null;
    const out = [];
    for (const c of Array.from(el.parentElement.children).slice(0, 200)) {
      if (['SCRIPT', 'STYLE'].includes(c.tagName)) continue;
      const attrs = {};
      for (const a of Array.from(c.attributes)) {
        if (a.name.startsWith('data-') || a.name.startsWith('aria-')) attrs[a.name] = a.value;
      }
      for (const p of ['transform', 'width', 'height', 'left', 'top']) {
        const v = c.style.getPropertyValue(p);
        if (v) attrs['style.' + p] = v;
      }
      attrs.text = clean(c.textContent, 200);
      out.push({ label: label(c), attrs });
    }
    return out;
  };

  const menuSelector = '[role=menu],[role=dialog],[role=listbox]';
  lp.markOpen = () => {
    lp.before = Array.from(document.querySelectorAll(menuSelector)).filter(shown);
    lp.menu = null;
    return lp.before.length;
  };
  const describe = (el) => {
    const r = el.getBoundingClientRect();
    const text = clean(el.getAttribute('aria-label') || el.textContent, 40);
    const cls = typeof el.className === 'string' ? el.className.split(' ')[0] : '';
    const name = (el.getAttribute('role') || el.tagName.toLowerCase()) + (cls ? '.' + cls : '');
    return { label: name + (text ? ' "' + text + '"' : ' (empty, ' + Math.round(r.width) + 'x' + Math.round(r.height) + ')') };
  };
  lp.findMenu = () => {
    const fresh = (sel) => Array.from(document.querySelectorAll(sel)).find((e) => shown(e) && !lp.before.includes(e));
    lp.menu = fresh('[role=menu]') || fresh('[role=dialog],[role=listbox]') || null;
    return lp.menu ? describe(lp.menu) : null;
  };
  lp.menuState = () => {
    const a = document.activeElement;
    return { open: !!lp.menu && shown(lp.menu), active: a ? a.tagName.toLowerCase() : 'body' };
  };

  // Dialogs: markDialogs notes the ones showing now, findDialog finds one that was not (and keeps it for dialogOpen and
  // closeButton), leftoverDialog finds one that the probe itself left open since discovery.
  lp.markDialogs = () => {
    lp.dialogsBefore = Array.from(document.querySelectorAll(dialogSelector)).filter(shown);
    lp.dialog = null;
    return lp.dialogsBefore.length;
  };
  lp.findDialog = () => {
    lp.dialog = Array.from(document.querySelectorAll(dialogSelector)).find((e) => shown(e) && !lp.dialogsBefore.includes(e)) || null;
    return lp.dialog ? describe(lp.dialog) : null;
  };
  lp.leftoverDialog = () => {
    lp.dialog = Array.from(document.querySelectorAll(dialogSelector)).find((e) => shown(e) && !lp.baseDialogs.includes(e)) || null;
    return lp.dialog ? describe(lp.dialog) : null;
  };
  lp.dialogOpen = () => !!lp.dialog && shown(lp.dialog);
  lp.closeButton = () => {
    if (!lp.dialog || !lp.dialog.isConnected) return null;
    for (const b of lp.dialog.querySelectorAll('[aria-label*=close i],button')) {
      if (!shown(b)) continue;
      const word = /^(cancel|close)$/i.test(clean(b.textContent, 40));
      if (!word && !/close/i.test(b.getAttribute('aria-label') || '')) continue;
      const r = b.getBoundingClientRect();
      return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
    }
    return null;
  };
}
