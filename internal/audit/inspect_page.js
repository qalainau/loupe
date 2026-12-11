// Inventory of one rendered page for writing scenarios: controls with short stable selectors, buttons, editable surfaces.
(() => {
  const esc = s => String(s).replace(/\\/g, '\\\\').replace(/"/g, '\\"');
  const norm = s => (s || '').replace(/\*/g, '').replace(/\s+/g, ' ').trim();
  const visible = e => !!(e.getClientRects().length && getComputedStyle(e).visibility !== 'hidden');
  const unstableID = id => /^(headlessui|radix|react-aria|ember\d|:r|«|mat-|ui-id)/i.test(id) || /\d{6,}/.test(id) || /[0-9a-f]{8}-[0-9a-f]{4}-/i.test(id)
    || /[-_][a-z0-9]{8,}$/i.test(id) && /\d/.test(id.split(/[-_]/).pop()) && /[a-z]/i.test(id.split(/[-_]/).pop());
  const unique = s => { try { return document.querySelectorAll(s).length === 1; } catch (_) { return false; } };
  const chrome = e => !!e.closest('nav, aside, [role=navigation], [role=search], .fi-sidebar, .fi-topbar, .fi-global-search, .phpdebugbar, #debugbar, [class*=debugbar], #telescope');
  const toolbar = e => !!e.closest('[role=toolbar], .fi-fo-rich-editor, .tiptap, .ProseMirror, .trix-button-row');
  const labelTexts = Array.from(document.querySelectorAll('label')).map(l => norm(l.innerText || l.textContent).toLowerCase());

  // The shortest selector that matches exactly this element and does not depend on the page structure ('' when none).
  const selectorFor = (e, label, allowLabel, kindButton) => {
    for (const a of ['data-testid', 'data-test', 'data-cy']) {
      if (e.hasAttribute(a)) { const s = '[' + a + '="' + esc(e.getAttribute(a)) + '"]'; if (unique(s)) return s; }
    }
    if (e.id && !unstableID(e.id) && !(kindButton && /-\d+$/.test(e.id))) {
      const s = /^[A-Za-z_][\w-]*$/.test(e.id) ? '#' + e.id : '[id="' + esc(e.id) + '"]';
      if (unique(s)) return s;
    }
    const nm = e.getAttribute('name');
    if (nm && !unstableID(nm)) { const s = '[name="' + esc(nm) + '"]'; if (unique(s)) return s; }
    if (nm && !unstableID(nm) && (e.type === 'checkbox' || e.type === 'radio') && e.hasAttribute('value')) {
      const s = '[name="' + esc(nm) + '"][value="' + esc(e.getAttribute('value')) + '"]';
      if (unique(s)) return s;
    }
    const wm = Array.from(e.attributes).find(a => a.name === 'wire:model' || a.name.startsWith('wire:model.'));
    if (wm && wm.value && !unstableID(wm.value)) { const s = '[' + CSS.escape(wm.name) + '="' + esc(wm.value) + '"]'; if (unique(s)) return s; }
    const wc = e.getAttribute('wire:click');
    if (wc && !unstableID(wc)) { const s = '[wire\\:click="' + esc(wc) + '"]'; if (unique(s)) return s; }
    const al = e.getAttribute('aria-label');
    if (al) { const s = '[aria-label="' + esc(al) + '"]'; if (unique(s)) return s; }
    if (allowLabel && label) {
      const needle = label.toLowerCase();
      if (labelTexts.filter(t => t.includes(needle)).length === 1) return 'label=' + label;
    }
    return '';
  };

  // A button or combobox that opens a list of [role=option] items instead of being a <select>.
  const listboxTrigger = e => e.tagName !== 'INPUT' && e.tagName !== 'SELECT' && e.tagName !== 'TEXTAREA'
    && (e.getAttribute('aria-haspopup') === 'listbox' || e.getAttribute('role') === 'combobox');
  // The visible controls the step key label: <text> would find, in the order the runner sees them (it fails a step
  // when it is more than one, unless the step says nth).
  const labelMatches = text => {
    const needle = text.trim().toLowerCase();
    const found = new Set();
    if (!needle) return [];
    for (const lb of document.querySelectorAll('label')) {
      if ((lb.innerText || lb.textContent || '').replace(/\*/g, '').trim().toLowerCase() !== needle) continue;
      const id = lb.getAttribute('for');
      const t = (id && document.getElementById(id)) || lb.querySelector('input, select, textarea') || (lb.parentElement && lb.parentElement.querySelector('input, select, textarea'));
      if (t && visible(t)) found.add(t);
    }
    for (const el of document.querySelectorAll('input, select, textarea')) {
      if ([el.getAttribute('aria-label'), el.getAttribute('placeholder'), el.getAttribute('name')].some(v => (v || '').trim().toLowerCase() === needle) && visible(el)) found.add(el);
    }
    return Array.from(found);
  };
  const valueOf = e => {
    const tag = e.tagName;
    let v = '';
    if (tag === 'INPUT') {
      if (e.type === 'password') return '';
      v = (e.type === 'checkbox' || e.type === 'radio') ? (e.checked ? 'checked' : 'unchecked') : e.type === 'file' ? (e.files && e.files.length ? e.files.length + ' file(s)' : '') : e.value;
    } else if (tag === 'SELECT') {
      v = Array.from(e.selectedOptions).map(o => (o.text || '').trim()).join(', ');
    } else if (tag === 'TEXTAREA') {
      v = e.value;
    } else if (listboxTrigger(e)) {
      v = e.querySelector('[class*=placeholder]') ? '' : (e.innerText || e.textContent || '');
    } else {
      v = e.innerText || e.textContent || '';
    }
    v = String(v || '').replace(/\s+/g, ' ').trim();
    return v.length > 40 ? v.slice(0, 40) + '…' : v;
  };

  const fields = [];
  const unstableItems = [];
  let unstable = 0;
  const controls = Array.from(document.querySelectorAll('input, select, textarea, [contenteditable=""], [contenteditable="true"], [aria-haspopup=listbox], [role=combobox]'))
    .filter(e => !(e.tagName === 'INPUT' && ['hidden', 'submit', 'button', 'image', 'reset'].includes(e.type)) && !chrome(e)
      && !(e.type === 'checkbox' && e.closest('tbody tr, [role=row]')));
  for (const e of controls) {
    const tag = e.tagName;
    const label = norm(e.labels && e.labels[0] ? (e.labels[0].innerText || e.labels[0].textContent) : '') || norm(e.getAttribute('aria-label')) || norm(e.placeholder) || '';
    const sharing = label && tag !== 'DIV' && tag !== 'SPAN' ? labelMatches(label) : [];
    const labelNth = sharing.indexOf(e) + 1;
    let selector = selectorFor(e, label, tag !== 'DIV' && tag !== 'SPAN');
    // Repeated rows give every control the same label and a random id: name it by label and place instead.
    if ((!selector || selector.length > 120) && sharing.length > 1 && labelNth > 0 && !label.includes('"')) selector = 'label=' + label + ' nth=' + labelNth;
    if (!selector || selector.length > 120) {
      unstable++;
      const what = listboxTrigger(e) ? 'select (listbox)' : tag.toLowerCase() + (tag === 'INPUT' ? '[type=' + e.type + ']' : '');
      const who = (label || e.getAttribute('name') || '').slice(0, 30);
      unstableItems.push(who ? who + ' (' + what + ')' : what);
      continue;
    }
    const type = listboxTrigger(e) ? 'select (listbox)' : tag === 'SELECT' ? (e.multiple ? 'select-multiple' : 'select') : tag === 'TEXTAREA' ? 'textarea' : tag === 'INPUT' ? e.type : tag === 'DIV' || tag === 'SPAN' ? 'contenteditable' : tag.toLowerCase();
    const constraints = [];
    for (const k of ['minlength', 'maxlength', 'min', 'max', 'step', 'pattern']) {
      if (e.hasAttribute && e.hasAttribute(k)) constraints.push(k + '=' + e.getAttribute(k).slice(0, 30));
    }
    if (tag === 'SELECT') constraints.push('options=' + e.options.length);
    if (e.matches && e.matches(':disabled')) constraints.push('disabled');
    else if (e.readOnly) constraints.push('readonly');
    if (!visible(e)) constraints.push('hidden');
    fields.push({
      hidden: constraints.includes('hidden'),
      name: e.getAttribute('name') || (e.id && !unstableID(e.id) ? e.id : ''),
      label: label.slice(0, 40),
      type,
      required: !!(e.required || e.getAttribute('aria-required') === 'true'),
      constraints,
      selector,
      value: valueOf(e),
      label_not_unique: sharing.length > 1,
      label_nth: sharing.length > 1 ? labelNth : 0,
      label_count: sharing.length,
    });
  }

  fields.sort((a, b) => (a.hidden ? 1 : 0) - (b.hidden ? 1 : 0));
  const buttons = [];
  let unstableButtons = 0;
  const seen = new Set();
  const candidates = Array.from(document.querySelectorAll('button, [role=button], input[type=submit], input[type=button], a.fi-btn, a.btn, a[role=button]'))
    .filter(e => !chrome(e) && !toolbar(e) && visible(e) && !e.matches(':disabled') && !listboxTrigger(e));
  for (const e of candidates) {
    const text = norm(e.getAttribute('aria-label') || e.innerText || e.textContent || e.value);
    if (!text) continue;
    let kind = 'unknown';
    const wc = (e.getAttribute('wire:click') || '') + ' ' + Array.from(e.attributes).filter(a => /^(x-on:|@)click/.test(a.name)).map(a => a.value).join(' ');
    if (e.getAttribute('aria-haspopup') === 'dialog' || /mountAction|mountTableAction|open-modal|showModal|openModal/.test(wc)
      || (e.getAttribute('aria-controls') && document.getElementById(e.getAttribute('aria-controls'))?.matches('dialog,[role=dialog],[role=alertdialog]'))) kind = 'opens dialog';
    else if (e.tagName === 'A') kind = 'link';
    else if ((e.type === 'submit') || (e.tagName === 'BUTTON' && !e.hasAttribute('type') && e.form)) kind = 'submit';
    const key = kind + '|' + text;
    if (seen.has(key)) continue;
    seen.add(key);
    let selector = selectorFor(e, '', false, true);
    if (!selector) {
      selector = 'text=' + text.slice(0, 40);
      // The step key text finds the first button whose text equals it, so no other button may have the same text.
      const same = candidates.filter(o => norm(o.getAttribute('aria-label') || o.innerText || o.textContent || o.value).toLowerCase() === text.slice(0, 40).toLowerCase()).length;
      if (same !== 1) { unstableButtons++; unstableItems.push(text.slice(0, 30) + ' (' + (e.tagName === 'A' ? 'link' : 'button') + ')'); continue; }
    }
    buttons.push({ label: text.slice(0, 40), kind, selector });
  }

  const surfaces = [];
  const canvases = Array.from(document.querySelectorAll('canvas')).filter(c => visible(c) && !c.closest('[class*=chart i], [x-data*=chart i], [data-chart], [wire\\:ignore]'));
  if (canvases.length) {
    const r = canvases[0].getBoundingClientRect();
    surfaces.push({ kind: 'canvas', count: canvases.length, w: Math.round(r.width), h: Math.round(r.height) });
  }
  const grids = Array.from(document.querySelectorAll('[role=grid], [role=treegrid], .handsontable, .ag-root')).filter(e => visible(e) && e.tagName !== 'TABLE');
  if (grids.length) {
    const r = grids[0].getBoundingClientRect();
    surfaces.push({ kind: 'grid', count: grids.length, w: Math.round(r.width), h: Math.round(r.height) });
  }

  // The first data table of the page: its headers and first rows, for pages that list records.
  let table = null;
  const tbl = Array.from(document.querySelectorAll('table')).find(t => visible(t) && !chrome(t) && t.querySelector('tbody tr'));
  if (tbl) {
    const cut = (s, n) => { s = norm(s); return s.length > n ? s.slice(0, n) + '…' : s; };
    const head = Array.from(tbl.querySelectorAll('thead th')).slice(0, 12).map(th => cut(th.innerText || th.textContent, 40));
    const bodyRows = Array.from(tbl.querySelectorAll('tbody tr'));
    table = {
      headers: head,
      total: bodyRows.length,
      rows: bodyRows.slice(0, 3).map(tr => Array.from(tr.children).slice(0, 12).map(td => cut(td.innerText || td.textContent, 80))),
    };
  }

  const same = a => a.origin === location.origin;
  const create = [], edit = [], nav = [];
  for (const a of document.querySelectorAll('a[href]')) {
    if (!same(a) || a.target === '_blank') continue;
    const p = a.pathname.replace(/\/+$/, '');
    if (a.closest('nav, aside, [role=navigation]')) nav.push(a.pathname + a.search);
    if (/\/create$/.test(p) && !create.includes(p)) create.push(p);
    if (/\/edit$/.test(p) && edit.length < 1 && !edit.includes(p)) edit.push(p);
  }

  return {
    path: location.pathname + location.search,
    title: document.title,
    forms: document.forms.length,
    fields, buttons, surfaces,
    unstable: unstable + unstableButtons,
    unstable_items: unstableItems.slice(0, 5),
    table,
    unstable_fields: unstable,
    create, edit, nav: Array.from(new Set(nav)),
  };
})()
