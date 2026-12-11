// Page-side helpers of the edit probe. Installed once per document as window.__lp; every function takes and returns
// plain data (the Go side calls them through Runtime.evaluate and reads JSON). Elements are kept in lp.* by index.
if (!window.__lp) {
  const probeMaxSurfaces = 3;
  const probeMaxItems = 8;
  const lp = (window.__lp = { surfaces: [], nreal: 0, items: [], itemSurface: [], itemGroup: [], cands: [], pre: new Map(), found: null, grab: null, menu: null, before: [], baseEditors: [], dialog: null, dialogsBefore: [], baseDialogs: [], zeroEds: new Set(), zeroSigs: new Set() });
  const R = (r) => ({ x: r.left, y: r.top, w: r.width, h: r.height });
  // The parent in the flattened tree: a shadow root's host stands in for the root.
  const up = (n) => n.parentElement || (n.getRootNode && n.getRootNode().host) || null;
  // Whether b is a or lies inside a, across shadow boundaries.
  const within = (b, a) => {
    for (let n = b; n; n = n.parentNode || n.host) {
      if (n === a) return true;
    }
    return false;
  };
  const faded = (el) => {
    for (let n = el; n && n.nodeType === 1; n = up(n)) {
      if (parseFloat(getComputedStyle(n).opacity) === 0) return true;
    }
    return false;
  };
  // The document and every open shadow root in it (nested ones too).
  const collectRoots = () => {
    const out = [document];
    for (let i = 0; i < out.length && out.length < 300; i++) {
      let seen = 0;
      for (const el of out[i].querySelectorAll('*')) {
        if (++seen > 30000) break;
        if (el.shadowRoot) out.push(el.shadowRoot);
      }
    }
    return out;
  };
  const queryAll = (sel) => {
    const out = [];
    for (const r of collectRoots()) out.push(...r.querySelectorAll(sel));
    return out;
  };
  const deepFromPoint = (x, y) => {
    let el = document.elementFromPoint(x, y);
    while (el && el.shadowRoot && el.shadowRoot.elementFromPoint) {
      const inner = el.shadowRoot.elementFromPoint(x, y);
      if (!inner || inner === el) break;
      el = inner;
    }
    return el;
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

  const area = (el) => {
    const r = el.getBoundingClientRect();
    return r.width * r.height;
  };
  const cellSelector = 'td,[role=gridcell],[role=cell]';
  const tableLike = (el) => {
    const r = el.getBoundingClientRect();
    if (!shown(el) || r.width < 200 || r.height < 80) return false;
    const rows = Array.from(el.querySelectorAll('tr,[role=row]'));
    if (rows.length < 3) return false;
    let cols = 0;
    for (const row of rows.slice(0, 6)) cols = Math.max(cols, row.querySelectorAll('td,th,[role=gridcell],[role=cell],[role=columnheader]').length);
    return cols >= 2;
  };

  lp.findSurfaces = () => {
    const found = [];
    const add = (el) => {
      if (!found.includes(el)) found.push(el);
    };
    const roots = collectRoots();
    for (const root of roots) {
      for (const c of root.querySelectorAll('canvas')) {
        const r = c.getBoundingClientRect();
        if (!shown(c) || r.width < 200 || r.height < 80) continue;
        add(c.closest('[role=application],[role=grid],[role=treegrid]') || c);
      }
      for (const el of root.querySelectorAll('[role=grid],[role=treegrid],[role=application]')) {
        if (shown(el)) add(el);
      }
      for (const el of root.querySelectorAll('table,[role=table]')) {
        if (tableLike(el)) add(el);
      }
    }
    // A custom element that draws on a canvas of its own (in its light or shadow tree).
    let seen = 0;
    for (const el of document.querySelectorAll('*')) {
      if (++seen > 8000) break;
      if (!el.tagName.includes('-') || !shown(el)) continue;
      const r = el.getBoundingClientRect();
      if (r.width < 200 || r.height < 80) continue;
      if (el.querySelector('canvas') || (el.shadowRoot && el.shadowRoot.querySelector('canvas'))) add(el);
    }
    const outer = found.filter((a) => !found.some((b) => b !== a && within(a, b)));
    const top = outer.length > probeMaxSurfaces ? outer.slice().sort((a, b) => area(b) - area(a)).slice(0, probeMaxSurfaces) : outer;
    lp.surfaces = outer.filter((el) => top.includes(el));
    lp.nreal = lp.surfaces.length;
    return lp.surfaces.map((el, i) => ({ i, tag: el.tagName.toLowerCase(), role: el.getAttribute('role') || '' }));
  };

  // Brings a surface to the middle of the screen and returns its rectangle and the viewport size.
  lp.focusSurface = (i) => {
    const s = lp.surfaces[i];
    if (!s || !s.isConnected) return null;
    s.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
    return { rect: R(s.getBoundingClientRect()), vw: innerWidth, vh: innerHeight, sx: scrollX, sy: scrollY };
  };

  const dialogSelector = '[role=dialog],dialog[open]';
  const editorSelector = 'input,textarea,select,[contenteditable=""],[contenteditable="true"],[contenteditable="plaintext-only"]';
  const plainTypes = ['hidden', 'checkbox', 'radio', 'button', 'submit', 'image', 'reset', 'file', 'range', 'color'];
  const onScreen = (r) => r.right > 0 && r.bottom > 0 && r.left < innerWidth && r.top < innerHeight;
  // An edit field that shows now: it has a size, is on screen and is not faded out or parked away.
  const liveEditor = (e) => {
    if (e.tagName === 'INPUT' && plainTypes.includes(e.type)) return false;
    // A field of a dialog or modal is a form that a click opened, not the editor of a cell.
    if (e.closest('[role=dialog],[role=alertdialog],[aria-modal=true],dialog')) return false;
    const r = e.getBoundingClientRect();
    return r.width >= 20 && r.height >= 10 && onScreen(r) && shown(e);
  };
  const near = (r, x, y, slack) => x >= r.left - slack && x <= r.right + slack && y >= r.top - slack && y <= r.bottom + slack;
  const editorValue = (e) => ('value' in e ? e.value : e.innerText);
  // The element that has the focus now, through shadow roots.
  const deepActive = () => {
    let a = document.activeElement;
    while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement;
    return a;
  };
  // A focused field that takes text but need not show: the editor of a sheet that is a contenteditable or a text area with
  // no width, parked at the top-left of the cell. Fields of a dialog and plain controls do not count.
  const focusedEditable = (a) => {
    if (!a || a === document.body || a === document.documentElement || !a.isConnected) return false;
    if (!(a.isContentEditable || (a.matches && a.matches(editorSelector)))) return false;
    if (a.tagName === 'INPUT' && plainTypes.includes(a.type)) return false;
    if (a.closest('[role=dialog],[role=alertdialog],[aria-modal=true],dialog')) return false;
    const cs = getComputedStyle(a);
    return cs.display !== 'none' && cs.visibility !== 'hidden';
  };
  // Whether the rectangle of the element, or of one of its five nearest ancestors, holds the point or is within 40 px of it.
  const nearChain = (e, x, y) => {
    let n = e;
    for (let i = 0; i <= 5 && n && n.nodeType === 1 && n !== document.body && n !== document.documentElement; i++, n = up(n)) {
      if (near(n.getBoundingClientRect(), x, y, 40)) return true;
    }
    return false;
  };
  // A field too small to be seen as one (what liveEditor leaves out by size): not one that is only faded or parked.
  const tinyField = (e) => {
    const r = e.getBoundingClientRect();
    return r.width < 20 || r.height < 10;
  };
  const zeroSig = (e) => [e.tagName, e.id, e.className && e.className.toString(), e.getAttribute('role'), e.getAttribute('aria-label')].join('|');
  const zeroKnown = (e) => lp.zeroEds.has(e) || lp.zeroSigs.has(zeroSig(e));
  const zeroEditor = (e) => {
    const r = e.getBoundingClientRect();
    return { x: r.left, y: r.top, w: r.width, h: r.height, value: editorValue(e) };
  };
  // Edit fields that are already visible before the probe touches anything (a filter box in a toolbar) are not editors the
  // probe opened, and are never reported as one.
  lp.snapshotEditors = () => {
    lp.baseEditors = queryAll(editorSelector).filter(liveEditor);
    lp.baseDialogs = Array.from(document.querySelectorAll(dialogSelector)).filter(shown);
    return lp.baseEditors.length;
  };

  // The visible edit field over surface i (the one nearest to `near`, a {x,y,w,h} or null).
  lp.editor = (i, nearTo) => {
    const s = lp.surfaces[i];
    if (!s || !s.isConnected) return null;
    const sr = s.getBoundingClientRect();
    let best = null;
    let bestD = Infinity;
    for (const e of queryAll(editorSelector)) {
      if (lp.baseEditors.includes(e) || !liveEditor(e)) continue;
      const r = e.getBoundingClientRect();
      if (r.right <= sr.left || r.left >= sr.right || r.bottom <= sr.top || r.top >= sr.bottom) continue;
      const d = nearTo ? Math.hypot(r.left - nearTo.x, r.top - nearTo.y) : 0;
      if (d < bestD) {
        bestD = d;
        best = { x: r.left, y: r.top, w: r.width, h: r.height, value: editorValue(e) };
      }
    }
    if (!best) {
      // A focused field with no size that sits on the surface: an editor that does not show. Only a field that discovery
      // found by the focus moving to it counts (a focus catcher of the page that happens to be focused does not).
      const a = deepActive();
      if (focusedEditable(a) && tinyField(a) && !lp.baseEditors.includes(a) && zeroKnown(a)) {
        const r = a.getBoundingClientRect();
        if (r.left >= sr.left && r.left <= sr.right && r.top >= sr.top && r.top <= sr.bottom && onScreen(r)) best = zeroEditor(a);
      }
    }
    return best;
  };

  // What is under the point: 'field' (an edit field that is always there: a plain input in a grid), 'control' (a link or
  // button that a click would activate) or ''.
  lp.controlAt = (x, y) => {
    const el = deepFromPoint(x, y);
    if (!el || !el.closest) return '';
    if (el.closest('input:not([type=checkbox]):not([type=radio]):not([type=button]):not([type=submit]),textarea,select,[contenteditable=""],[contenteditable="true"]')) return 'field';
    if (el.closest('a[href],button,input,summary,label,[role=button],[role=link],[role=checkbox],[role=switch],[role=menuitem]')) return 'control';
    return '';
  };

  // Gesture discovery. gestureStart notes the edit fields that show at the point before a gesture; gestureFind then finds an
  // edit field that was not there (or was elsewhere) and whose rectangle holds the point (8 px of slack).
  lp.gestureStart = (x, y) => {
    lp.pre = new Map();
    lp.found = null;
    lp.foundZero = false;
    lp.preActive = deepActive();
    lp.preRect = lp.preActive ? lp.preActive.getBoundingClientRect() : null;
    for (const e of queryAll(editorSelector)) {
      if (liveEditor(e)) lp.pre.set(e, near(e.getBoundingClientRect(), x, y, 8));
    }
    return lp.pre.size;
  };
  lp.gestureFind = (x, y) => {
    let best = null;
    let bestD = Infinity;
    for (const e of queryAll(editorSelector)) {
      if (!liveEditor(e) || lp.pre.get(e) === true) continue;
      const r = e.getBoundingClientRect();
      if (!near(r, x, y, 8)) continue;
      const d = Math.hypot(r.left + r.width / 2 - x, r.top + r.height / 2 - y);
      if (d < bestD) {
        bestD = d;
        best = e;
      }
    }
    lp.foundZero = false;
    if (!best) {
      // The focus moved to a field that takes text (or the field that has it moved), whatever its size, and it (or one of its
      // nearest ancestors) is at the point.
      const a = deepActive();
      const moved = a === lp.preActive && lp.preRect && (Math.abs(a.getBoundingClientRect().left - lp.preRect.left) > 2 || Math.abs(a.getBoundingClientRect().top - lp.preRect.top) > 2);
      if ((a !== lp.preActive || moved) && focusedEditable(a) && tinyField(a) && !lp.baseEditors.includes(a) && nearChain(a, x, y)) {
        best = a;
        lp.foundZero = true;
      }
    }
    lp.found = best;
    if (!best) return null;
    const r = best.getBoundingClientRect();
    return { x: r.left, y: r.top, w: r.width, h: r.height, value: editorValue(best), zero: lp.foundZero };
  };
  // A field found by the focus moving is only a fallback: a gesture that shows a field at the point wins over it. zeroKeep
  // remembers the field gestureFind found (replacing an earlier one only when asked), zeroAccept makes it the found field once
  // no gesture has shown one, and remembers it as an editor for lp.editor.
  lp.zeroReset = () => {
    lp.zeroKept = null;
    lp.zeroKeptRect = null;
  };
  lp.zeroKeep = (replace) => {
    if (!lp.found || !lp.foundZero || (lp.zeroKept && !replace)) return false;
    lp.zeroKept = lp.found;
    const r = lp.found.getBoundingClientRect();
    lp.zeroKeptRect = { x: r.left, y: r.top, w: r.width, h: r.height, value: editorValue(lp.found) };
    return true;
  };
  lp.zeroAccept = () => {
    if (!lp.zeroKept) return null;
    lp.found = lp.zeroKept;
    lp.foundZero = true;
    lp.zeroEds.add(lp.found);
    lp.zeroSigs.add(zeroSig(lp.found));
    return lp.zeroKeptRect;
  };
  // Whether the field gestureFind found is still there, at the point (Esc did not take it away: a plain input).
  lp.foundStays = (x, y) =>
    !!lp.found && lp.found.isConnected && (lp.foundZero ? deepActive() === lp.found : liveEditor(lp.found) && near(lp.found.getBoundingClientRect(), x, y, 8));

  // Selects everything in the focused edit field.
  lp.selectAll = () => {
    let a = document.activeElement;
    while (a && a.shadowRoot && a.shadowRoot.activeElement) a = a.shadowRoot.activeElement;
    if (a && typeof a.select === 'function' && a.tagName !== 'SELECT') {
      a.select();
      return true;
    }
    if (a && a.isContentEditable) {
      const sel = getSelection();
      const range = document.createRange();
      range.selectNodeContents(a);
      sel.removeAllRanges();
      sel.addRange(range);
      return true;
    }
    return false;
  };

  // The centres of up to 12 real cells of a DOM table (rows and columns spread, header cells last), or null when the surface
  // has no DOM cells (a canvas, or a grid drawn with plain elements).
  lp.cellPoints = (si) => {
    const s = lp.surfaces[si];
    if (!s || !s.isConnected) return null;
    const v = visibleRect(s);
    const all = Array.from(s.querySelectorAll('td,th,[role=gridcell],[role=cell],[role=columnheader],[role=rowheader]'));
    if (!all.some((c) => c.matches(cellSelector))) return null;
    const header = (c) => c.tagName === 'TH' || /header/.test(c.getAttribute('role') || '') || !!c.closest('thead');
    const usable = [];
    for (const c of all) {
      if (!shown(c)) continue;
      const r = c.getBoundingClientRect();
      if (r.width < 8 || r.height < 8) continue;
      let pt = null;
      for (const dx of [r.width / 2, 6]) {
        const x = r.left + dx;
        const y = r.top + r.height / 2;
        if (x < v.left || x > v.right || y < v.top || y > v.bottom || x < 0 || y < 0 || x >= innerWidth || y >= innerHeight) continue;
        const hit = deepFromPoint(x, y);
        if (!hit || !within(hit, c) || lp.controlAt(x, y)) continue;
        pt = { x, y };
        break;
      }
      if (pt) usable.push({ c, pt, head: header(c), row: c.closest('tr,[role=row]') || c.parentElement });
    }
    const pick = (list, max) => {
      const rows = [];
      for (const u of list) {
        let g = rows.find((r) => r.row === u.row);
        if (!g) rows.push((g = { row: u.row, cells: [] }));
        g.cells.push(u);
      }
      const out = [];
      const n = Math.min(max, list.length);
      for (let i = 0; out.length < n && i < n * 3; i++) {
        const g = rows[Math.floor((i * rows.length) / n) % rows.length];
        const u = g.cells[(i * 2 + 1) % g.cells.length];
        if (!out.includes(u)) out.push(u);
      }
      return out;
    };
    const body = pick(usable.filter((u) => !u.head), 12);
    const out = body.concat(pick(usable.filter((u) => u.head), 12 - body.length));
    return out.map((u) => u.pt);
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
      if (out.length >= 6 || lp.items.length >= probeMaxItems || lp.items.includes(el) || out.some((o) => lp.items[o.k].contains(el) || el.contains(lp.items[o.k]))) return;
      const k = lp.items.length;
      lp.items.push(el);
      lp.itemSurface.push(si);
      lp.itemGroup.push(null);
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

  // The state of the layer an item lives in: every sibling with its data-*, aria-*, a few style properties and its text. An item
  // of a DOM group is described by the whole group: document order, text and place (relative to the group's common ancestor,
  // in steps of 2 px).
  lp.signature = (k) => {
    const el = lp.items[k];
    const g = lp.itemGroup[k];
    if (g) {
      if (!g.anc.isConnected) return null;
      const base = g.anc.getBoundingClientRect();
      const q = (n) => String(Math.round(n / 2) * 2);
      return lp.members(g).map((m) => {
        const r = m.getBoundingClientRect();
        return { label: label(m), attrs: { text: clean(m.textContent, 200), x: q(r.left - base.left), y: q(r.top - base.top), w: q(r.width), h: q(r.height) } };
      });
    }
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

  // ---- DOM items: things a page lets you grab (cards, bars, events, rows of a reorderable list) ----------------------------
  const classKey = (e) => {
    const cls = typeof e.className === 'string' ? e.className : (e.className && e.className.baseVal) || '';
    const first = cls.trim().split(/\s+/)[0] || '';
    return first ? e.tagName.toLowerCase() + '.' + first : e.tagName.toLowerCase() + '|' + (e.getAttribute('role') || '');
  };
  const grabSized = (r) => r.width >= 20 && r.width <= 800 && r.height >= 14 && r.height <= 400;
  const notTarget = new Set(['INPUT', 'BUTTON', 'A', 'SELECT', 'TEXTAREA', 'OPTION', 'SVG', 'HTML', 'BODY', 'CANVAS', 'SCRIPT', 'STYLE', 'TR', 'TD', 'TH', 'TBODY', 'THEAD', 'TABLE']);
  // The members of a group right now, in document order.
  lp.members = (g) => {
    const out = [];
    for (const e of g.anc.querySelectorAll('*')) {
      if (e.tagName.toLowerCase() === g.tag && classKey(e) === g.key && shown(e)) out.push(e);
      if (out.length >= 200) break;
    }
    return out;
  };

  // Finds groups of elements that may be grabbed: [draggable=true], elements whose cursor is grab or move, and blocks that
  // repeat (3 or more of the same class among siblings and cousins). Returns the candidates, to be tested with a real press.
  lp.findGrabbables = () => {
    const eligible = [];
    let seen = 0;
    for (const el of document.querySelectorAll('body *')) {
      if (++seen > 8000) break;
      if (notTarget.has(el.tagName.toUpperCase())) continue;
      const r = el.getBoundingClientRect();
      if (!grabSized(r) || !shown(el) || !clean(el.textContent, 2)) continue;
      eligible.push(el);
    }
    const cursorOf = (e) => getComputedStyle(e).cursor;
    const special = new Set();
    for (const el of eligible) {
      // cursor is inherited: only an element whose cursor differs from its parent's is marked by it.
      const c = cursorOf(el);
      const own = grabbing.includes(c) && (!el.parentElement || cursorOf(el.parentElement) !== c);
      if (el.getAttribute('draggable') === 'true' || own) special.add(el);
    }
    const groups = [];
    const taken = new Set();
    for (let level = 1; level <= 3; level++) {
      const byAnc = new Map();
      for (const el of eligible) {
        let anc = el;
        for (let i = 0; i < level && anc; i++) anc = anc.parentElement;
        if (!anc || anc === document.documentElement) continue;
        if (!byAnc.has(anc)) byAnc.set(anc, new Map());
        const m = byAnc.get(anc);
        const key = classKey(el);
        if (!m.has(key)) m.set(key, []);
        m.get(key).push(el);
      }
      for (const [anc, m] of byAnc) {
        for (const [key, list] of m) {
          const fresh = list.filter((e) => !taken.has(e));
          const marked = fresh.some((e) => special.has(e));
          if (fresh.length < (marked ? 1 : 3)) continue;
          fresh.forEach((e) => taken.add(e));
          groups.push({ anc, key, tag: fresh[0].tagName.toLowerCase(), level, special: marked, first: fresh[0], n: fresh.length });
        }
      }
    }
    // Elements that carry a mark but sit in a group of their own are covered above (level 1, one is enough); order: marked
    // groups first, then the bigger blocks.
    groups.sort((a, b) => (b.special ? 1 : 0) - (a.special ? 1 : 0) || area(b.first) - area(a.first));
    const out = [];
    lp.cands = [];
    for (const g of groups) {
      if (out.length >= 12) break;
      if (lp.items.some((it) => it.contains(g.first) || g.first.contains(it))) continue;
      if (out.some((o) => lp.cands[o.g].first.contains(g.first) || g.first.contains(lp.cands[o.g].first))) continue;
      const idx = lp.cands.length;
      lp.cands.push(g);
      out.push({ g: idx, label: label(g.first), n: g.n });
    }
    return out;
  };

  // Brings the group's first element to the middle of the screen; returns where to press (null when something there would
  // act on a press: a link, a button) and the area around it (60 px more on every side) for the pixel comparison.
  lp.grabPoint = (g) => {
    const c = lp.cands[g];
    const el = c && c.first;
    if (!el || !el.isConnected) return null;
    el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
    const r = el.getBoundingClientRect();
    if (!onScreen(r)) return null;
    const x = Math.min(Math.max(r.left + r.width / 2, 1), innerWidth - 1);
    const y = Math.min(Math.max(r.top + r.height / 2, 1), innerHeight - 1);
    const hit = deepFromPoint(x, y);
    if (!hit || !within(hit, el) || (hit.closest && hit.closest('a[href],button,input,select,textarea,summary,label,[role=button],[role=link]'))) return null;
    return { x, y, area: R({ left: r.left - 60, top: r.top - 60, width: r.width + 120, height: r.height + 120 }), vw: innerWidth, vh: innerHeight, sx: scrollX, sy: scrollY };
  };
  const attrState = (el) => {
    const out = [];
    for (let n = el; n && n.nodeType === 1 && n !== document.body; n = n.parentElement) {
      out.push((n.getAttribute('class') || '') + '|' + (n.getAttribute('style') || ''));
    }
    return out.join('\n');
  };
  lp.grabBefore = (g) => {
    const el = lp.cands[g].first;
    const r = el.getBoundingClientRect();
    const members = lp.members(lp.cands[g]).slice(0, 40);
    lp.grab = {
      el,
      attrs: attrState(el),
      all: new Set(document.body.querySelectorAll('*')),
      area: { left: r.left - 60, top: r.top - 60, right: r.right + 60, bottom: r.bottom + 60 },
      members,
      rects: members.map((m) => m.getBoundingClientRect()),
    };
    getSelection().removeAllRanges();
    return true;
  };
  // What a press and a short move did: the element or an ancestor changed its class or style, a new element showed up
  // around it (a ghost), or text got selected (which changes pixels without the page grabbing anything).
  lp.grabAfter = () => {
    const b = lp.grab;
    if (!b || !b.el.isConnected) return { attrs: false, ghost: false, selected: false };
    let ghost = false;
    let n = 0;
    for (const e of document.body.querySelectorAll('*')) {
      if (b.all.has(e)) continue;
      if (++n > 400) break;
      const r = e.getBoundingClientRect();
      if (r.width > 0 && r.height > 0 && r.right > b.area.left && r.left < b.area.right && r.bottom > b.area.top && r.top < b.area.bottom && shown(e)) {
        ghost = true;
        break;
      }
    }
    const selected = getSelection().toString().length > 0;
    // A press that pans or scrolls what the group lies on moves every member by the same step; a grabbed item moves alone.
    let pan = false;
    if (b.members.length >= 2) {
      const d = b.members.map((m, i) => {
        const r = m.getBoundingClientRect();
        return [r.left - b.rects[i].left, r.top - b.rects[i].top];
      });
      const moved = d.filter((v) => Math.abs(v[0]) >= 3 || Math.abs(v[1]) >= 3);
      pan = moved.length >= b.members.length * 0.8 && moved.every((v) => Math.abs(v[0] - moved[0][0]) <= 2 && Math.abs(v[1] - moved[0][1]) <= 2);
    }
    return { attrs: attrState(b.el) !== b.attrs, ghost, selected, pan };
  };
  // Where to drag a DOM item to: past the middle of its neighbour in the group, so that a drop there changes the order. null
  // for an item that is not part of a DOM group (it is dragged by a fixed step).
  lp.dragVector = (k) => {
    const g = lp.itemGroup[k];
    const el = lp.items[k];
    if (!g || !el || !el.isConnected) return null;
    const mem = lp.members(g);
    const i = mem.indexOf(el);
    const other = mem[i + 1] || mem[i - 1];
    if (i < 0 || !other) return null;
    const a = el.getBoundingClientRect();
    const b = other.getBoundingClientRect();
    let dx = (b.left + b.width / 2 - (a.left + a.width / 2)) * 1.2;
    let dy = (b.top + b.height / 2 - (a.top + a.height / 2)) * 1.2;
    const len = Math.hypot(dx, dy);
    if (len < 24) {
      dx = dx || 24;
      dy = dy || 24;
    }
    // Stay on screen.
    const c = { x: a.left + a.width / 2, y: a.top + a.height / 2 };
    dx = Math.max(-c.x + 2, Math.min(innerWidth - 2 - c.x, dx));
    dy = Math.max(-c.y + 2, Math.min(innerHeight - 2 - c.y, dy));
    return { dx, dy };
  };
  // Turns a group that was grabbed into items (up to 3 of its members, 8 on the page) living in the group's ancestor.
  lp.acceptGroup = (g) => {
    const c = lp.cands[g];
    let si = lp.surfaces.indexOf(c.anc);
    if (si < 0) {
      lp.surfaces.push(c.anc);
      si = lp.surfaces.length - 1;
    }
    const mem = lp.members(c);
    const picks = [];
    for (const i of [0, Math.floor(mem.length / 2), mem.length - 1]) {
      if (mem[i] && !picks.includes(mem[i])) picks.push(mem[i]);
    }
    const out = [];
    for (const el of picks) {
      if (lp.items.length >= probeMaxItems) break;
      const k = lp.items.length;
      lp.items.push(el);
      lp.itemSurface.push(si);
      lp.itemGroup.push(c);
      out.push({ k, si, label: label(el) });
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
    // A dialog that a part draws again (a new element with the text of one that was showing) is not a new dialog.
    const sameText = (e) => lp.dialogsBefore.some((b) => clean(b.textContent, 200) === clean(e.textContent, 200));
    lp.dialog = Array.from(document.querySelectorAll(dialogSelector)).find((e) => shown(e) && !lp.dialogsBefore.includes(e) && !sameText(e)) || null;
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
