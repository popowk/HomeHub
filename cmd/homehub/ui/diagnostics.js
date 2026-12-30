const updateLabels={queued:'等待更新',checking:'检查版本',verifying:'获取校验值',downloading:'下载新版',installing:'正在安装',updated:'更新成功',no_update:'已是最新',download_failed:'下载失败，可重试',metadata_failed:'版本查询失败',rolled_back:'启动失败，已回退',watchdog_rollback:'运行异常，已回退',watchdog_failed:'服务异常',rejected:'已跳过异常版本'};
let updatePending=false,checkingRelease=false;
function showDiagnostics(report){
 const u=report.update||{},state=u.last_state;
 updateBusy=['queued','checking','verifying','downloading','installing'].includes(state);
 const route={proxy:'代理',mirror:'镜像',official:'官方直连'};
 const stage=updateLabels[state]||'';
 $('updateStage').textContent=stage?[stage,u.last_version,state==='downloading'&&u.percent?u.percent+'%':'',route[u.network?.last_route]].filter(Boolean).join(' · '):'';
 if(updatePending&&!updateBusy&&stage){
  updatePending=false;
  $('updateResult').textContent=state==='updated'?'新版已启动，刷新页面即可使用。':'';
 }
 if(report.version)$('version').textContent=report.version;
 $('applyUpdate').hidden=!u.manual_update_supported;
 $('applyUpdate').disabled=$('checkUpdate').disabled=checkingRelease||updateBusy||updatePending;
 $('applyUpdate').textContent=updateBusy||updatePending?'更新中…':'在线更新';
}
$('networkSettings').onclick=async()=>{$('networkDialog').showModal();$('networkSave').disabled=true;$('networkMessage').textContent='读取中…';try{const d=await fetchJSON('/api/update/network');$('updateProxy').value=d.proxy||'';$('updateMirror').value=d.mirror||'';$('networkMessage').textContent=d.invalid?'配置无效，请重新填写。':d.supervisor_supported?'':'未启用在线更新，可通过代理检查版本。';$('networkSave').disabled=false}catch(e){$('networkMessage').textContent=e.message}};
$('networkClose').onclick=()=>$('networkDialog').close();
$('networkSave').onclick=async()=>{const b=$('networkSave');b.disabled=true;try{const d=await fetchJSON('/api/update/network',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({proxy:$('updateProxy').value.trim(),mirror:$('updateMirror').value.trim()})});$('networkMessage').textContent=d.supervisor_supported?'已保存，下次检查生效。':'已保存，当前仅用于检查版本。';refreshLogs()}catch(e){$('networkMessage').textContent=e.message}finally{b.disabled=false}};
$('checkUpdate').onclick=async()=>{
 checkingRelease=true;$('checkUpdate').disabled=$('applyUpdate').disabled=true;
 const result=$('updateResult');result.textContent='正在检查…';
 try{
  const d=await fetchJSON('/api/update/check',{method:'POST'});
  result.textContent=d.error?'检查失败，请检查下载加速设置':(d.available?'发现新版 ':'已是最新版本 ')+d.latest+' · '+(d.route==='proxy'?'代理线路':'官方线路');
 }catch(e){result.textContent=e.message}
 finally{checkingRelease=false;$('checkUpdate').disabled=$('applyUpdate').disabled=false;refreshLogs()}
};
$('applyUpdate').onclick=async()=>{
 if(!confirm('检查并安装最新正式版？安装时会短暂重启 HomeHub。'))return;
 $('applyUpdate').disabled=$('checkUpdate').disabled=true;
 try{
  await fetchJSON('/api/update/request',{method:'POST'});
  updatePending=true;$('updateResult').textContent='';$('updateStage').textContent='等待更新';refreshLogs()
 }catch(e){$('updateResult').textContent=e.message;$('applyUpdate').disabled=$('checkUpdate').disabled=false}
};
let logsLoading=false,logEvents=[],logCursor='';
function loadLogSettings(d){
 setCapture(d.verbose_proxy===true);
 $('logCapture').disabled=false;
 const field=$('logDays');field.disabled=false;field.value=field.defaultValue=String(d.log_days??7);
 $('saveDays').hidden=true;$('retentionStatus').textContent=''
}
async function readCaptureSetting(){
 try{loadLogSettings(await fetchJSON('/api/runtime'))}
 catch(e){$('retentionStatus').textContent=e.message}
}
$('logDays').oninput=()=>{
 $('saveDays').hidden=$('logDays').value===$('logDays').defaultValue;
 $('retentionStatus').textContent=$('logDays').validity.valid?'':'请填写 1～30 的整数'
};
async function saveLogSettings(days){
 const field=$('logDays'),capture=$('logCapture'),wanted=capture.checked;
 if(days&&!field.reportValidity())return;
 const n=Number(field.value);
 if(days&&n<Number(field.defaultValue)&&!confirm('缩短保留期将清理超期日志，继续？'))return;
 field.disabled=capture.disabled=$('saveDays').disabled=true;
 try{
  const c=await fetchJSON('/api/runtime');
  const updated=await fetchJSON('/api/runtime',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({...c,...(days?{log_days:n}:{verbose_proxy:wanted})})});
  if(days){loadLogSettings(updated);$('retentionStatus').textContent='已保存保留期限'}
  else{
   setCapture(wanted);
   if(wanted)recordBrowser('capture','','enabled')
  }
  if(currentPane===$('diag'))refreshBackups();
  await refreshLogs()
 }catch(e){capture.checked=captureEnabled;$('retentionStatus').textContent=e.message}
 finally{field.disabled=capture.disabled=$('saveDays').disabled=false}
}
$('saveDays').onclick=()=>saveLogSettings(true);
$('logCapture').onchange=()=>saveLogSettings(false);
function logLevel(e){if(e.kind==='lan_http_setup_blocked')return 'warn';if(e.status>=500||e.kind.endsWith('_error')||e.kind.includes('rejected')||e.kind.includes('failed')||e.kind.includes('timeout')||e.kind.includes('javascript')||e.kind.includes('promise')||e.kind.includes('csp'))return 'error';if(e.status>=400||e.detail==='cross_origin_or_blocked')return 'warn';return 'info'}
const logClock=new Intl.DateTimeFormat('zh-CN',{timeZone:'Asia/Shanghai',dateStyle:'short',timeStyle:'medium',hourCycle:'h23'});
function paintLogs(){
 const names=new Map(services.map(s=>[s.id,s.name]));
 const mode=$('logFilter').value,service=$('logService').value,query=$('logSearch').value.trim().toLowerCase();
 const events=logEvents.filter(e=>(!service||e.service===service)&&(mode==='all'||mode==='error'&&logLevel(e)!=='info'||mode==='auth'&&(/auth|login|origin|cookie|session/.test(e.kind))||e.kind.startsWith(mode+'_'))&&(!query||[e.kind,e.service,e.status,e.detail,names.get(e.service)].join(' ').toLowerCase().includes(query)));
 const root=$('logsData'),fragment=document.createDocumentFragment();
 for(const e of events.reverse()){
  const tr=document.createElement('tr');tr.dataset.level=logLevel(e);
  const date=new Date(e.time),ts=Number.isNaN(+date)?'—':logClock.format(date);
  for(const [idx,value] of [ts,names.get(e.service)||e.service||'HomeHub',e.kind,e.status?'HTTP '+e.status:({error:'异常',warn:'注意',info:'信息'}[logLevel(e)]),[e.duration_ms?e.duration_ms+'ms':'',e.detail||''].filter(Boolean).join(' · ')].entries()){const td=document.createElement('td');td.textContent=value;if(idx===4)td.className='log-detail';tr.append(td)}fragment.append(tr);
 }
 if(!events.length){const tr=document.createElement('tr'),td=document.createElement('td');td.colSpan=5;td.textContent='暂无匹配日志。';tr.append(td);fragment.append(tr)}
 root.replaceChildren(fragment)
}
async function refreshLogs(){
 if(logsLoading||logsClearing)return;logsLoading=true;$('logsClear').disabled=true;
 try{
  await flushBrowser();
  const query=logCursor?'?cursor='+encodeURIComponent(logCursor):'';
  const d=await fetchJSON('/api/diagnostics'+query);
  showDiagnostics(d.report);
  logDelay=logCursor&&d.cursor===logCursor?Math.min(logDelay*2,60000):5000;
  if(!d.cursor||logCursor!==d.cursor){
   const keep=d.keep||0;
   if(keep>logEvents.length){logCursor='';throw Error('日志已变化，请刷新')}
   logEvents=(keep?logEvents.slice(-keep):[]).concat(d.events||[]);
   logCursor=d.cursor||'';
   paintLogs()
  }
  $('logsState').textContent='采集'+(captureEnabled?'已开启':'已关闭')+' · '+logEvents.length+' 条'
 }catch(e){$('logsState').textContent=e.message;logDelay=Math.min(logDelay*2,60000)}
 finally{logsLoading=false;if(!logsClearing)$('logsClear').disabled=false;scheduleLogRead()}
}
$('logsRefresh').onclick=refreshLogs;
$('logsClear').onclick=async()=>{
 if(logsLoading||logsClearing)return;
 if(!confirm('清空 HomeHub 及轮转历史日志？此操作不可撤销，不影响配置和登录。'))return;
 logsClearing=true;$('logsClear').disabled=true;$('logsRefresh').disabled=true;
 try{
  // Prevent a queued browser upload from restoring events just deleted.
  const deadline=Date.now()+5000;while(browserSending&&Date.now()<deadline)await new Promise(resolve=>setTimeout(resolve,100));
  if(browserSending)throw Error('日志仍在上传，请重试。');
  await fetchJSON('/api/diagnostics/clear',{method:'POST'});
  browserQueue=[];logEvents=[];logCursor='';paintLogs();$('logsState').textContent='日志已清理。';
 }catch(e){$('logsState').textContent=e.message}
 finally{logsClearing=false;$('logsClear').disabled=false;$('logsRefresh').disabled=false}
};
$('logFilter').onchange=paintLogs;$('logService').onchange=paintLogs;$('logSearch').oninput=paintLogs;
// Keep periodic work scoped to the visible tab and the active admin page.
let logTimer,healthTimer;
let logDelay=5000,updateBusy=false,logsInView=!window.IntersectionObserver;
function scheduleLogRead(){
 clearTimeout(logTimer);
 if(document.hidden||currentPane!==$('diag'))return;
 if(updatePending||updateBusy||logsInView)logTimer=setTimeout(refreshLogs,updatePending||updateBusy?5000:logDelay)
}
if(window.IntersectionObserver){
 new IntersectionObserver(([entry])=>{
  logsInView=entry.isIntersecting;
  scheduleLogRead()
 },{root:$('adminBody')}).observe($('logsData').closest('section'))
}
function checksVisible(){
 return !document.hidden&&$('settingsMenu').open&&!currentPane&&!$('healthBar').hidden
}
function syncPanelPolling(){
 clearTimeout(healthTimer);scheduleLogRead();
 if(document.hidden)return;
 if(checksVisible()&&checking)healthTimer=setTimeout(queryChecks,1800)
}
document.addEventListener('visibilitychange',()=>{
 syncPanelPolling();
 if(!document.hidden&&currentPane===$('diag'))refreshLogs()
});
