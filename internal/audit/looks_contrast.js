// Contrast check. Evaluated as `(<this function>)(params)` after axe-core was injected into the page.
// params: { scope, exclude, min, vars, allow, darkClass, settle }. `vars` (optional) are CSS custom properties set on :root for the run;
// `darkClass` (optional) is added to <html> for the run; `settle` finishes running transitions before measuring even without either.
// Returns { error } or { nodes: [{ selector, ratio, text }] }: only color-contrast nodes with 0 < ratio < min.
async (params) => {
  if (typeof axe === 'undefined') return { error: 'axe-core is not loaded' };
  const root = document.documentElement;
  const nextFrame = () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  // Colour transitions started by a changed variable are finished, so axe measures the final colours.
  const settle = async () => {
    void getComputedStyle(root).color;
    await nextFrame();
    for (const animation of document.getAnimations()) {
      if (animation.constructor?.name === 'CSSTransition' || animation.transitionProperty) { try { animation.finish(); } catch {} }
    }
    await nextFrame();
  };
  const vars = Object.entries(params.vars || {});
  const darkClass = params.darkClass || '';
  const addDark = darkClass !== '' && !root.classList.contains(darkClass);
  const changes = vars.length > 0 || addDark;
  const before = vars.map(([name]) => [name, root.style.getPropertyValue(name), root.style.getPropertyPriority(name)]);
  try {
    if (changes) {
      for (const [name, value] of vars) root.style.setProperty(name, value);
      if (addDark) root.classList.add(darkClass);
    }
    if (changes || params.settle) await settle();
    const result = await axe.run(
      { include: [[params.scope]], exclude: (params.exclude || []).map((selector) => [selector]) },
      { resultTypes: ['violations'], runOnly: ['color-contrast'], iframes: false },
    );
    const allow = (params.allow || []).filter((entry) => entry.check === 'contrast');
    const nodes = [];
    for (const violation of result.violations) {
      for (const node of violation.nodes) {
        const ratio = node.any?.[0]?.data?.contrastRatio;
        if (typeof ratio !== 'number' || !(ratio > 0 && ratio < params.min)) continue;
        const selector = String(node.target.slice(-1)[0]);
        let element = null;
        if (node.target.length === 1) { try { element = document.querySelector(selector); } catch {} }
        const text = (element?.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 40);
        const allowed = element && allow.some((entry) => {
          if (entry.text && !(element.textContent || '').includes(entry.text)) return false;
          if (!entry.selector) return true;
          try { return element.closest(entry.selector) !== null; } catch { return false; }
        });
        if (allowed) continue;
        nodes.push({ selector: selector.slice(0, 80), ratio, text });
      }
    }
    return { nodes };
  } catch (error) {
    return { error: String(error?.message || error) };
  } finally {
    if (changes) {
      for (const [name, value, priority] of before) {
        if (value) root.style.setProperty(name, value, priority); else root.style.removeProperty(name);
      }
      if (addDark) root.classList.remove(darkClass);
      await settle();
    }
  }
}
