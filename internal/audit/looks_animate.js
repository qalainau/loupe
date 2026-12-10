// Installed before the page scripts on reduced-motion variants when the motion check is on. Remembers element.animate()
// calls (target, duration, iterations) so the inspection can see animations that already ended.
(() => {
  if (window.__loupeAnimateCalls) return;
  const calls = [];
  window.__loupeAnimateCalls = calls;
  const original = Element.prototype.animate;
  if (typeof original !== 'function') return;
  Element.prototype.animate = function (keyframes, options) {
    try {
      const timing = typeof options === 'number' ? { duration: options } : (options || {});
      if (calls.length < 2000) calls.push({ target: new WeakRef(this), duration: Number(timing.duration ?? 0) || 0, iterations: timing.iterations ?? 1 });
    } catch {}
    return original.apply(this, arguments);
  };
})();
