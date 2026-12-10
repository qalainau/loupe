(() => {
  const css = e => {
    if (e.id && document.querySelectorAll('#'+CSS.escape(e.id)).length===1) return '#'+CSS.escape(e.id);
    if (!e.parentElement) return e.localName;
    return css(e.parentElement)+' > '+e.localName+':nth-child('+(Array.from(e.parentElement.children).indexOf(e)+1)+')';
  };
  const visible=e=>!!e.getClientRects().length && getComputedStyle(e).visibility!=='hidden';
  const states={}, moves=[], notes=[];
  const groups=new Map(), perKindLimit=256, limited=new Set();
  const step=(action,selector,value='',position='',to_selector='')=>({action,selector,value,position,to_selector});
  const add=(kind,op,expect=[])=>{
    if(!groups.has(kind))groups.set(kind,[]);
    const group=groups.get(kind);
    if(group.length<perKindLimit)group.push({kind,op,expect});else limited.add(kind);
  };
  const controls=document.querySelectorAll('input:not([type=hidden]),textarea,select,button,summary,details,dialog,[role=tab],[role=tabpanel],[role=dialog],[role=menu],[aria-controls],[aria-expanded],[draggable=true],[data-dropzone]');
  for(const e of controls) {
    const sel=css(e), shown=visible(e), disabled=e.matches(':disabled,[aria-disabled=true]');
    states[sel]={shown,disabled};
    if(!shown || disabled)continue;
    const tag=e.localName;
    if(e.type==='checkbox' || e.type==='radio'){
      states[sel].checked=e.checked;
      if(e.type==='radio' && e.checked)continue;
      for(const pos of ['','left','right'])add('toggle',step('click',sel,'',pos),[step(e.checked?'assert_unchecked':'assert_checked',sel)]);
    }else if(tag==='select' && !e.multiple){
      states[sel].choice=e.selectedIndex;
      for(const opt of e.options)if(!opt.selected&&!opt.disabled&&!opt.parentElement.disabled)
        add('select',step('select',sel,opt.value),[step('assert_value',sel,opt.value)]);
    }else if(tag==='summary' && e.parentElement.tagName==='DETAILS'){
      const parent=e.parentElement; states[sel].open=parent.open;
      add('disclosure',step('click',sel),[step(parent.open?'assert_closed':'assert_open',css(parent))]);
    }else if(e.getAttribute('role')==='tab' || e.hasAttribute('aria-expanded')){
      const controlled=document.getElementById(e.getAttribute('aria-controls')||'');
      const tab=e.getAttribute('role')==='tab', active=e.getAttribute(tab?'aria-selected':'aria-expanded')==='true';
      states[sel].active=active;
      if(tab && active)continue;
      const checks=[step(tab?'assert_selected':active?'assert_collapsed':'assert_expanded',sel)];
      if(controlled)checks.push(step(!tab&&active?'wait_hidden':'wait_visible',css(controlled)));
      add(tab?'tab':'expand',step('click',sel),checks);
    }else if(e.getAttribute('aria-haspopup')==='menu'){
      const menu=document.getElementById(e.getAttribute('aria-controls')||'');
      if(menu)add('menu',step('click',sel),[step('wait_visible',css(menu))]);
    }else if(e.matches('[draggable=true]') && e.id){
      const parent=e.parentElement;
      const items=Array.from(parent.children).filter(v=>v.draggable && v.id);
      const order=items.map(css);states[css(parent)]={shown:visible(parent),order};
      if(items.length>1){
        add('drop-on-self',step('drag',sel,'','',sel),[step('assert_order',css(parent),JSON.stringify(order))]);
        const outside=document.querySelector('[data-loupe-drop-outside]');
        if(outside)add('drop-outside',step('drag',sel,'','',css(outside)),[step('assert_order',css(parent),JSON.stringify(order))]);
        const i=items.indexOf(e);
        const representatives=new Set([items[0],items[i-1],items[i+1],items[items.length-1]]);
        if(items.length>4)limited.add('reorder destinations (first, last and adjacent sampled)');
        for(const target of representatives)if(target && target!==e)
          for(const edge of ['top','bottom'])add('reorder',step('drag',sel,'',edge,css(target)));
      }
      for(const zone of document.querySelectorAll('[data-dropzone]'))if(visible(zone)&&!zone.contains(e))add('drop-zone',step('drag',sel,'','',css(zone)));
    }
  }
  for(const e of document.querySelectorAll('[oncontextmenu],[aria-haspopup=menu],[data-context-menu]')){
    if(visible(e))add('context-menu',step('right_click',css(e)));
  }
  for(const menu of document.querySelectorAll('[role=menu],dialog[open]')){
    if(visible(menu))add('escape',step('press','','Escape'));
  }
  const tracked = new Set(Array.from(groups.values()).flat().map(m=>m.op.selector));
  for(const e of document.querySelectorAll('button,[role=button],input[type=submit]')){
    if(!visible(e) || e.closest('dialog,[role=dialog]') || tracked.has(css(e)))continue;
    const title=(e.getAttribute('aria-label')||e.textContent||e.value||'').trim();
    if(e.type!=='submit' && !e.disabled && !e.hasAttribute('formaction') && !e.closest('a[href]') && !/delete|remove|save|publish|send|submit|pay|purchase|削除|保存|送信|購入|確定/i.test(title)){
      add('button',step('click',css(e)));
    }
    notes.push('Button requires a workflow expectation: '+(e.getAttribute('aria-label')||e.textContent||e.value||css(e)).trim().slice(0,80));
  }
  for(const e of document.querySelectorAll('canvas,iframe,input[type=file],[contenteditable=true]'))if(visible(e))notes.push('Custom interaction or fixture required: '+css(e));
  for(let i=0;i<perKindLimit;i++) {
    let more=false;
    for(const group of groups.values())if(i<group.length){moves.push(group[i]);more=true}
    if(!more)break;
  }
  for(const kind of limited)notes.push('Representative sample for '+kind);
  return {states,moves,notes};
})()
