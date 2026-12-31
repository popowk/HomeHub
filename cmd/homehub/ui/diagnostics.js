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
$('logCapture').checked=captureEnabled;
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
const logAreas={config:'首页配置',status:'设备状态',bookmarks:'网站与分类',trends:'热榜',network:'网络出口',weather:'天气',subscriptions:'订阅费用',history:'备份',runtime:'运行设置',diagnostics:'诊断',security:'登录与安全',notify:'通知',update:'更新',resources:'主机资源',device:'设备',settings:'站点设置'};
function blockedImage(e){
 return e.kind==='auth_request_rejected'&&e.status===403&&e.detail?.startsWith('cross_site;')&&e.detail.endsWith(';method=GET;site=cross-site;dest=image')
}
function logLevel(e){
 if(blockedImage(e))return 'notice';
 if(e.kind==='lan_http_setup_blocked')return 'warn';
 if(e.status>=500||/_error$|rejected|failed|timeout|javascript|promise|csp/.test(e.kind)||e.kind==='monitor_state'&&e.detail?.startsWith('unreachable:'))return 'error';
 return e.status>=400||e.detail==='cross_origin_or_blocked'?'warn':'info'
}
function logText(e){
 if(blockedImage(e))return ['跨站图片拦截','外站请求图片，已按来源规则拒绝'];
 if(e.kind==='browser_api_error'){
  const [reason,area]=(e.detail||'').split(';area=');
  const message={network:'网络连接失败',timeout:'连接超时',invalid_response:'返回格式异常',http:e.status===503?'服务暂不可用':'请求失败'}[reason]||'读取失败';
  return ['浏览器请求',[logAreas[area]||'接口未标明',message].join(' · ')]
 }
 if(e.kind==='monitor_state'&&e.detail?.startsWith('unreachable:')){
  const reason=e.detail.split(';')[0].slice(12);
  return ['设备检测',{connection_refused:'端口拒绝连接',timeout:'连接超时',unreachable:'网络不可达',connection_closed:'连接已关闭'}[reason]||e.detail]
 }
 return [e.kind,e.detail||'']
}
const logClock=new Intl.DateTimeFormat('zh-CN',{timeZone:'Asia/Shanghai',dateStyle:'short',timeStyle:'medium',hourCycle:'h23'});
let logLimit=50;
function paintLogs(){
 const names=new Map(services.map(s=>[s.id,s.name]));
 const mode=$('logFilter').value,service=$('logService').value,query=$('logSearch').value.trim().toLowerCase();
 const root=$('logsData'),fragment=document.createDocumentFragment();
 let total=0;
 for(let i=logEvents.length-1;i>=0;i--){
  const e=logEvents[i],next=logEvents[i+1];
  // Older versions logged the same denied image twice. Keep the detailed record.
  if(e.kind==='origin_rejected'&&e.detail==='cross_site'&&next&&blockedImage(next)&&Math.abs(Date.parse(next.time)-Date.parse(e.time))<1000)continue;
  if(service&&e.service!==service)continue;
  const level=logLevel(e);
  if(mode==='error'?!['error','warn'].includes(level):mode==='auth'?!/auth|login|origin|cookie|session/.test(e.kind):mode!=='all'&&!e.kind.startsWith(mode+'_'))continue;
  const name=names.get(e.service)||e.service||'HomeHub',[label,detail]=logText(e);
  if(query&&![e.kind,e.service,e.status,e.detail,name,label,detail].join(' ').toLowerCase().includes(query))continue;
  if(++total>logLimit)continue;
  const tr=document.createElement('tr');tr.dataset.level=level;
  const date=new Date(e.time),ts=Number.isNaN(+date)?'—':logClock.format(date);
  const status=e.status?'HTTP '+e.status:({error:'异常',warn:'注意',info:'信息'}[level]);
  for(const [idx,value] of [ts,name,label,status,[e.duration_ms?e.duration_ms+'ms':'',detail].filter(Boolean).join(' · ')].entries()){
   const td=document.createElement('td');td.textContent=value;
   if(idx===2&&label!==e.kind)td.title=e.kind;
   if(idx===4){td.className='log-detail';if(detail!==e.detail)td.title=e.detail||''}
   tr.append(td)
  }
  fragment.append(tr)
 }
 if(!total){const tr=document.createElement('tr'),td=document.createElement('td');td.colSpan=5;td.textContent='暂无匹配日志。';tr.append(td);fragment.append(tr)}
 root.replaceChildren(fragment);
 $('moreLogs').hidden=total<=logLimit;
 $('moreLogs').textContent='查看更多（已显示 '+Math.min(total,logLimit)+' / '+total+'）'
}
function resetLogView(){
 logLimit=50;$('logsData').closest('.log-table-wrap').scrollTop=0;paintLogs()
}
$('moreLogs').onclick=()=>{logLimit+=50;paintLogs()};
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
$('logFilter').onchange=$('logService').onchange=$('logSearch').oninput=resetLogView;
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
