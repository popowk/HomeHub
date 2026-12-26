let captureEnabled=false,browserQueue=[],browserSending=false,logsLoading=false,logsClearing=false,logEvents=[],logCursor='';
function setCapture(enabled){
 captureEnabled=enabled;
 if(!enabled)browserQueue=[];
 $('logCapture').checked=enabled;
 syncCaptureTimer()
}
function recordBrowser(kind,service,detail,status=0){
 if(!captureEnabled)return;
 if(service&&!services.some(s=>s.id===service))service='';
 if(browserQueue.length>=120)browserQueue.shift();
 browserQueue.push({kind,service,detail,status});
}
function errorKind(e){const types={TypeError:'type_error',ReferenceError:'reference_error',SyntaxError:'syntax_error',NetworkError:'network_error',SecurityError:'security_error'};return types[e?.name]||'other'}
function resourceKind(e){const k=e?.target?.tagName?.toLowerCase();return ['script','link','img','iframe'].includes(k)?k:'other'}
function directiveKind(e){const k=e.effectiveDirective||'';for(const n of ['frame-src','frame-ancestors','script-src','connect-src','style-src'])if(k===n||k.startsWith(n+'-'))return n;return 'other'}
function bindBrowserErrors(win,id){
 // Only the same-origin document can be observed, and only after load.
 win.addEventListener('error',e=>{if(e.target&&e.target!==win&&e.target.tagName)recordBrowser('resource_error',id,resourceKind(e));else recordBrowser('javascript',id,errorKind(e.error))},true);
 win.addEventListener('unhandledrejection',e=>recordBrowser('promise',id,errorKind(e.reason)));
 win.addEventListener('securitypolicyviolation',e=>recordBrowser('csp',id,directiveKind(e)));
}
bindBrowserErrors(window,'');
window.addEventListener('online',()=>recordBrowser('connectivity','','online'));
window.addEventListener('offline',()=>recordBrowser('connectivity','','offline'));
function captureFrame(f,id,route){
 recordBrowser('frame_start',id,route);
 let timer=setTimeout(()=>{if(f.isConnected)recordBrowser('frame_timeout',id,route)},15000);
 f.addEventListener('error',()=>{clearTimeout(timer);recordBrowser('frame_error',id,route)});
 f.addEventListener('load',()=>{
  clearTimeout(timer);recordBrowser('frame_load',id,route);
  try{const doc=f.contentDocument;if(!doc||!f.contentWindow)throw Error('unavailable');recordBrowser('frame_visibility',id,'same_origin_document');bindBrowserErrors(f.contentWindow,id)}catch(e){recordBrowser('frame_visibility',id,'cross_origin_or_blocked')}
 });
}
async function flushBrowser(){
 if(!captureEnabled||browserSending||logsClearing||!browserQueue.length)return;
 browserSending=true;const batch=browserQueue.splice(0,24);
 try{const r=await fetch('/api/diagnostics/browser',{method:'POST',headers:{'Content-Type':'application/json'},credentials:'same-origin',cache:'no-store',body:JSON.stringify(batch)});
  if(r.status===409||r.status===401)setCapture(false);
  else if(captureEnabled&&(r.status>=500||r.status===429))browserQueue=batch.concat(browserQueue).slice(-120)
 }catch{if(captureEnabled)browserQueue=batch.concat(browserQueue).slice(-120)}finally{browserSending=false}
}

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
  updateBusy=updatePending||['queued','checking','verifying','downloading','installing'].includes(d.report.update?.last_state);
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
let statusTimer,logTimer,captureTimer,healthTimer;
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
function syncCaptureTimer(){
 clearInterval(captureTimer);
 if(captureEnabled&&!document.hidden)captureTimer=setInterval(flushBrowser,4000)
}
function watchVisibility(){
 clearInterval(statusTimer);
 syncPanelPolling();syncCaptureTimer();
 if(document.hidden)return;
 statusTimer=setInterval(pollOverview,30000);
}
document.addEventListener('visibilitychange',()=>{
 watchVisibility();
 if(document.hidden)return;
 pollOverview();
 if(currentPane===$('diag'))refreshLogs()
});
