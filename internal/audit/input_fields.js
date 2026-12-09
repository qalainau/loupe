// The same inventory runs on the capture and on its isolated replay.
(() => {
  const visible = e => e.getClientRects().length && getComputedStyle(e).visibility === 'visible';
  const fields = Array.from(document.querySelectorAll('input,textarea,select,[contenteditable="true"]')).filter(visible);
  const describe = (e, i) => {
    const model = Array.from(e.attributes).find(a => a.name === 'wire:model' || a.name.startsWith('wire:model.'));
    const path = model?.value || e.name || e.id || '';
    const type = e.type || e.tagName.toLowerCase();
    const supported = ['search','text','textarea','email','number'].includes(type);
    const sensitive = /password|one-time-code|cc-|credit.card/i.test([type, e.autocomplete, path].join(' '));
    const skipped = sensitive ? 'sensitive field' : e.matches(':disabled,[readonly]') ? 'disabled or read-only' :
      !supported ? 'unsupported control' : e.hasAttribute('pattern') || Array.from(e.attributes).some(a => a.name.startsWith('x-mask')) ? 'formatted input' : '';
    const attributes = {};
    for (const name of ['required','minlength','maxlength','type','min','max','step']) {
      if (e.hasAttribute(name)) attributes[name] = name === 'required' ? 'true' : e.getAttribute(name);
    }
    return {index:i, field:path || type+' #'+(i+1), path, type, skipped, attributes};
  };
  return {fields:fields.map(describe), canvas:document.querySelectorAll('canvas').length};
})
