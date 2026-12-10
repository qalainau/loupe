// Installed before the page scripts (Page.addScriptToEvaluateOnNewDocument). Remembers the boxes of text drawn with
// fillText/strokeText per canvas, in CSS px, for the text-overlap check. Drawing over or clearing an area drops the older text.
(() => {
  if (window.__loupeCanvasText) return;
  const records = new WeakMap();
  const listFor = (canvas) => { let list = records.get(canvas); if (!list) records.set(canvas, list = []); return list; };
  const proto = CanvasRenderingContext2D.prototype;
  const covers = (context, x, y, w, h) => {
    const t = context.getTransform();
    const xs = [x, x + w].map((v) => v * t.a + t.e);
    const ys = [y, y + h].map((v) => v * t.d + t.f);
    return Math.min(...xs) <= 1 && Math.min(...ys) <= 1 && Math.max(...xs) >= context.canvas.width - 1 && Math.max(...ys) >= context.canvas.height - 1;
  };
  const record = (context, text, x, y, maxWidth) => {
    const canvas = context.canvas;
    if (!(canvas instanceof HTMLCanvasElement) || String(text).trim() === '') return;
    const m = context.measureText(String(text));
    let left = x - m.actualBoundingBoxLeft;
    let right = x + m.actualBoundingBoxRight;
    if (typeof maxWidth === 'number' && maxWidth < right - left) right = left + maxWidth;
    const top = y - m.actualBoundingBoxAscent;
    const bottom = y + m.actualBoundingBoxDescent;
    const t = context.getTransform();
    const corners = [[left, top], [right, top], [left, bottom], [right, bottom]].map(([cx, cy]) => [cx * t.a + cy * t.c + t.e, cx * t.b + cy * t.d + t.f]);
    // canvas pixels to CSS px (a canvas drawn at 2x on a high-density screen)
    const rect = canvas.getBoundingClientRect();
    const sx = rect.width && canvas.width ? rect.width / canvas.width : 1;
    const sy = rect.height && canvas.height ? rect.height / canvas.height : 1;
    const box = { text: String(text), left: Math.min(...corners.map((c) => c[0])) * sx, right: Math.max(...corners.map((c) => c[0])) * sx, top: Math.min(...corners.map((c) => c[1])) * sy, bottom: Math.max(...corners.map((c) => c[1])) * sy };
    // Rotated text (axis labels): the outer box may overlap a neighbour while the glyphs do not, so keep the rotated corners too.
    if (Math.abs(t.b) > 1e-6 || Math.abs(t.c) > 1e-6) box.corners = [corners[0], corners[1], corners[3], corners[2]].map(([cx, cy]) => [cx * sx, cy * sy]);
    // Nothing is drawn outside clip() (frozen table columns, text pushed under a summary).
    const clip = clips.get(context)?.current;
    if (clip) {
      box.left = Math.max(box.left, clip[0]); box.right = Math.min(box.right, clip[1]);
      box.top = Math.max(box.top, clip[2]); box.bottom = Math.min(box.bottom, clip[3]);
      if (box.right - box.left <= 0 || box.bottom - box.top <= 0) return;
    }
    const list = listFor(canvas);
    if (list.length > 20000) list.splice(0, 10000);
    list.push(box);
  };
  for (const name of ['fillText', 'strokeText']) {
    const original = proto[name];
    proto[name] = function (text, x, y, maxWidth) {
      try { record(this, text, x, y, maxWidth); } catch {}
      return original.apply(this, arguments);
    };
  }
  // Text under an area later painted/cleared opaquely is not visible, so drop it from the records (a frozen right column paints a background over scrolled text).
  const opaqueFill = (context) => {
    if (context.globalAlpha < 1) return false;
    const style = context.fillStyle;
    if (typeof style !== 'string') return true;
    if (/^#[0-9a-f]{8}$/i.test(style)) return parseInt(style.slice(7), 16) === 255;
    const alpha = style.match(/^(?:rgba|hsla)\([^)]*[,/]\s*([\d.]+)\s*\)$/);
    return !alpha && style !== 'transparent' ? true : alpha ? Number(alpha[1]) >= 1 : false;
  };
  // Rectangle to a CSS-px box under the current transform.
  const toBox = (context, x, y, w, h) => {
    const canvas = context.canvas;
    const t = context.getTransform();
    const rect = canvas.getBoundingClientRect();
    const sx = rect.width && canvas.width ? rect.width / canvas.width : 1;
    const sy = rect.height && canvas.height ? rect.height / canvas.height : 1;
    const xs = [x, x + w].map((v) => (v * t.a + t.e) * sx);
    const ys = [y, y + h].map((v) => (v * t.d + t.f) * sy);
    return [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)];
  };
  const coverText = (context, x, y, w, h, box) => {
    const canvas = context.canvas;
    const list = records.get(canvas);
    if (!list?.length) return;
    const [left, right, top, bottom] = box ?? toBox(context, x, y, w, h);
    records.set(canvas, list.filter((box) => {
      const width = Math.min(box.right, right) - Math.max(box.left, left);
      const height = Math.min(box.bottom, bottom) - Math.max(box.top, top);
      if (!(width > 0 && height > 0)) return true;
      if (width * height >= (box.right - box.left) * (box.bottom - box.top) * 0.5) return false;
      // Partly covered: when the fill spans the whole height (or width) of the text, only the rest stays visible, so
      // the box shrinks to it (a frozen right column hides the end of a scrolled number). Rotated text keeps its box.
      if (!box.corners && top <= box.top && bottom >= box.bottom) {
        if (left <= box.left) box.left = right; else if (right >= box.right) box.right = left;
      } else if (!box.corners && left <= box.left && right >= box.right) {
        if (top <= box.top) box.top = bottom; else if (bottom >= box.bottom) box.bottom = top;
      }
      return box.right - box.left > 0 && box.bottom - box.top > 0;
    }));
  };
  for (const name of ['clearRect', 'fillRect']) {
    const original = proto[name];
    proto[name] = function (x, y, w, h) {
      try {
        if (covers(this, x, y, w, h)) records.set(this.canvas, []);
        else if (name === 'clearRect' || opaqueFill(this)) coverText(this, x, y, w, h);
      } catch {}
      return original.apply(this, arguments);
    };
  }
  // Opaque fill() of a path rectangle (rect, roundRect) covers text the same way.
  const paths = new WeakMap();
  const beginPath = proto.beginPath;
  proto.beginPath = function () { paths.set(this, []); return beginPath.apply(this, arguments); };
  for (const name of ['rect', 'roundRect']) {
    const original = proto[name];
    if (!original) continue;
    proto[name] = function (x, y, w, h) {
      try { (paths.get(this) ?? paths.set(this, []).get(this)).push(toBox(this, x, y, w, h)); } catch {}
      return original.apply(this, arguments);
    };
  }
  // clip(): narrows the current clip to the last rectangle of the path; save/restore bring it back (Path2D is opaque, so it is ignored).
  const clips = new WeakMap();
  const clipState = (context) => clips.get(context) ?? clips.set(context, { current: null, stack: [] }).get(context);
  const save = proto.save;
  proto.save = function () { try { const state = clipState(this); state.stack.push(state.current); } catch {} return save.apply(this, arguments); };
  const restore = proto.restore;
  proto.restore = function () { try { const state = clipState(this); if (state.stack.length) state.current = state.stack.pop(); } catch {} return restore.apply(this, arguments); };
  const clip = proto.clip;
  proto.clip = function () {
    try {
      const boxes = paths.get(this) ?? [];
      if (!(arguments[0] instanceof Path2D) && boxes.length) {
        // Without beginPath(), rect() then clip() leaves earlier rectangles in the path, so use the last one (errs towards missing an overlap).
        const union = boxes[boxes.length - 1];
        const state = clipState(this);
        const now = state.current;
        state.current = now ? [Math.max(now[0], union[0]), Math.min(now[1], union[1]), Math.max(now[2], union[2]), Math.min(now[3], union[3])] : union;
      }
    } catch {}
    return clip.apply(this, arguments);
  };
  const fill = proto.fill;
  proto.fill = function () {
    try { if (opaqueFill(this) && !(arguments[0] instanceof Path2D)) for (const box of paths.get(this) ?? []) coverText(this, 0, 0, 0, 0, box); } catch {}
    return fill.apply(this, arguments);
  };
  for (const property of ['width', 'height']) {
    const descriptor = Object.getOwnPropertyDescriptor(HTMLCanvasElement.prototype, property);
    Object.defineProperty(HTMLCanvasElement.prototype, property, { ...descriptor, set(value) { records.set(this, []); return descriptor.set.call(this, value); } });
  }
  window.__loupeCanvasText = (canvas) => records.get(canvas) ?? [];
})();
