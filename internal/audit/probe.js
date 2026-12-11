// Page-side helpers of the edit probe. Installed once per document as window.__lp; every function takes and returns
// plain data (the Go side calls them through Runtime.evaluate and reads JSON). Elements are kept in lp.* by index.
if (!window.__lp) {
  const lp = (window.__lp = { surfaces: [], items: [], itemSurface: [], menu: null, before: [], baseEditors: [] });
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

  const editorSelector = 'input,textarea,[contenteditable=""],[contenteditable="true"]';
  const editorSized = (e) => {
    const r = e.getBoundingClientRect();
    return r.width >= 20 && r.height >= 10 && shown(e);
  };
  // Edit fields that are already visible before the probe touches anything (a filter box in a toolbar) are not editors the
  // probe opened, and are never reported as one.
  lp.snapshotEditors = () => {
    lp.baseEditors = Array.from(document.querySelectorAll(editorSelector)).filter(editorSized);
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

  lp.itemPoint = (k) => {
    const el = lp.items[k];
    if (!el || !el.isConnected) return null;
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0 || !centerOnScreen(r)) return null;
    return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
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
  lp.findMenu = () => {
    const fresh = (sel) => Array.from(document.querySelectorAll(sel)).find((e) => shown(e) && !lp.before.includes(e));
    lp.menu = fresh('[role=menu]') || fresh('[role=dialog],[role=listbox]') || null;
    if (!lp.menu) return null;
    const r = lp.menu.getBoundingClientRect();
    const text = clean(lp.menu.getAttribute('aria-label') || lp.menu.textContent, 40);
    const cls = typeof lp.menu.className === 'string' ? lp.menu.className.split(' ')[0] : '';
    const name = (lp.menu.getAttribute('role') || lp.menu.tagName.toLowerCase()) + (cls ? '.' + cls : '');
    return { label: name + (text ? ' "' + text + '"' : ' (empty, ' + Math.round(r.width) + 'x' + Math.round(r.height) + ')') };
  };
  lp.menuState = () => {
    const a = document.activeElement;
    return { open: !!lp.menu && shown(lp.menu), active: a ? a.tagName.toLowerCase() : 'body' };
  };
}
