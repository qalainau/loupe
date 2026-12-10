// Installed before the page scripts for variants that do not emulate media features. CSS transitions and animations are
// finished the moment they start, so settle, inspection and screenshots all see the final state instead of a mid-fade colour.
// Animations with no end (spinners) are left alone.
(() => {
  if (window.__loupeFinishMotion) return;
  window.__loupeFinishMotion = true;
  const finish = (event) => {
    const target = event.target;
    for (const animation of document.getAnimations()) {
      const effect = animation.effect;
      if (!effect || effect.target !== target || animation.playState === 'finished') continue;
      const name = event.type === 'transitionrun' ? animation.transitionProperty : animation.animationName;
      if (name !== (event.propertyName ?? event.animationName) || (effect.pseudoElement ?? '') !== (event.pseudoElement ?? '')) continue;
      if (Number.isFinite(effect.getComputedTiming().endTime)) { try { animation.finish(); } catch {} }
    }
  };
  document.addEventListener('animationstart', finish, true);
  document.addEventListener('transitionrun', finish, true);
})();
