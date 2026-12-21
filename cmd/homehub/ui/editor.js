let draft=[],navSettings={},servicesRevision="",draftRevision="",draftBase=new Map();
const labels={id:'设备 ID',name:'名称',url:'地址',mode:'访问模式',group:'分组'};
function navMode(s){return ['adapt','auto'].includes(s.mode)}
function addTopNavSetting(card,s){
 const label=document.createElement('label'),field=document.createElement('select'),note=document.createElement('small');
 label.textContent='顶部导航';field.dataset.field='top_nav';note.className='nav-status';note.setAttribute('role','status');
 field.add(new Option('默认',''));field.add(new Option('开启','on'));field.add(new Option('关闭','off'));
 field.value=s.top_nav||'';label.append(field,note);card.append(label);
 const setup=document.createElement('button');setup.type='button';setup.dataset.field='setup-proxy';setup.textContent='启用页内代理';
 setup.onclick=()=>openLANSetup();card.append(setup);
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
let pinOTPRequired=false,pinSelection=null;
function ikuaiButton(s){
 const b=document.createElement('button');b.type='button';b.textContent='使用爱快证书';
 b.onclick=()=>openCertificate(s,null,true);
 return b
}
function openCertificate(saved,draftRow,enable){
 pinSelection={saved,draftRow,enable};
 $('pinHeading').textContent=enable?'使用爱快证书':'恢复默认验证';
 $('pinHelp').textContent=enable?'请确认这是你的爱快网关。仅验证 ikuai.work 的有效证书，仍连接上面的内网地址，不会访问公网。此名称可能由多台爱快设备共用。':'仅移除此设备的证书设置，恢复原有验证。';
 $('pinRemove').textContent=enable?'验证并使用':'恢复默认验证';
 $('pinDevice').textContent=saved.name+' · '+saved.url;
 $('pinOTPRow').hidden=!pinOTPRequired;
 $('pinMessage').textContent='';
 $('devicePinDialog').showModal()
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
$('pinCancel').onclick=()=>$('devicePinDialog').close();
$('devicePinDialog').onclose=()=>{pinSelection=null;$('pinPassword').value='';$('pinOTP').value=''};
$('devicePinDialog').oncancel=e=>{if($('pinRemove').disabled)e.preventDefault()};
async function changeDeviceCertificate(){
 if(!pinSelection||$('pinRemove').disabled)return;
 const {saved,draftRow,enable}=pinSelection;
 const password=$('pinPassword').value,otp=$('pinOTP').value.trim();
 if(!password||(pinOTPRequired&&!otp)){$('pinMessage').textContent='请填写管理密码和所需的验证码';return}
 if(!enable&&!confirm('恢复此设备的默认验证？'))return;
 const change=enable||saved.ikuai_tls_target?{use_ikuai:enable}:{previous:saved.tls_pin||'',remove:true};
 $('pinMessage').textContent=enable?'正在验证设备证书…':'正在保存…';
 const buttons=[$('pinRemove'),$('pinCancel')];buttons.forEach(b=>b.disabled=true);
 try{
  const response=await fetch('/api/device-pin',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:saved.id,url:saved.url,...change,password,otp})});
  if(!response.ok)throw Error((await response.text()).slice(0,160));
  const data=await response.json();
  for(const row of [saved,draftRow].filter(Boolean)){
   if(data.ikuai_tls_target)row.ikuai_tls_target=data.ikuai_tls_target;else delete row.ikuai_tls_target;
   if(data.tls_pin){row.tls_pin=data.tls_pin;row.tls_pin_target=data.tls_pin_target}
   else {delete row.tls_pin;delete row.tls_pin_target}
  }
  $('devicePinDialog').close();
  statusMap.delete(saved.id);paintStatus();
  if(draftRow){editRows(draftRow);$('message').textContent='已恢复默认验证'}
  else testDevice(saved.id)
 }catch(e){$('pinMessage').textContent=e.message}
 finally{$('pinPassword').value='';$('pinOTP').value='';buttons.forEach(b=>b.disabled=false)}
}
$('pinRemove').onclick=changeDeviceCertificate;
function matchesDevice(s,q){
 return [s.id,s.name,s.group,s.url].join(' ').toLowerCase().includes(q)
}
function filterDevices(){
 const q=$('filterDevices').value.trim().toLowerCase();
 const rows=$('serviceRows');
 for(const [i,card] of [...rows.children].entries())card.hidden=!matchesDevice(draft[i],q);
 const any=!!rows.querySelector('.service-edit:not([hidden])');
 rows.hidden=!any;$('deviceEmpty').hidden=any;
 $('deviceEmpty').textContent=q?'没有匹配的设备':'暂无设备'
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
 return {id:field('id'),name:field('name'),url:field('url'),mode:s.mode,group:field('group'),...(navMode(s)&&s.top_nav?{top_nav:s.top_nav}:{}),...(s.disable_prefill?{disable_prefill:true}:{})};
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
 const root=$('serviceRows');root.replaceChildren();
 const dragType='application/x-homehub-row';
 function move(from,to){
  if(!draft[from]||from===to)return;
  const expanded=root.children[from].open,entry=draft.splice(from,1)[0];
  draft.splice(to,0,entry);editRows(expanded?entry:null)
 }
 draft.forEach((s,i)=>{
  const card=adminNode('details','','service-edit'),summary=adminNode('summary','');
  card.setAttribute('name','device');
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
  addTopNavSetting(grid,s);addPinControl(card,grid,s);addAccount(body,s);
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
