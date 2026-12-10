// In-page inspection of the media-feature checks. Evaluated as `(<this function>)(params)` on a variant that emulates
// the feature: motion (prefers-reduced-motion: reduce), forced-focus and forced-selected (forced-colors: active).
// params: { scope, checks, allow }. Returns [{ check, kind, sample, detail }].
(params) => {
  // ---- pure decisions (no DOM) ------------------------------------------------------------------------------------
  const decide = (() => {
    // Up to 0.01s (10ms) counts as stopped: scripts that wait for transitionend/animationend need a non-zero duration.
    const seconds = (value) => String(value ?? '').split(',').map((part) => { const text = part.trim(); const number = parseFloat(text); return Number.isFinite(number) ? (text.endsWith('ms') ? number / 1000 : number) : 0; });
    const motionLeft = ({ transitionProperty, transitionDuration, animationName, animationDuration, scrollBehavior }) => {
      const left = [];
      const properties = String(transitionProperty ?? 'none').split(',').map((part) => part.trim());
      const durations = seconds(transitionDuration);
      if (properties.some((property, index) => property !== 'none' && (durations[index % durations.length] ?? 0) > 0.01)) left.push(`transition ${transitionDuration}`);
      const names = String(animationName ?? 'none').split(',').map((part) => part.trim());
      const animationSeconds = seconds(animationDuration);
      if (names.some((name, index) => name !== 'none' && (animationSeconds[index % animationSeconds.length] ?? 0) > 0.01)) left.push(`animation ${animationName} ${animationDuration}`);
      if (scrollBehavior === 'smooth') left.push('scroll-behavior smooth');
      return left.length ? left.join('; ') : null;
    };
    // Forced colours replace background, text colour and box-shadow with system colours, so a mark made of those alone
    // looks the same in both states.
    const MARK_KEYS = ['outline', 'border', 'color', 'background', 'decoration', 'weight', 'opacity', 'before', 'after', 'parent'];
    const sameMark = (a, b) => MARK_KEYS.every((key) => String(a?.[key] ?? '') === String(b?.[key] ?? ''));
    return { motionLeft, sameMark };
  })();
  const { motionLeft, sameMark } = decide;

  // ---- DOM reading ------------------------------------------------------------------------------------------------
  const scope = params.scope || 'body';
  const defaultScope = scope === 'body';
  const on = (name) => params.checks.includes(name);
  const allow = params.allow || [];
  const found = [];
  const LIMIT = 30;
  const classesOf = (element) => [...(element.classList || [])];
  const describe = (element) => `${element.tagName.toLowerCase()}${classesOf(element).slice(0, 2).map((name) => `.${name}`).join('')}`;
  const isAllowed = (check, element) => allow.some((entry) => {
    if (entry.check !== check) return false;
    if (!entry.selector) return true;
    try { return element.closest(entry.selector) !== null; } catch { return false; }
  });
  const inScope = (element) => { try { return element.closest(scope) !== null; } catch { return false; } };
  const add = (check, name, detail) => found.push({ check, kind: name.split(' ')[0].split('.').slice(0, 3).join('.'), sample: name, detail });
  const visible = (element) => {
    const box = element.getBoundingClientRect();
    if (box.width <= 0 || box.height <= 0) return false;
    for (let parent = element; parent; parent = parent.parentElement) {
      const style = getComputedStyle(parent);
      if (style.visibility === 'hidden' || style.display === 'none' || Number(style.opacity) === 0) return false;
    }
    return true;
  };

  // motion
  if (on('motion')) {
    const seen = new Set();
    let candidates;
    try { candidates = defaultScope ? [...document.querySelectorAll('body *')] : [...document.querySelectorAll(scope)]; } catch { candidates = []; }
    for (const element of candidates.slice(0, 5000)) {
      if (isAllowed('motion', element)) continue;
      for (const pseudo of [null, '::before', '::after']) {
        const style = getComputedStyle(element, pseudo);
        if (pseudo && (style.content === 'none' || style.content === 'normal')) continue;
        const left = motionLeft({ transitionProperty: style.transitionProperty, transitionDuration: style.transitionDuration, animationName: style.animationName, animationDuration: style.animationDuration, scrollBehavior: style.scrollBehavior });
        const name = `${describe(element)}${pseudo ?? ''}`;
        if (left && !seen.has(name)) { seen.add(name); add('motion', name, left); }
      }
    }
    // element.animate(): calls remembered by the init script hook, plus animations that are still running.
    const scriptAnimations = [];
    for (const call of window.__loupeAnimateCalls || []) {
      const target = call.target.deref();
      if (target && target.isConnected && (call.duration > 10 || call.iterations === Infinity)) scriptAnimations.push({ target, duration: call.duration, iterations: call.iterations });
    }
    for (const animation of document.getAnimations?.() ?? []) {
      if (animation.playState !== 'running' || animation.constructor?.name === 'CSSAnimation' || animation.constructor?.name === 'CSSTransition') continue;
      const timing = animation.effect?.getComputedTiming?.() ?? {};
      if (animation.effect?.target && (timing.duration > 10 || timing.iterations === Infinity)) scriptAnimations.push({ target: animation.effect.target, duration: timing.duration, iterations: timing.iterations });
    }
    for (const { target, duration, iterations } of scriptAnimations) {
      if (!target.closest || !inScope(target) || isAllowed('motion', target)) continue;
      const name = `${describe(target)} element.animate()`;
      if (!seen.has(name)) { seen.add(name); add('motion', name, `${Math.round(duration)}ms x${iterations}`); }
    }
  }

  if (!on('forced-focus') && !on('forced-selected')) return found;

  // Forced-colour marks
  const probe = document.createElement('div');
  probe.style.cssText = 'position:absolute;width:1px;height:1px;background:Canvas;color:CanvasText';
  document.body.appendChild(probe);
  const canvas = getComputedStyle(probe).backgroundColor;
  probe.remove();
  const opaqueRgb = (color) => color.replace(/^rgba\(([^,]+,[^,]+,[^,]+),\s*[\d.]+\)$/, 'rgb($1)');
  const background = (style) => {
    const color = style.backgroundColor;
    const alpha = color.match(/rgba\([^)]*,\s*([\d.]+)\)/);
    const shown = alpha && Number(alpha[1]) === 0 ? 'canvas' : (opaqueRgb(color) === opaqueRgb(canvas) ? 'canvas' : color);
    return `${shown} ${style.backgroundImage}`;
  };
  const lines = (style) => {
    const outline = style.outlineStyle === 'none' || parseFloat(style.outlineWidth) === 0 ? 'none' : `${style.outlineStyle} ${style.outlineWidth} ${style.outlineColor} ${style.outlineOffset}`;
    const border = ['Top', 'Right', 'Bottom', 'Left'].map((side) => (style[`border${side}Style`] === 'none' || style[`border${side}Style`] === 'hidden' || parseFloat(style[`border${side}Width`]) === 0 ? '-' : `${style[`border${side}Style`]} ${style[`border${side}Width`]} ${style[`border${side}Color`]}`)).join('|');
    return { outline, border };
  };
  const pseudoMark = (element, which) => {
    const style = getComputedStyle(element, which);
    if (style.content === 'none' || style.content === 'normal') return '';
    const { outline, border } = lines(style);
    return `${style.content} ${background(style)} ${border} ${outline} ${style.width}x${style.height} ${style.opacity}`;
  };
  const mark = (element) => {
    // A transition that is still running (reduced motion leaves 0.01ms) is finished before reading, or the value is stale.
    for (const target of [element, element.parentElement].filter(Boolean)) for (const animation of target.getAnimations?.() ?? []) { try { animation.finish(); } catch {} }
    const style = getComputedStyle(element);
    const parent = element.parentElement ? lines(getComputedStyle(element.parentElement)) : { outline: '', border: '' };
    return { ...lines(style), color: style.color, background: background(style), decoration: style.textDecorationLine, weight: style.fontWeight, opacity: style.opacity, before: pseudoMark(element, '::before'), after: pseudoMark(element, '::after'), parent: `${parent.outline} ${parent.border}` };
  };

  // forced-focus
  if (on('forced-focus')) {
    const focusable = 'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"]), [contenteditable="true"]';
    const keys = new Set();
    let count = 0;
    for (const element of document.querySelectorAll(focusable)) {
      if (count >= LIMIT) break;
      if (!inScope(element) || isAllowed('forced-focus', element) || !visible(element)) continue;
      const key = describe(element) + (element.getAttribute('type') ?? '');
      if (keys.has(key)) continue;
      keys.add(key);
      count++;
      document.activeElement?.blur?.();
      const before = mark(element);
      element.focus({ preventScroll: true, focusVisible: true });
      if (document.activeElement !== element) continue;
      const after = mark(element);
      element.blur();
      if (sameMark(before, after)) add('forced-focus', describe(element), `focus looks the same (outline ${after.outline})`);
    }
  }

  // forced-selected
  if (on('forced-selected')) {
    const STATE = /(^|[-_])(selected|active|current|checked|pressed)$/;
    const stateClass = (name) => STATE.test(name);
    const ARIA = ['aria-selected', 'aria-pressed', 'aria-checked', 'data-selected', 'data-active'];
    const isOn = (element) => ARIA.some((name) => element.getAttribute(name) === 'true') || (element.hasAttribute('aria-current') && element.getAttribute('aria-current') !== 'false') || classesOf(element).some(stateClass);
    const shape = (element) => `${element.tagName}|${element.getAttribute('role') ?? ''}|${classesOf(element).filter((name) => !stateClass(name)).sort().join(' ')}`;
    const keys = new Set();
    const candidates = document.querySelectorAll('[aria-selected="true"], [aria-current]:not([aria-current="false"]), [aria-pressed="true"], [aria-checked="true"]:not(input), [data-selected="true"], [data-active="true"], [class*="selected"], [class*="active"], [class*="current"], [class*="checked"], [class*="pressed"]');
    for (const element of candidates) {
      if (keys.size >= LIMIT) break;
      if (!inScope(element) || !isOn(element) || isAllowed('forced-selected', element) || !visible(element)) continue;
      const key = describe(element);
      if (keys.has(key)) continue;
      const peer = [...(element.parentElement?.children ?? [])].find((other) => other !== element && shape(other) === shape(element) && !isOn(other) && visible(other));
      if (!peer) continue;
      keys.add(key);
      if (sameMark(mark(element), mark(peer))) add('forced-selected', key, 'looks the same as an unselected one');
    }
  }
  return found;
}
