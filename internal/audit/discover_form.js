(() => {
  const selector = e => {
    if (e.id && document.querySelectorAll('#'+CSS.escape(e.id)).length===1) return '#'+CSS.escape(e.id);
    if (!e.parentElement) return e.localName;
    return selector(e.parentElement)+' > '+e.localName+':nth-child('+(Array.from(e.parentElement.children).indexOf(e)+1)+')';
  };
  const controls=Array.from(document.querySelectorAll('input,select,textarea')).filter(e=>e.type!=='hidden');
  const fields=controls.map(e=>{
    const attrs={};
    for(const k of ['required','minlength','maxlength','min','max','type','step'])
      if(e.hasAttribute(k)) attrs[k]=k==='required'?'true':e.getAttribute(k);
    const id=selector(e);
    return {field:id,selector:id,binding:e.name || e.id,visible:!!(e.getClientRects().length && getComputedStyle(e).visibility!=='hidden'),label:e.labels?.[0]?.textContent.trim()||e.getAttribute('aria-label')||e.placeholder||e.name||'',
      options:e.tagName==='SELECT'?Array.from(e.options).filter(o=>!o.matches(':disabled')&&!o.hidden).map(o=>o.value):undefined,
      read_only:e.matches(':disabled,[readonly]'),control:e.tagName==='SELECT'?(e.multiple?'select-multiple':'select'):e.type,editable:!e.matches(':disabled,[readonly]') && ['text','email','textarea','search','number'].includes(e.type)
        && !/password|one-time-code|cc-/i.test([e.autocomplete,e.name].join(' ')) && !e.hasAttribute('pattern'),
      browser_attributes:attrs};
  });
  const wizards=[], actions=[];
  const buttons=scope=>Array.from(scope.querySelectorAll('button,[role=button],input[type=button]'));
  const label=b=>(b.getAttribute('aria-label')||b.textContent||b.value||'').trim();
  const steps=Array.from(document.querySelectorAll('[role=tabpanel],[data-wizard-step],fieldset[data-step]'));
  for(const scope of new Set(steps.map(s=>s.closest('[data-wizard],form')||s.parentElement))){
    const panels=steps.filter(s=>(s.closest('[data-wizard],form')||s.parentElement)===scope);
    const next=buttons(scope).filter(b=>/^(next( step)?|continue|次へ|次のステップ)$/i.test(label(b)));
    const prev=buttons(scope).filter(b=>/^(previous( step)?|back|前へ|戻る)$/i.test(label(b)));
    if(panels.length<2 || next.length!==1 || prev.length!==1)continue;
    const start=panels.findIndex(p=>p.getClientRects().length && getComputedStyle(p).visibility!=='hidden')+1;
    if(!start)continue;
    wizards.push({id:selector(scope),next:selector(next[0]),previous:selector(prev[0]),start,
      steps:panels.map(p=>({selector:selector(p),label:p.getAttribute('aria-label')||p.id||'',fields:controls.filter(e=>p.contains(e)).map(selector)}))});
  }
  for(const b of buttons(document)){
    const dialog=document.getElementById(b.getAttribute('aria-controls')||'');
    if(!dialog?.matches('dialog,[role=dialog],[role=alertdialog]'))continue;
    const close=buttons(dialog).filter(e=>/^(close|cancel|閉じる|キャンセル)$/i.test(label(e)));
    if(close.length===1)actions.push({name:b.id||label(b),label:label(b),modal:true,restore_focus:dialog.tagName==="DIALOG",close_button:true,selector:selector(b),dialog:selector(dialog),close:selector(close[0])});
  }
  const outputs=Array.from(document.querySelectorAll('output'));
  const order_checks=[];
  for(const out of outputs){
    const ins=Array.from(out.htmlFor,id=>document.getElementById(id));
    if(ins.length>=2 && ins.every(e=>controls.includes(e)))order_checks.push({fields:ins.map(selector),output:selector(out)});
  }
  // Infer one ordinary adjacent pair. Explicit tabindex and composite widgets
  // have application-specific navigation and can declare tab_order instead.
  let tab_order=[];
  if(!document.querySelector('[tabindex]:not([tabindex="0"]):not([tabindex="-1"]),iframe')){
    const focusables=Array.from(document.querySelectorAll('a[href],button,input,textarea,select,[tabindex],[contenteditable],summary,audio[controls],video[controls]')).filter(e=>
      e.tabIndex>=0 && !e.matches(':disabled') && !e.closest('[inert]') && e.getClientRects().length && getComputedStyle(e).visibility==='visible');
    const plain=e=>e?.matches('input:not([type]),input[type=text],textarea,input[type=email],input[type=search],input[type=number]');
    const i=focusables.findIndex((e,i)=>plain(e) && plain(focusables[i+1]) && e.form && e.form===focusables[i+1].form);
    if(i>=0)tab_order=focusables.slice(i,i+2).map(selector);
  }
  const history_checks=[];
  for(const a of document.querySelectorAll('a[rel~=bookmark][href],a[data-loupe-detail][href]')){
    if(history_checks.length>=3)break;
    if(a.origin===location.origin && a.href!==location.href && !a.download && (!a.target || a.target==='_self') && a.getClientRects().length){
      history_checks.push({link:selector(a),detail:a.getAttribute('data-loupe-detail')||'',reload:false});
    }
  }
  const record_evidence=[], unsupported=[];
  const rows=Array.from(document.querySelectorAll('tr,[role=row],[data-record-id],[data-row-key],[data-key]')).filter(e=>!e.closest('thead'));
  const identities=['data-record-id','data-row-key','data-key','wire:key','id'];
  const key=identities.find(k=>rows.length>1 && rows.every(e=>e.getAttribute(k)) && new Set(rows.map(e=>e.getAttribute(k))).size===rows.length);
  if(rows.length>1&&!key)unsupported.push({field:'record identity',reason:'No unique stable key observed for these rows; record-specific edits unverified'});
  if(key)for(const row of rows.slice(0,8))record_evidence.push(selector(row)+' '+key+'='+row.getAttribute(key));
  for(const e of Array.from(document.querySelectorAll('button,[role=button],[role=menuitem],[aria-sort],[aria-keyshortcuts],input[type=file],output,[role=alert],[draggable=true]')).slice(0,100)){
    const facts=[selector(e),e.localName,e.getAttribute('type'),e.getAttribute('aria-label'),e.getAttribute('aria-keyshortcuts'),e.getAttribute('wire:click'),e.getAttribute('data-action')];
    if(e.matches('button,[role=menuitem]'))facts.push(e.textContent.trim().slice(0,80));
    record_evidence.push(facts.filter(Boolean).join(' '));
  }
  let record_checks;
  const declaration=document.querySelector('script[type="application/json"][data-loupe-record-checks]');
  if(declaration)record_checks=JSON.parse(declaration.textContent);
  return {name:'page',path:location.pathname+location.search+location.hash,field_validation:fields,form:{record_checks,record_evidence,unsupported,wizards,actions,order_checks,tab_order,history_checks,outputs:outputs.map(selector)}};
})()
