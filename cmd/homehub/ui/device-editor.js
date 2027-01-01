const accessModes=[['auto','自动'],['direct','局域网'],['adapt','代理']];
function editorMode(mode){return ['strip','prefix','browser'].includes(mode)?'adapt':mode}
function modeName(mode){return accessModes.find(([id])=>id===editorMode(mode))?.[1]||'未知'}
let draft=[],draftRevision="",draftBase=new Map();
const labels={id:'设备 ID',name:'名称',url:'地址',mode:'访问模式',group:'分组'};
function addTopNavSetting(card,s){
 const label=adminNode('label','顶部导航'),field=document.createElement('select'),note=adminNode('small','','nav-status');
 field.dataset.field='top_nav';note.setAttribute('role','status');
 field.add(new Option('默认',''));field.add(new Option('开启','on'));field.add(new Option('关闭','off'));
 field.value=s.top_nav||'';label.append(field,note);card.append(label);
 const setup=adminAction('启用页内代理',()=>openLANSetup());setup.dataset.field='setup-proxy';card.append(setup);
 const update=()=>{
  setup.hidden=!canSetupLAN(s);setup.textContent=lanSetupButtonLabel();
  label.hidden=!navMode(s);
  if(label.hidden){delete s.top_nav;field.value=''}
  const inherited=navSettings.defaults?.includes(s.id.trim());
  field.options[0].textContent=inherited?'默认（开启）':'默认（关闭）';
  const enabled=field.value==='on'||(!field.value&&inherited);
  const blocked=proxyBlock({...s,mode:'adapt'})?'网页代理未就绪':!navSettings.origin_ready?'未配置可信入口地址':'';
  note.textContent=enabled&&blocked?blocked+'，导航暂不显示':enabled&&s.mode==='auto'?'仅通过网页代理访问时显示':'';
  note.hidden=!note.textContent;
 };
 field.addEventListener('proxychange',update);
 field.onchange=()=>{if(field.value)s.top_nav=field.value;else delete s.top_nav;update()};
 card.querySelector('[data-field="mode"]').addEventListener('input',update);
 card.querySelector('[data-field="id"]').addEventListener('input',update);
 update();
}
function addPinControl(card,actions,s){
 const button=document.createElement('button');
 button.type='button';button.dataset.field='device-pin';actions.append(button);
 const idField=card.querySelector('[data-field="id"]'),urlField=card.querySelector('[data-field="url"]');
 function update(){
  const saved=services.find(old=>old.id===s.id.trim()&&old.url===s.url.trim());
  button.hidden=!saved?.tls_pin&&!saved?.ikuai_tls_target;
  button.disabled=!saved;
  button.textContent='恢复默认验证';
  idField.readOnly=urlField.readOnly=!button.hidden;
  button.onclick=()=>{if(!button.hidden)openCertificate(saved,s,false)}
 }
 idField.addEventListener('input',update);urlField.addEventListener('input',update);update()
}
const accountEdits=new WeakMap();
function savedAccount(s){
 return services.find(o=>o.id===s.id.trim()&&o.url===s.url.trim()&&o.mode===s.mode)?.prefill;
}
function addAccount(card,s){
 const panel=adminNode('details','','wide account'),summary=adminNode('summary','密码预填'),status=adminNode('small','');
 const grid=adminNode('div','','form-grid'),note=adminNode('p','仅预填，不自动登录。HTTP 传输不加密。');
 const option=adminNode('label','','auto-fill'),enabled=document.createElement('input');
 enabled.type='checkbox';enabled.checked=!s.disable_prefill;
 enabled.onchange=()=>{if(enabled.checked)delete s.disable_prefill;else s.disable_prefill=true;update()};
 option.append(enabled,'打开时预填');
 summary.append(status);panel.append(summary,option,grid,note);card.append(panel);
 const input=(title,type,limit)=>{
  const label=adminNode('label',title),field=document.createElement('input');
  field.type=type;field.maxLength=limit;field.autocomplete=type==='password'?'new-password':'off';
  label.append(field);grid.append(label);field.oninput=update;field.onchange=update;return field
 };
 const user=input('设备账号（选填）','text',256),password=input('设备密码','password',1024);
 let remove=!!accountEdits.get(s)?.remove;
 const clear=adminAction('',()=>{remove=!remove;user.value=password.value='';update()},'danger');
 panel.append(clear);
 function update(){
  const saved=savedAccount(s);
  panel.hidden=sharedProxyDisabled||['direct','browser'].includes(s.mode);
  if(panel.hidden)panel.open=false;
  clear.hidden=!saved;clear.textContent=remove?'撤销清除':'清除已保存的账号';
  user.disabled=password.disabled=remove;
  user.placeholder=password.placeholder=saved?'留空保留原值':'选填';
  const changed=remove||user.value||password.value;
  if(changed)accountEdits.set(s,{user:user.value,password:password.value,remove});
  else accountEdits.delete(s);
  panel.dataset.state=changed?'changed':saved?'saved':'empty';
  status.textContent=remove?'保存后清除':changed?'待保存':saved?(enabled.checked?'已保存':'已停用'):'未设置';
 }
 const edit=accountEdits.get(s);
 if(edit){user.value=edit.user;password.value=edit.password;panel.open=true}
 for(const key of ['id','url','mode'])card.querySelector('[data-field="'+key+'"]').addEventListener('input',()=>{
  user.value=password.value='';remove=false;update()
 });
 update()
}
let leaveDeviceEditor;
function dirtyDevices(){
 return $('config').dataset.edited||draft.some(s=>accountEdits.has(s))||changedServices(configRows(draft))
}
function guardDevices(next){
 if(!$('editor').open)return false;
 if($('editor').inert)return true;
 if(!dirtyDevices())return false;
 leaveDeviceEditor=next;$('deviceGuard').hidden=false;$('keepDraft').focus();
 $('deviceGuard').scrollIntoView({block:'nearest'});return true
}
// Escape can target the nested editor or its containing settings dialog.
document.addEventListener('keydown',e=>{
 if(e.key==='Escape'&&!e.isComposing&&$('editor').open&&!document.querySelector('dialog:modal:not(#settingsMenu)')&&guardDevices($('closeSettings')))e.preventDefault()
},true);
$('editor').oncancel=e=>{if(guardDevices($('cancel')))e.preventDefault()};
$('settingsMenu').addEventListener('click',e=>{
 const target=e.target.closest('.admin-rail button,#closeSettings,#cancel');
 if(target&&target.id!=='menuServices'&&guardDevices(target)){e.preventDefault();e.stopImmediatePropagation()}
},true);
$('config').oninput=()=>{$('config').dataset.edited='true'};
$('keepDraft').onclick=()=>{leaveDeviceEditor=null;$('deviceGuard').hidden=true;$('save').focus()};
$('leaveDraft').onclick=()=>{
 if($('editor').inert)return;
 const target=leaveDeviceEditor;
 $('editor').close();
 if(target&&target!==$('cancel'))target.click()
};
function warnDeviceExit(e){
 if($('editor').open&&($('editor').inert||dirtyDevices())){e.preventDefault();e.returnValue=true}
}
$('editor').addEventListener('close',()=>{
 if($('editor').open)return;
 window.removeEventListener('beforeunload',warnDeviceExit);
 leaveDeviceEditor=null;draft=[];draftBase.clear();draftRevision='';$('serviceRows').replaceChildren();$('config').value=''
});
const toggleDevices=$('toggleDevices');
function visibleDevices(){return [...$('serviceRows').children].filter(row=>!row.hidden)}
function updateDeviceToggle(){
 const rows=visibleDevices();
 toggleDevices.disabled=!rows.length;
 const expanded=rows.length>0&&rows.every(row=>row.open);
 toggleDevices.textContent=(expanded?'收起':'展开')+'全部'+(rows.length?' ('+rows.length+')':'');
 toggleDevices.setAttribute('aria-expanded',String(expanded))
}
toggleDevices.onclick=()=>{
 const rows=visibleDevices(),open=rows.some(row=>!row.open);
 for(const row of rows){row.open=open;if(open)row.mount?.()}
 updateDeviceToggle()
};
let toggleFrame;
$('serviceRows').addEventListener('toggle',e=>{
 if(!e.target.classList.contains('service-edit'))return;
 if(e.target.open)e.target.mount?.();
 if(toggleFrame)return;
 toggleFrame=requestAnimationFrame(()=>{toggleFrame=0;updateDeviceToggle()})
},true);
function filterDevices(){
 const q=trimmed('filterDevices').toLowerCase();
 const rows=$('serviceRows');
 for(const [i,card] of [...rows.children].entries())card.hidden=!matchesDevice(draft[i],q);
 const any=!!rows.querySelector('.service-edit:not([hidden])');
 rows.hidden=!any;$('deviceEmpty').hidden=any;
 setText('deviceEmpty',q?'没有匹配的设备':'暂无设备');updateDeviceToggle()
}
$('filterDevices').oninput=filterDevices;
function revealDevice(i){
 $('filterDevices').value='';filterDevices();
 const row=$('serviceRows').children[i];row.open=true;row.mount?.();row.scrollIntoView({block:'nearest'});return row
}
function batchServiceURL(raw,homeOrigin){
 if(raw.length>2048||/[?#\\]/.test(raw))return '';
 // Parse only explicit literal addresses, never browser numeric host aliases.
 const m=/^https?:\/\/(\[[0-9a-f:.]+\]|\d{1,3}(?:\.\d{1,3}){3})(?::(\d+))?(?:\/[^\s]*)?$/i.exec(raw);
 if(!m||(m[2]&&(String(Number(m[2]))!==m[2]||Number(m[2])<1||Number(m[2])>65535)))return '';
 try{
  const u=new URL(raw);
  if(u.username||u.password||u.search||u.hash||!(u.protocol==='http:'||u.protocol==='https:')||
     !localAddress(u.hostname)||(m[1][0]!=='['&&u.hostname!==m[1])||u.origin===homeOrigin||u.href.length>2048)return '';
  return u.href;
 }catch{return ''}
}
function planServiceAppend(input,current,homeOrigin){
 if(input.length>24576)throw Error('请分批粘贴设备地址。');
 const urls=new Set(current.map(s=>{try{return new URL(s.url).href}catch{return s.url}}));
 const ids=new Set(current.map(s=>s.id));
 const encoder=new TextEncoder();
 let next=1,duplicates=0;
 const entries=[];
 const lines=input.split(/\r?\n/);
 for(let i=0;i<lines.length;i++){
  const line=lines[i].trim();if(!line)continue;
  const m=/^(?:(.+?)\s+)?(https?:\/\/\S+)$/i.exec(line);
  const url=m&&batchServiceURL(m[2],homeOrigin);
  if(!url)throw Error('第 '+(i+1)+' 行不是可用的内网 HTTP/HTTPS 地址，或带有登录信息、查询、片段。');
  const name=(m[1]||new URL(url).host).trim();
  if(!name||/[\x00-\x1f\x7f]/.test(name)||encoder.encode(name).length>120)throw Error('第 '+(i+1)+' 行的设备名称无效或太长。');
  if(urls.has(url)){duplicates++;continue}
  if(current.length+entries.length>=64)throw Error('最多添加 64 台设备，当前批次超出上限。');
  while(ids.has('service-'+next))next++;
  const id='service-'+next++;ids.add(id);urls.add(url);
  entries.push({id,name,url,mode:'direct'});
 }
 return {entries,duplicates};
}


function serviceEditorFields(s,original=s){
 const field=k=>{const v=s[k]||'';return original&&s[k]===original[k]?v:v.trim()};
 return {id:field('id'),name:field('name'),url:field('url'),mode:s.mode,group:field('group'),...(navMode(s)&&s.top_nav?{top_nav:s.top_nav}:{}),...(s.disable_prefill?{disable_prefill:true}:{}),...(navMode(s)&&s.prefer_lan?{prefer_lan:true}:{})};
}
function previewBatch(){
 const status=$('batchServiceStatus'),button=$('appendServices');
 button.disabled=true;status.dataset.error='false';
 try{
  if(!draftRevision)throw Error('请刷新页面后再批量添加。');
  const {entries,duplicates}=planServiceAppend($('batchServices').value,draft,location.origin);
  const group=trimmed('batchGroup'),mode=$('batchMode').value;
  if(new TextEncoder().encode(group).length>60)throw Error('分组名称过长。');
  status.textContent='新增 '+entries.length+' 台 · 跳过重复 '+duplicates+' 台 · 剩余名额 '+(64-draft.length-entries.length);
  button.disabled=!entries.length;
  return entries.map(s=>({...s,group,mode}))
 }catch(e){status.dataset.error='true';status.textContent=e.message;return []}
}
$('batchOpen').onclick=()=>{$('batchPanel').showModal();previewBatch();$('batchServices').focus()};
$('batchPanel').oninput=previewBatch;
$('batchPanel').onclose=()=>{$('batchServices').value=$('batchGroup').value='';$('batchMode').value='direct'};
$('batchCancel').onclick=()=>$('batchPanel').close();
$('appendServices').onclick=()=>{
 const added=previewBatch();if(!added.length)return;
 draft.push(...added);$('batchPanel').close();$('filterDevices').value='';editRows();
 setText('message','已添加 '+added.length+' 台，保存后生效');
 $('serviceRows').children[draft.length-added.length].scrollIntoView({block:'nearest'})
};
function editRows(expand=null){
 const root=$('serviceRows');
 const expanded=new Set([...root.children].filter(card=>card.open).map(card=>card.deviceDraft));
 root.replaceChildren();
 const dragType='application/x-homehub-row';
 function move(from,to){
  if(!draft[from]||!draft[to]||from===to)return;
  const card=root.children[from],focus=document.activeElement;
  draft.splice(to,0,draft.splice(from,1)[0]);
  root.insertBefore(card,root.children[to+(from<to?1:0)]||null);
  for(const row of root.children)row.updateMoves?.();
  if(card.contains(focus)&&!focus.disabled)focus.focus({preventScroll:true})
 }
 draft.forEach(s=>{
  const card=adminNode('details','','service-edit'),summary=adminNode('summary','');
  card.deviceDraft=s;card.open=expanded.has(s);
  const grip=adminNode('span','⠿','grip'),name=adminNode('span','','device-name');
  grip.title='拖动排序';grip.draggable=true;grip.setAttribute('aria-hidden','true');
  grip.ondragstart=e=>{e.dataTransfer.setData(dragType,String(draft.indexOf(s)));e.dataTransfer.effectAllowed='move'};
  card.ondragover=e=>{
   if(!e.dataTransfer.types.includes(dragType))return;
   e.preventDefault();e.dataTransfer.dropEffect='move';card.classList.add('drop-target')
  };
  card.ondragleave=e=>{if(!card.contains(e.relatedTarget))card.classList.remove('drop-target')};
  card.ondrop=e=>{
   const raw=e.dataTransfer.getData(dragType);card.classList.remove('drop-target');
   if(!raw)return;e.preventDefault();move(Number(raw),draft.indexOf(s))
  };
  const title=adminNode('b',''),url=adminNode('span',''),group=adminNode('span','','device-group'),mode=adminNode('span','','device-mode');
  function refresh(){
   title.textContent=s.name.trim()||'新设备';url.textContent=url.title=s.url.trim();
   group.textContent=group.title=s.group||'';mode.textContent=modeName(s.mode);mode.dataset.mode=editorMode(s.mode)
  }
  refresh();name.append(title,url);summary.append(grip,name,group,mode,adminNode('span','','edit-mark'));
  card.append(summary);root.append(card);
  summary.addEventListener('click',()=>card.mount?.(),{once:true});
  card.mount=()=>{
   card.mount=null;
   const body=adminNode('div','','service-fields'),grid=adminNode('div','','form-grid');
   body.append(grid);card.append(body);
   for(const key of ['name','group','mode','url','id']){
    const label=adminNode('label',labels[key],key==='url'?'address':'');
    const field=document.createElement(key==='mode'?'select':'input');field.dataset.field=key;
    if(key==='mode'){for(const [v,n] of accessModes)field.add(new Option(n,v))}
    else{
     field.type=key==='url'?'url':'text';field.maxLength=key==='id'?32:key==='name'?120:key==='group'?60:2048;
     field.placeholder=key==='url'?'http://192.168.2.10:8080':key==='group'?'选填':''
    }
    // Keep legacy wire modes until the user changes the selection.
    field.value=key==='mode'?editorMode(s.mode):s[key]||'';
    field.oninput=()=>{s[key]=field.value;refresh()};label.append(field);grid.append(label)
   }
   addTopNavSetting(grid,s);addPinControl(card,grid,s);
   const policy=adminNode('label','','wide auto-fill lan-choice'),prefer=document.createElement('input');
   prefer.type='checkbox';prefer.checked=!!s.prefer_lan;
   prefer.onchange=()=>{s.prefer_lan=prefer.checked};
   policy.append(prefer,'内网优先直连',adminNode('small','外网、预填登录或专用证书仍用代理'));
   policy.hidden=!navMode(s);
   grid.querySelector('[data-field=mode]').addEventListener('input',()=>{policy.hidden=!navMode(s)});
   body.append(policy);addAccount(body,s);
   const actions=adminNode('div','','diagactions');
   const shift=delta=>{const i=draft.indexOf(s);move(i,i+delta)};
   const up=adminAction('↑ 上移',()=>shift(-1)),down=adminAction('↓ 下移',()=>shift(1));
   card.updateMoves=()=>{up.disabled=!card.previousElementSibling;down.disabled=!card.nextElementSibling};
   actions.append(up,down,adminNode('span','','grow'),adminAction('删除',()=>{draft.splice(draft.indexOf(s),1);editRows()},'danger'));
   body.append(actions);card.updateMoves()
  };
  if(card.open)card.mount()
 });
 for(const row of root.children)row.updateMoves?.();
 $('batchOpen').disabled=$('addService').disabled=draft.length>=64;
 if(expand)return revealDevice(draft.indexOf(expand));
 filterDevices()
}
function resetDraftBase(rows=services,rev=servicesRevision){
 draftRevision=rev;draftBase=new Map(rows.map(s=>[s.id,{...s}]))
}
function openDeviceEditor(){
 if(currentPane===$('editor'))return;
 $('deviceGuard').hidden=true;delete $('config').dataset.edited;
 window.addEventListener('beforeunload',warnDeviceExit);
 $('filterDevices').value='';resetDraftBase();
 draft=services.map(s=>({...s}));$('config').value=JSON.stringify(draft,null,2);
 setText('message','');$('deviceBackup').open=false;editRows();adminPage('menuServices')
}
$('menuServices').onclick=openDeviceEditor;
$('addService').onclick=()=>{
 if(draft.length>=64)return;
 let i=1;while(draft.some(s=>s.id==='service-'+i))i++;
 const s={id:'service-'+i,name:'',url:'',mode:'auto'};draft.push(s);
 editRows(s).querySelector('[data-field=name]').focus()
};
$('exportJson').onclick=()=>{delete $('config').dataset.edited;$('config').value=JSON.stringify(draft,null,2)};
