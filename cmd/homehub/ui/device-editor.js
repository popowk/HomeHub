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
 for(const row of rows)row.open=open;
 updateDeviceToggle()
};
let toggleFrame;
$('serviceRows').addEventListener('toggle',e=>{
 if(!e.target.classList.contains('service-edit')||toggleFrame)return;
 toggleFrame=requestAnimationFrame(()=>{toggleFrame=0;updateDeviceToggle()})
},true);
function filterDevices(){
 const q=$('filterDevices').value.trim().toLowerCase();
 const rows=$('serviceRows');
 for(const [i,card] of [...rows.children].entries())card.hidden=!matchesDevice(draft[i],q);
 const any=!!rows.querySelector('.service-edit:not([hidden])');
 rows.hidden=!any;$('deviceEmpty').hidden=any;
 $('deviceEmpty').textContent=q?'没有匹配的设备':'暂无设备';updateDeviceToggle()
}
$('filterDevices').oninput=filterDevices;
function revealDevice(i){
 $('filterDevices').value='';filterDevices();
 const row=$('serviceRows').children[i];row.open=true;row.scrollIntoView({block:'nearest'});return row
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
  const group=$('batchGroup').value.trim(),mode=$('batchMode').value;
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
 draft.push(...added);$('batchPanel').close();editRows();
 $('message').textContent='已添加 '+added.length+' 台，保存后生效';
 $('serviceRows').children[draft.length-added.length].scrollIntoView({block:'nearest'})
};
function editRows(expand=null){
 const root=$('serviceRows');
 const expanded=new Set([...root.children].filter(card=>card.open).map(card=>card.deviceDraft));
 root.replaceChildren();
 const dragType='application/x-homehub-row';
 function move(from,to){
  if(!draft[from]||from===to)return;
  const entry=draft.splice(from,1)[0];
  draft.splice(to,0,entry);editRows(expanded.has(entry)?entry:null)
 }
 draft.forEach((s,i)=>{
  const card=adminNode('details','','service-edit'),summary=adminNode('summary','');
  card.deviceDraft=s;card.open=expanded.has(s);
  const grip=adminNode('span','⠿','grip'),name=adminNode('span','','device-name');
  grip.title='拖动排序';grip.draggable=true;grip.setAttribute('aria-hidden','true');
  grip.ondragstart=e=>{e.dataTransfer.setData(dragType,String(i));e.dataTransfer.effectAllowed='move'};
  card.ondragover=e=>{
   if(!e.dataTransfer.types.includes(dragType))return;
   e.preventDefault();e.dataTransfer.dropEffect='move';card.classList.add('drop-target')
  };
  card.ondragleave=e=>{if(!card.contains(e.relatedTarget))card.classList.remove('drop-target')};
  card.ondrop=e=>{
   const raw=e.dataTransfer.getData(dragType);card.classList.remove('drop-target');
   if(!raw)return;e.preventDefault();move(Number(raw),i)
  };
  const title=adminNode('b',''),url=adminNode('span',''),group=adminNode('span','','device-group'),mode=adminNode('span','','device-mode');
  function refresh(){
   title.textContent=s.name.trim()||'新设备';url.textContent=url.title=s.url.trim();
   group.textContent=group.title=s.group||'';mode.textContent=modeName(s.mode);mode.dataset.mode=editorMode(s.mode)
  }
  refresh();name.append(title,url);summary.append(grip,name,group,mode,adminNode('span','','edit-mark'));
  const body=adminNode('div','','service-fields'),grid=adminNode('div','','form-grid');
  body.append(grid);card.append(summary,body);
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
  const up=adminAction('↑ 上移',()=>move(i,i-1)),down=adminAction('↓ 下移',()=>move(i,i+1));
  up.disabled=i===0;down.disabled=i===draft.length-1;
  actions.append(up,down,adminNode('span','','grow'),adminAction('删除',()=>{draft.splice(i,1);editRows()},'danger'));
  body.append(actions);root.append(card)
 });
 $('batchOpen').disabled=$('addService').disabled=draft.length>=64;
 if(expand)return revealDevice(draft.indexOf(expand));
 $('filterDevices').value='';filterDevices()
}
function openDeviceEditor(){
 if(currentPane===$('editor'))return;
 $('deviceGuard').hidden=true;delete $('config').dataset.edited;
 draftRevision=servicesRevision;draftBase=new Map(services.map(s=>[s.id,{...s}]));
 draft=services.map(s=>({...s}));$('config').value=JSON.stringify(draft,null,2);
 $('message').textContent='';$('deviceBackup').open=false;editRows();adminPage('menuServices')
}
$('menuServices').onclick=openDeviceEditor;
$('addService').onclick=()=>{
 if(draft.length>=64)return;
 let i=1;while(draft.some(s=>s.id==='service-'+i))i++;
 const s={id:'service-'+i,name:'',url:'',mode:'auto'};draft.push(s);
 editRows(s).querySelector('[data-field=name]').focus()
};
$('exportJson').onclick=()=>{delete $('config').dataset.edited;$('config').value=JSON.stringify(draft,null,2)};
