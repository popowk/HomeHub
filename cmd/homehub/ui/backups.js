const historyMsg=$('backupMessage');
const sections={bookmarks:'网站与分类',site:'站点与布局',services:'设备清单',runtime:'运行与监控'};
const reasonLabels={daily:'自动备份',manual:'手动备份',change:'修改前'};
let backupView=0,backupItems=[],savingSnapshot=false,expandedHistory=false;
function clearBackups(){
 $('backupSummary').hidden=true;backupView++;backupItems=[];$('backupRows').replaceChildren();historyMsg.replaceChildren();$('moreVersions').hidden=true
}
function backupStatus(text='',tone=''){
 historyMsg.textContent=text;historyMsg.dataset.tone=tone
}
$('diagnostics').onclick=()=>{
 if(writing||savingSnapshot||currentPane===$('diag'))return;
 if($('editor').open){
  if($('editor').inert)return;
  const dirty=draft.some(s=>accountEdits.has(s))||JSON.stringify(draft)!==JSON.stringify([...draftBase.values()])||$('config').dataset.edited;
  if(dirty){
   $('deviceGuard').hidden=false;$('keepDraft').focus();$('deviceGuard').scrollIntoView({block:'nearest'});return
  }
 }
 openMaintenance()
};
function openMaintenance(){
 adminPage('diagnostics');
 $('updateResult').textContent='';$('logSearch').value='';$('versionFilter').value='';expandedHistory=false;
 const s=$('logService');s.replaceChildren(new Option('全部设备',''));
 for(const x of services)s.add(new Option(x.name,x.id));
 if(active)s.value=active;
 // Reapply the reset filters even if the server returns the same events.
 paintLogs();
 refreshBackups();readCaptureSetting().then(refreshLogs)
}
$('config').oninput=()=>{$('config').dataset.edited='true'};
$('keepDraft').onclick=()=>{$('deviceGuard').hidden=true;$('save').focus()};
$('leaveDraft').onclick=()=>{if(!$('editor').inert)openMaintenance()};
$('versionFilter').onchange=()=>{expandedHistory=false;renderVersions()};
$('moreVersions').onclick=()=>{expandedHistory=!expandedHistory;renderVersions();if(!expandedHistory)$('backupPage').scrollIntoView({block:'nearest'})};
const policyForm=$('backupForm');
let policyTicket=0,policyRevision='';
function closeBackupOptions(){
 policyTicket++;policyForm.hidden=true;$('backupOptions').setAttribute('aria-expanded','false')
}
$('cancelBackupOptions').onclick=closeBackupOptions;
$('backupFrequency').onchange=()=>{
 const clock=$('backupTime');
 clock.disabled=$('backupFrequency').value==='off';
 if(!clock.value&&clock.disabled)clock.value='08:00'
};
$('backupOptions').onclick=async()=>{
 if(!policyForm.hidden){closeBackupOptions();return}
 const ticket=++policyTicket;
 policyForm.hidden=false;$('backupOptions').setAttribute('aria-expanded','true');
 $('backupFields').disabled=$('saveBackupOptions').disabled=true;$('policyMessage').textContent='';policyRevision='';backupStatus();
 try{
  const {settings,revision}=await fetchJSON('/api/history/settings');
  if(ticket!==policyTicket)return;
  for(const [key,value] of Object.entries(settings))policyForm.elements.namedItem(key).value=value;
  policyRevision=revision;$('backupFrequency').onchange();
  $('backupFields').disabled=$('saveBackupOptions').disabled=false
 }catch(e){if(ticket===policyTicket)$('policyMessage').textContent='备份设置读取失败，请重新打开。'}
};
policyForm.onsubmit=async e=>{
 e.preventDefault();
 if(!policyRevision||savingSnapshot||!policyForm.reportValidity())return;
 const data={frequency:$('backupFrequency').value,clock:$('backupTime').value.slice(0,5)};
 for(const key of ['automatic','manual','changes','devices'])data[key]=policyForm.elements.namedItem(key).valueAsNumber;
 savingSnapshot=true;$('settingsMenu').inert=true;
 try{
  const response=await fetchJSON('/api/history/settings',{method:'POST',headers:{'Content-Type':'application/json','If-Match':policyRevision},body:JSON.stringify(data)});
  showNextBackup(response);closeBackupOptions();backupStatus('备份设置已保存','success')
 }catch(e){$('policyMessage').textContent=e.status===409?'其他页面已更改设置，请重新打开。':'设置保存失败，请重试。'}
 finally{savingSnapshot=false;$('settingsMenu').inert=false}
};
function backupDate(iso){
 return new Date(iso).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'})
}
function showNextBackup(data){
 const next=data?.next;
 $('nextBackup').textContent=!data||next==='unknown'?'暂不可用':data.settings.frequency==='off'?'已关闭':
  next==='pending'?'等待执行':next?backupDate(next)+' 北京时间':data.settings.clock
}
function versionTime(iso){
 const date=new Date(iso);
 return [date.toLocaleDateString('zh-CN',{year:'numeric',month:'2-digit',day:'2-digit'}),date.toLocaleTimeString('zh-CN',{hourCycle:'h23',hour:'2-digit',minute:'2-digit',second:'2-digit'})]
}
function renderVersions(){
 const root=$('backupRows'),filter=$('versionFilter').value;
 const rows=backupItems.filter(item=>!filter||item.reason===filter);
 backupView++;root.replaceChildren();
 $('versionCount').textContent=rows.length+' 份';
 $('moreVersions').hidden=rows.length<=3;
 $('moreVersions').textContent=expandedHistory?'收起':'展开全部 '+rows.length+' 份';
 if(!rows.length){root.append(adminNode('p',filter?'暂无此类备份':'暂无备份'));return}
 for(const item of expandedHistory?rows:rows.slice(0,3)){
  const row=adminNode('div','','versionRow'),[day,clock]=versionTime(item.created);
  const time=adminNode('time',day);time.dateTime=item.created;time.append(adminNode('span',clock));
  const reason=adminNode('span',reasonLabels[item.reason],'badge');reason.dataset.reason=item.reason;
  const names=item.parts.map(p=>sections[p.kind]);
  const scope=adminNode('span',names.length===Object.keys(sections).length?'全部配置':names.length===1?names[0]:names.length+' 项配置','versionScope');
  scope.title=names.join('、');
  const action=adminAction('查看差异',()=>previewVersion(item,row,action),'preview');
  action.setAttribute('aria-expanded','false');action.setAttribute('aria-label','查看差异 '+scope.textContent+' '+day+' '+clock);
  const actions=adminNode('div','','versionActions'),remove=adminAction('',()=>confirmDeletion(item,row,remove),'deleteVersion');
  remove.title='删除备份';remove.setAttribute('aria-label','删除备份 '+scope.textContent+' '+day+' '+clock);remove.setAttribute('aria-expanded','false');
  remove.innerHTML='<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7"/></svg>';
  actions.append(action,remove);row.append(scope,reason,time,actions);root.append(row)
 }
}
async function refreshBackups(message='',tone='success'){
 clearBackups();
 const view=backupView;
 $('backupSummary').hidden=true;backupStatus('正在读取…');$('snapshotNow').disabled=$('versionFilter').disabled=true;
 $('versionCount').textContent='';
 try{
  const groups=new Map();
  const [policy,...histories]=await Promise.all([
   fetchJSON('/api/history/settings').catch(()=>null),
   ...Object.keys(sections).map(async kind=>[kind,await fetchJSON('/api/history?kind='+kind)])
  ]);
  let bytes=0;
  if(view!==backupView)return;
  for(const [kind,{items,revision}] of histories)for(const item of items){
   bytes+=item.size;
   // Only snapshots made in the same server operation share an exact ID.
   if(!groups.has(item.id))groups.set(item.id,{...item,parts:[]});
   groups.get(item.id).parts.push({kind,revision,id:item.id})
  }
  backupItems=[...groups.values()].sort((a,b)=>b.id.localeCompare(a.id));
  const latest=backupItems[0];
  $('lastBackup').textContent=latest?backupDate(latest.created):'暂无';
  $('backupBytes').textContent=bytes<1024?bytes+' B':bytes<1048576?(bytes/1024).toFixed(1)+' KiB':(bytes/1048576).toFixed(1)+' MiB';
  showNextBackup(policy);$('backupSummary').hidden=false;
  backupStatus(message,tone);renderVersions();$('snapshotNow').disabled=$('versionFilter').disabled=false
 }catch{
  if(view!==backupView)return;
  backupStatus('备份读取失败','error');historyMsg.append(adminAction('重试',()=>refreshBackups()))
 }
}
function historyRequest(action,{kind='all',revision,id=''}={}){
 const headers={'Content-Type':'application/json'};
 if(revision)headers['If-Match']=revision;
 return fetchJSON('/api/history?kind='+kind,{method:'POST',headers,body:JSON.stringify({action,id})})
}
function closeReview(){
 backupView++;
 $('backupRows').querySelector('.versionReview')?.remove();
 $('backupRows').querySelector('[aria-expanded=true]')?.setAttribute('aria-expanded','false')
}
function confirmDeletion(item,row,button){
 if(savingSnapshot)return;
 const open=button.getAttribute('aria-expanded')==='true';
 closeReview();backupStatus();if(open)return;
 const box=adminNode('div','','versionReview'),actions=adminNode('div','','reviewActions');
 const cancel=adminAction('取消',()=>{closeReview();button.focus()});
 const apply=adminAction('确认删除',async()=>{
  if(savingSnapshot)return;
  savingSnapshot=true;$('settingsMenu').inert=true;closeReview();
  try{
   const results=await Promise.allSettled(item.parts.map(p=>historyRequest('delete',p)));
   const failed=item.parts.filter((_,i)=>results[i].status==='rejected');
   if(failed.length)await refreshBackups('删除未确认，请核对：'+failed.map(p=>sections[p.kind]).join('、'),'error');
   else await refreshBackups('已删除所选备份','success')
  }finally{savingSnapshot=false;$('settingsMenu').inert=false}
 });
 apply.id='confirmDelete';actions.append(cancel,apply);
 box.append(adminNode('strong','删除 '+versionTime(item.created).join(' ')+' 的备份？'),adminNode('p',item.parts.map(p=>sections[p.kind]).join('、')+'。删除后无法恢复，当前配置不变。'),actions);
 button.setAttribute('aria-expanded','true');row.after(box);cancel.focus({preventScroll:true});box.scrollIntoView({block:'nearest'})
}
async function previewVersion(item,row,button){
 if(savingSnapshot)return;
 const open=button.getAttribute('aria-expanded')==='true';
 closeReview();backupStatus();
 if(open)return;
 const view=backupView,box=adminNode('div','正在比较…','versionReview');
 button.setAttribute('aria-expanded','true');box.setAttribute('role','status');row.after(box);
 try{
  const previews=await Promise.all(item.parts.map(async part=>({...part,...await historyRequest('preview',part)})));
  if(view!==backupView)return;
  const changed=previews.filter(p=>p.changes.length);
  box.replaceChildren();
  if(!changed.length){box.append(adminNode('span','与当前配置一致，无需恢复。'));return}
  for(const part of changed)box.append(adminNode('div',sections[part.kind]+' · '+part.changes.join('，')));
  const actions=adminNode('div','','reviewActions'),note=adminNode('p','');
  const choice=adminNode('select','');choice.setAttribute('aria-label','恢复范围');
  for(const part of changed)choice.add(new Option(sections[part.kind],part.kind));
  if(changed.length>1)box.append(choice);
  const selected=()=>changed[choice.selectedIndex];
  const apply=adminAction('',()=>writeSnapshot(selected()));apply.id='confirmRestore';
  choice.onchange=()=>{
   const device=selected().kind==='services';
   note.textContent=device?'载入设备管理，核对后保存才生效。':'仅恢复「'+sections[selected().kind]+'」，恢复前自动备份当前配置。';
   apply.textContent=device?'载入草稿':'确认恢复'
  };
  choice.onchange();actions.append(adminAction('取消',()=>{closeReview();button.focus()}),apply);box.append(note,actions)
 }catch(e){
  if(view!==backupView)return;
  if(e.status===409||e.status===404){await refreshBackups('备份或配置已变化，请重新核对。','error');return}
  box.textContent=e.status===422?'备份无效或与当前证书设置不兼容。':'读取失败，请稍后重试。'
 }finally{if(view===backupView)box.scrollIntoView({block:'nearest'})}
}
async function writeSnapshot(part){
 if(savingSnapshot)return;
 const {kind,id}=part||{};
 savingSnapshot=true;$('settingsMenu').inert=true;closeReview();backupStatus('处理中…');
 try{
  const out=await historyRequest(id?'restore':'backup',part);
  if(out.failed?.length){await refreshBackups('未备份：'+out.failed.map(k=>sections[k]).join('、'),'error');return}
  if(id&&kind==='services'){
   if(servicesRevision!==out.revision){await load();if(servicesRevision!==out.revision){backupStatus('设备清单有变化，请重新打开设置。','error');return}}
   openDeviceEditor();
   draft=out.services;draftRevision=out.revision;editRows();$('config').value=JSON.stringify(draft,null,2);
   $('message').textContent='已载入备份，核对后保存。';return
  }
  if(id&&kind==='bookmarks'){await readBooks();loadDirectLinks()}
  if(id&&kind==='site'){applySite(await fetchJSON('/api/site-settings'));fitTabs()}
  if(kind==='runtime')await readCaptureSetting();
  $('versionFilter').value='';expandedHistory=false;$('adminBody').scrollTop=0;
  await refreshBackups(id?'已恢复「'+sections[kind]+'」':'已备份全部四项配置')
 }catch(e){
  $('adminBody').scrollTop=0;
  if(e.status===409||e.status===404)await refreshBackups('配置或备份已更新，请重新核对。','error');
  else backupStatus(e.status===422?'备份无效或与当前证书设置不兼容。':'操作未确认，请重新检查配置和备份。','error')
 }finally{savingSnapshot=false;$('settingsMenu').inert=false}
}
$('snapshotNow').onclick=()=>writeSnapshot();
