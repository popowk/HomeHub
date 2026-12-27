let statusFilter='all';
function filterHubCards(){
 for(const b of $('statusFilters').children)b.setAttribute('aria-pressed',String(b.dataset.filter===statusFilter));
 $('directLinks').hidden=statusFilter!=='all';
 $('apiCards').hidden=statusFilter!=='all'||!$('apiCards').childElementCount;
 let group,count;
 for(const el of $('cards').children){
  if(el.tagName==='H3'){group=el;group.hidden=true;count=0;continue}
  if(!el.classList.contains('service-tile'))continue;
  el.hidden=statusFilter!=='all'&&el.dataset.category!==statusFilter;
  if(!el.hidden){group.hidden=false;group.lastElementChild.textContent=++count}
 }
}
$('statusFilters').onclick=e=>{
 const b=e.target.closest('button');if(!b)return;
 statusFilter=b.dataset.filter;filterHubCards()
};
function paintStatus(){
 const labels={reachable:'可连接',restricted:'访问受限',degraded:'服务异常',unreachable:'连接失败',unknown:'未检测',disabled:'监控关闭'};
 const counts={all:services.length,online:0,issue:0,unknown:0};
 for(const node of document.querySelectorAll('[data-status-id]')){
  const x=statusMap.get(node.dataset.statusId),state=x?.state||'unknown',probe=x?.probe;
  const category=state==='reachable'?'online':['restricted','degraded','unreachable'].includes(state)?'issue':'unknown';
  node.closest('article').dataset.category=category;counts[category]++;
  const code=probe?.status,ms=Number.isFinite(probe?.duration_ms)?probe.duration_ms+' ms':'';
  const label=code===401?'需认证':code===403?'禁止访问':code>=400?'探测 '+code:labels[state]||'未检测';
  node.dataset.state=state;
  node.textContent=category==='online'&&ms?ms:label;
  node.title=['测试连接',code?'主机探测 HTTP '+code:label,probe?.error&&probeFailure(probe),ms,x?.checked_at&&new Date(x.checked_at).toLocaleTimeString()].filter(Boolean).join(' · ');
  node.setAttribute('aria-description',node.title);
  const primary=node.closest('article').querySelector('.card-target');
  if(primary&&!nativePanel){
   if(!primary.dataset.actionTitle)primary.dataset.actionTitle=primary.title;
   if(!siteInfo.look?.minimalHub){primary.title=primary.dataset.actionTitle;continue}
   const svc=services.find(s=>s.id===node.dataset.statusId);
   primary.title=[svc?.name,siteInfo.widgets?.hideAddress?'':svc?.url,label,ms].filter(Boolean).join(' · ');
   primary.querySelector('.tile-name')?.removeAttribute('title')
  }
 }
 for(const b of $('statusFilters').children){
  const key=b.dataset.filter,n=counts[key];
  b.firstElementChild.textContent=n;
  b.hidden=key!=='all'&&!n
 }
 const redundant=counts.all===counts.online;
 $('statusFilters').parentElement.hidden=redundant;
 if(redundant||!counts[statusFilter])statusFilter='all';
 filterHubCards();
 for(const b of document.querySelectorAll('[data-ikuai-id]')){
  const s=services.find(row=>row.id===b.dataset.ikuaiId);b.hidden=!offerIKuai(s,statusMap.get(b.dataset.ikuaiId)?.probe)
 }
}
let polling=false,statusFailures=0,statusRetryAt=0;
function pollOverview(){
 if(document.hidden||Date.now()<statusRetryAt)return;
 if($('settingsMenu').open&&currentPane!==$('runtimeDialog')&&$('connectionNotice').hidden)return;
 if(configLoaded&&$('overview').hidden&&currentPane!==$('runtimeDialog')&&$('connectionNotice').hidden)return;
 refreshStatus()
}
function statusFailed(){
 statusFailures=Math.min(statusFailures+1,5);
 statusRetryAt=Date.now()+Math.min(300000,30000*2**(statusFailures-1))
}
async function refreshStatus(){if(polling||document.hidden)return;if(!configLoaded){await load();return}polling=true;try{const data=await fetchJSON('/api/status',{headers:{'X-HomeHub-View':'hub'}});statusMap=new Map((data.device_status??data).map(x=>[x.id,x]));paintStatus();clearConnection();if($('runtimeDialog').open)refreshResources();refreshDeviceMetrics(data.device_metrics)}catch(e){statusFailed();showConnection(e.status===401?'登录已失效，请保存未提交的操作并重新登录。':'HomeHub 连接暂时中断，保留当前页面，恢复后将自动刷新状态。'+e.message,e.status===401)}finally{polling=false}}
$('retryConnection').onclick=()=>{if(configLoaded)refreshStatus();else load()};
window.addEventListener('online',refreshStatus);
async function refreshDeviceMetrics(snapshot){try{deviceMetricsMap=snapshot??await fetchJSON('/api/device-metrics');for(const node of document.querySelectorAll('[data-metrics-id]')){const d=deviceMetricsMap[node.dataset.metricsId];if(!d){node.textContent='';continue}if(d.state!=='ok'){const states={pending:'等待设备指标采集',unsupported:'设备未返回支持的指标',invalid_response:'指标响应异常或过大',tls_certificate:'指标证书校验失败',timeout:'指标采集超时',http_error:'指标 HTTP 请求失败',unreachable:'指标端点无法连接'};node.textContent=states[d.state]||'设备指标暂不可用';continue}const values=[];if(typeof d.cpu_percent==='number')values.push('CPU '+d.cpu_percent.toFixed(1)+'%');if(d.memory_total_bytes>0&&typeof d.memory_available_bytes==='number')values.push('内存 '+(100*(1-d.memory_available_bytes/d.memory_total_bytes)).toFixed(1)+'%');if(d.root_size_bytes>0&&typeof d.root_available_bytes==='number')values.push('根分区 '+(100*(1-d.root_available_bytes/d.root_size_bytes)).toFixed(1)+'%');if(typeof d.load_1==='number')values.push('负载 '+d.load_1.toFixed(2));node.textContent=values.join(' · ')||'指标在线'}}catch(e){for(const node of document.querySelectorAll('[data-metrics-id]'))node.textContent=''}}
function mib(n){return typeof n==='number'?(n/1048576).toFixed(1)+' MiB':'—'}
async function refreshResources(){
 try{
  const d=await fetchJSON('/api/resources'),parts=[];
  if(typeof d.process_rss_bytes==='number')parts.push('进程内存 '+mib(d.process_rss_bytes));
  if(d.container_memory_bytes>0)parts.push('容器内存 '+mib(d.container_memory_bytes));
  if(typeof d.data_filesystem_free_bytes==='number')parts.push('数据盘剩余 '+(d.data_filesystem_free_bytes/1073741824).toFixed(1)+' GiB');
  $('resourceSummary').textContent=parts.join(' · ')
 }catch{$('resourceSummary').textContent='资源状态暂不可用'}
}
$('menuRuntime').onclick=async()=>{
 const dialog=$('runtimeDialog');if(currentPane===dialog)return;adminPage('menuRuntime');refreshResources();$('notifyDetails').open=false;
 $('runtimeMessage').textContent='读取中…';$('runtimeSave').disabled=true;
 try{const d=await fetchJSON('/api/runtime');if(!dialog.open)return;$('monitorEnabled').checked=d.monitor_enabled;$('monitorSeconds').value=d.monitor_seconds;$('monitorSeconds').disabled=!d.monitor_enabled;$('runtimeMessage').textContent='';$('runtimeSave').disabled=false}catch(e){$('runtimeMessage').textContent=e.message}
};
$('monitorEnabled').onchange=()=>{$('monitorSeconds').disabled=!$('monitorEnabled').checked};
let notifyTicket=0;
function renderNotify(n){
 const form=$('notifyForm');
 form.reset();form.hidden=!!n.managed;
 $('notifySummary').textContent=(n.enabled?'Webhook 已启用 · 成功 '+n.sent+' · 失败 '+n.failed+' · 待发送 '+n.queued:n.configured?'通知已暂停':'未配置')+(n.managed?' · 环境变量管理':'');
 $('notifyThreshold').value=String(n.threshold||(n.configured?1:2));
 $('notifyEnabled').checked=!!n.enabled;$('notifyRestricted').checked=!!n.restricted;
 $('notifyEndpoint').placeholder=n.configured?'已保存，留空保留原地址':'https://open.feishu.cn/open-apis/bot/v2/hook/…';
 $('notifySecret').placeholder=n.signed?'已保存，更换地址时请重新输入':'机器人启用签名校验时填写';
 $('clearSignRow').hidden=!n.signed;$('removeNotify').hidden=!n.configured;
 $('testNotify').hidden=!n.enabled
}
function closeNotify(){
 notifyTicket++;$('notifyForm').reset();$('notifyForm').hidden=true;$('testNotify').hidden=true;$('notifyResult').textContent=''
}
$('runtimeDialog').addEventListener('close',closeNotify);
$('notifyDetails').ontoggle=async()=>{
 closeNotify();if(!$('notifyDetails').open)return;
 const id=notifyTicket;$('notifySummary').textContent='读取中…';
 try{const n=await fetchJSON('/api/notify');if(id===notifyTicket)renderNotify(n)}
 catch{if(id===notifyTicket)$('notifySummary').textContent='通知配置读取失败'}
};
async function submitNotify(remove=false){
 const status=$('notifyResult'),panel=$('notifyDetails'),id=notifyTicket;
 const data={threshold:Number($('notifyThreshold').value),enabled:$('notifyEnabled').checked,endpoint:$('notifyEndpoint').value.trim(),secret:$('notifySecret').value.trim(),restricted:$('notifyRestricted').checked,clearSecret:$('clearSign').checked,remove};
 if(!remove&&data.enabled&&!$('monitorEnabled').checked){status.textContent='请先启用并保存定时检测。';return}
 panel.inert=true;status.textContent='保存中…';
 try{
  const n=await fetchJSON('/api/notify',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)});
  if(id===notifyTicket){renderNotify(n);status.textContent=remove?'已清除通知配置':'已保存'}
 }catch(e){if(id===notifyTicket)status.textContent=e.status===400?'请检查飞书机器人地址和签名密钥。':e.message}
 finally{panel.inert=false}
}
$('notifyForm').onsubmit=e=>{e.preventDefault();submitNotify()};
$('removeNotify').onclick=()=>{if(confirm('清除飞书地址和签名，并停用通知？'))submitNotify(true)};
$('testNotify').onclick=async()=>{
 const id=notifyTicket,status=$('notifyResult');
 if($('notifyEndpoint').value||$('notifySecret').value||$('clearSign').checked){status.textContent='请先保存通知配置。';return}
 $('testNotify').disabled=true;status.textContent='正在发送…';
 try{
  const result=await fetchJSON('/api/notify/test',{method:'POST'});
  if(id===notifyTicket){
   status.textContent=result.delivered?'测试通知已送达':result.temporary?'暂未送达，请检查网络或稍后重试。':'发送失败，请检查机器人地址、签名和关键词。';
   const current=await fetchJSON('/api/notify').catch(()=>null);
   if(current&&id===notifyTicket)$('notifySummary').textContent='Webhook 已启用 · 成功 '+current.sent+' · 失败 '+current.failed+' · 待发送 '+current.queued
  }
 }catch(e){if(id===notifyTicket)status.textContent=e.message}
 finally{$('testNotify').disabled=false}
};
