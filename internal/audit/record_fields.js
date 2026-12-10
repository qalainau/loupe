(async (rows, spec, reveal) => {
  const viewport = spec.viewport && document.querySelector(spec.viewport);
  if (spec.viewport && !viewport) return {reason:'viewport missing'};
  const original = viewport?.scrollTop;
  const values = Object.create(null);
  const settle = () => new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
  let found = false;
  try {
    if (viewport) {viewport.scrollTop = 0; await settle();}
    for (let windowIndex=0; windowIndex<128; windowIndex++) {
      const ids=new Set();
      for (const el of document.querySelectorAll(rows)) {
        const id=el.getAttribute(spec.key);
        const fields=el.querySelectorAll(spec.field);
        if (!id || ids.has(id) || fields.length!==1) return {reason:'ambiguous record or field'};
        ids.add(id);
        const value=String(fields[0].value ?? fields[0].textContent);
        if (Object.hasOwn(values,id) && values[id]!==value) return {reason:'inconsistent record during scan'};
        values[id]=value;
        if (reveal && id===spec.target) {found=true;return {values};}
      }
      if (!viewport || viewport.scrollTop+viewport.clientHeight>=viewport.scrollHeight-1) break;
      const old=viewport.scrollTop;
      viewport.scrollTop += Math.max(1,Math.floor(viewport.clientHeight*.8));
      await settle();
      if (viewport.scrollTop===old || windowIndex===127) return {reason:'incomplete virtual viewport scan'};
    }
    return reveal ? {reason:'record not reachable'} : {values};
  } finally {
    if (viewport && !found) {viewport.scrollTop=original;await settle();}
  }
})
