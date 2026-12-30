const historyMsg=$('backupMessage');
const sections={bookmarks:'网站与分类',site:'站点与布局',services:'设备清单',runtime:'运行与监控'};
const reasonLabels={daily:'自动备份',manual:'手动备份',change:'修改前',restore:'恢复前'};
const policyForm=$('backupForm'),legacyBox=$('legacyBackups');
let backupView=0,backupItems=[],legacyItems=[],backupPolicy,savingSnapshot=false,expandedHistory=false;
function clearBackups(){
 backupView++;backupItems=[];legacyItems=[];backupPolicy=null;
 $('backupSummary').hidden=$('moreVersions').hidden=legacyBox.hidden=true;
 $('backupOptions').disabled=$('snapshotNow').disabled=true;
 $('versionCount').textContent='';$('backupRows').replaceChildren();$('legacyRows').replaceChildren();historyMsg.replaceChildren()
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
 $('updateResult').textContent='';$('logSearch').value='';legacyBox.open=false;expandedHistory=false;
 const s=$('logService');s.replaceChildren(new Option('全部设备',''));
 for(const x of services)s.add(new Option(x.name,x.id));
 if(active)s.value=active;
 // Reapply the reset filters even if the server returns the same events.
 paintLogs();
 refreshBackups();readCaptureSetting();refreshLogs()
}
$('config').oninput=()=>{$('config').dataset.edited='true'};
$('keepDraft').onclick=()=>{$('deviceGuard').hidden=true;$('save').focus()};
$('leaveDraft').onclick=()=>{if(!$('editor').inert)openMaintenance()};
function closeBackupOptions(){
 policyForm.hidden=true;$('backupOptions').setAttribute('aria-expanded','false')
}
$('cancelBackupOptions').onclick=closeBackupOptions;
$('backupFrequency').onchange=()=>{$('backupTime').disabled=$('backupFrequency').value==='off'};
$('backupOptions').onclick=()=>{
 if(!policyForm.hidden){closeBackupOptions();return}
 if(!backupPolicy)return;
 closeReview();backupStatus();$('policyMessage').textContent='';
 for(const [key,value] of Object.entries(backupPolicy.settings))policyForm.elements.namedItem(key).value=value;
 $('backupFrequency').onchange();policyForm.hidden=false;$('backupOptions').setAttribute('aria-expanded','true')
};
policyForm.onsubmit=async e=>{
 e.preventDefault();
 if(!backupPolicy||savingSnapshot||!policyForm.reportValidity())return;
 const data={frequency:$('backupFrequency').value,clock:$('backupTime').value.slice(0,5),keep:policyForm.elements.namedItem('keep').valueAsNumber};
 savingSnapshot=true;$('settingsMenu').inert=true;
 try{
  backupPolicy=await fetchJSON('/api/history/settings',{method:'POST',headers:{'Content-Type':'application/json','If-Match':backupPolicy.revision},body:JSON.stringify(data)});
  showNextBackup(backupPolicy);closeBackupOptions();backupStatus('备份设置已保存','success')
 }catch(e){
  if(e.status===409)await refreshBackups('其他页面已更改设置，请重新核对。','error');
  else $('policyMessage').textContent='设置保存失败，请重试。'
 }finally{savingSnapshot=false;$('settingsMenu').inert=false}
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
function renderRows(root,rows){
 root.replaceChildren();
 for(const item of rows){
  const row=adminNode('div','','versionRow'),[day,clock]=versionTime(item.created);
  const time=adminNode('time',day);time.dateTime=item.created;time.append(adminNode('span',clock));
  const reason=adminNode('span',reasonLabels[item.reason],'badge');reason.dataset.reason=item.reason;
  const scope=adminNode('span',item.legacy?item.legacy.map(k=>sections[k]).join('、'):'全局备份','versionScope');
  const actions=adminNode('div','','versionActions');
  const action=adminAction('查看差异',()=>reviewVersion(item,row,action),'preview');
  action.setAttribute('aria-expanded','false');action.setAttribute('aria-label','查看差异 '+scope.textContent+' '+day+' '+clock);
  actions.append(action);
  if(!item.legacy){
   const remove=adminAction('',()=>reviewVersion(item,row,remove,true),'deleteVersion');
   remove.title='删除备份';remove.setAttribute('aria-label','删除备份 '+scope.textContent+' '+day+' '+clock);remove.setAttribute('aria-expanded','false');
   remove.innerHTML='<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7"/></svg>';
   actions.append(remove)
  }
  row.append(scope,reason,time,actions);root.append(row)
 }
}
function renderVersions(){
 closeReview();
 const n=backupItems.length;
 $('versionCount').textContent=n+' 份';
 $('moreVersions').hidden=n<=3;$('moreVersions').textContent=expandedHistory?'收起':'展开全部 '+n+' 份';
 renderRows($('backupRows'),expandedHistory?backupItems:backupItems.slice(0,3));
 if(!n)$('backupRows').append(adminNode('p','暂无全局备份'))
}
$('moreVersions').onclick=()=>{expandedHistory=!expandedHistory;renderVersions();if(!expandedHistory)$('backupPage').scrollIntoView({block:'nearest'})};
legacyBox.ontoggle=()=>{
 if(legacyBox.open)renderRows($('legacyRows'),legacyItems);
 else $('legacyRows').replaceChildren()
};
async function refreshBackups(message='',tone='success'){
 closeBackupOptions();clearBackups();backupStatus('正在读取…');
 const view=backupView;
 try{
  const {policy,items,legacy}=await fetchJSON('/api/history');
  if(view!==backupView)return;
  backupPolicy=policy;backupItems=items;legacyItems=legacy;
  legacyBox.hidden=!legacy.length;$('legacyCount').textContent=legacy.length+' 份';
  if(legacyBox.open)renderRows($('legacyRows'),legacy);
  const bytes=items.reduce((n,item)=>n+item.size,0);
  const latest=backupItems[0];
  $('lastBackup').textContent=latest?backupDate(latest.created):'暂无';
  $('backupBytes').textContent=bytes<1024?bytes+' B':bytes<1048576?(bytes/1024).toFixed(1)+' KiB':(bytes/1048576).toFixed(1)+' MiB';
  showNextBackup(policy);$('backupSummary').hidden=false;
  backupStatus(message,tone);renderVersions();$('snapshotNow').disabled=$('backupOptions').disabled=false
 }catch{
  if(view!==backupView)return;
  backupStatus('备份读取失败','error');historyMsg.append(adminAction('重试',()=>refreshBackups()))
 }
}
function historyRequest(action,id='',revision){
 const headers={'Content-Type':'application/json'};
 if(revision)headers['If-Match']=revision;
 return fetchJSON('/api/history',{method:'POST',headers,body:JSON.stringify({action,id})})
}
function closeReview(){
 backupView++;
 $('backupPage').querySelector('.versionReview')?.remove();
 $('backupPage').querySelector('.versionActions [aria-expanded=true]')?.setAttribute('aria-expanded','false')
}
async function reviewVersion(item,row,button,remove=false){
 if(savingSnapshot)return;
 const open=button.getAttribute('aria-expanded')==='true';
 closeReview();backupStatus();if(open)return;
 const view=backupView,box=adminNode('div','正在比较…','versionReview');
 button.setAttribute('aria-expanded','true');box.setAttribute('role','status');row.after(box);
 try{
  const actions=adminNode('div','','reviewActions');
  const cancel=adminAction('取消',()=>{closeReview();button.focus()});
  let apply;
  if(remove){
   box.replaceChildren(adminNode('strong','删除 '+versionTime(item.created).join(' ')+' 的全局备份？'),adminNode('p','删除后无法恢复，当前配置不变。'));
   apply=adminAction('确认删除',()=>writeSnapshot('delete',item.id,item.token));apply.id='confirmDelete'
  }else{
   const {changes,revision}=await historyRequest('preview',item.id);
   if(view!==backupView||!box.isConnected)return;
   if(!changes.length){box.textContent='与当前配置一致，无需恢复。';return}
   box.replaceChildren(...changes.map(text=>adminNode('div',text)));
   const scope=item.legacy?'旧版仅恢复所列内容。':'将整份恢复。';
   box.append(adminNode('p',scope+'恢复前会自动备份当前全局配置。'));
   apply=adminAction('确认恢复',()=>writeSnapshot('restore',item.id,revision));apply.id='confirmRestore'
  }
  actions.append(cancel,apply);box.append(actions);if(remove)cancel.focus({preventScroll:true})
 }catch(e){
  if(view!==backupView)return;
  if(e.status===409||e.status===404){await refreshBackups('备份或配置已变化，请重新核对。','error');return}
  box.textContent=e.status===422?'备份无效或与当前证书设置不兼容。':'读取失败，请稍后重试。'
 }finally{if(view===backupView)box.scrollIntoView({block:'nearest'})}
}
async function writeSnapshot(action,id,revision){
 if(savingSnapshot)return;
 savingSnapshot=true;$('settingsMenu').inert=true;closeReview();backupStatus('处理中…');
 try{
  await historyRequest(action,id,revision);
  if(action==='restore')await Promise.all([load(),readBooks(),readCaptureSetting()]);
  expandedHistory=false;$('adminBody').scrollTop=0;
  await refreshBackups({restore:'已恢复，恢复前的配置已自动备份',backup:'已创建全局备份',delete:'已删除所选备份'}[action])
 }catch(e){
  $('adminBody').scrollTop=0;
  if(e.status===409||e.status===404)await refreshBackups('配置或备份已更新，请重新核对。','error');
  else backupStatus(e.status===422?'备份无效或与当前证书设置不兼容。':'操作未确认，请重新检查配置和备份。','error')
 }finally{savingSnapshot=false;$('settingsMenu').inert=false}
}
$('snapshotNow').onclick=()=>writeSnapshot('backup');
