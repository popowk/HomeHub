let statusFilter='all';
function setText(id,text){updateText($(id),text)}
function updateText(node,text){
 if(node.textContent!==text)node.textContent=text
}
function filterHubCards(){
 for(const b of $('statusFilters').children){
  const selected=String(b.dataset.filter===statusFilter);
  if(b.getAttribute('aria-pressed')!==selected)b.setAttribute('aria-pressed',selected)
 }
 const filtered=statusFilter!=='all';
 $('directLinks').toggleAttribute('hidden',filtered);
 $('apiCards').toggleAttribute('hidden',filtered||!$('apiCards').childElementCount);
 let group,count=0;
 function finish(){
  if(!group)return;
  group.toggleAttribute('hidden',!count);
  updateText(group.lastElementChild,String(count))
 }
 for(const el of $('cards').children){
  if(el.tagName==='H3'){finish();group=el;count=0;continue}
  if(!el.classList.contains('service-tile'))continue;
  el.toggleAttribute('hidden',filtered&&el.dataset.category!==statusFilter);
  if(!el.hidden)count++
 }
 finish()
}
$('statusFilters').onclick=e=>{
 const b=e.target.closest('button');if(!b)return;
 statusFilter=b.dataset.filter;filterHubCards()
};
function paintStatus(){
 const labels={tcp:'已连通',reachable:'可连接',restricted:'访问受限',degraded:'服务异常',unreachable:'连接失败',unknown:'未检测',disabled:'监控关闭'};
 const counts={all:services.length,online:0,issue:0,unknown:0};
 for(const node of document.querySelectorAll('[data-status-id]')){
  const x=statusMap.get(node.dataset.statusId),probe=x?.probe;
  const state=x?.state==='unreachable'&&portOnly(probe)?'tcp':x?.state||'unknown';
  const category=state==='reachable'||state==='tcp'?'online':['restricted','degraded','unreachable'].includes(state)?'issue':'unknown';
  const tile=node.closest('article');
  if(tile.dataset.category!==category)tile.dataset.category=category;
  counts[category]++;
  const code=probe?.status,ms=Number.isFinite(probe?.duration_ms)?probe.duration_ms+' ms':'';
  const label=code===401?'需认证':code===403?'禁止访问':code>=400?'探测 '+code:labels[state]||'未检测';
  if(node.dataset.state!==state)node.dataset.state=state;
  updateText(node,state==='reachable'&&ms?ms:label);
  const title=['测试连接',code?'主机探测 HTTP '+code:label,state==='tcp'?'网页未验证':probe?.error&&probeFailure(probe),ms,x?.checked_at&&new Date(x.checked_at).toLocaleTimeString()].filter(Boolean).join(' · ');
  if(node.title!==title){node.title=title;node.setAttribute('aria-description',title)}
  const primary=tile.querySelector('.card-target');
  if(primary&&!nativePanel){
   if(!primary.dataset.actionTitle)primary.dataset.actionTitle=primary.title;
   let action=primary.dataset.actionTitle;
   if(siteInfo.look?.minimalHub){
    const name=primary.querySelector('.tile-name');
    action=[name?.textContent,siteInfo.widgets?.hideAddress?'':tile.querySelector('.tile-address').textContent,label,ms].filter(Boolean).join(' · ');
    name?.removeAttribute('title')
   }
   if(primary.title!==action)primary.title=action
  }
 }
 for(const b of $('statusFilters').children){
  const key=b.dataset.filter,n=counts[key];
  updateText(b.firstElementChild,String(n));
  b.toggleAttribute('hidden',key!=='all'&&!n)
 }
 const redundant=counts.all===counts.online;
 $('statusFilters').parentElement.toggleAttribute('hidden',redundant);
 if(redundant||!counts[statusFilter])statusFilter='all';
 filterHubCards();
}
let polling=false,statusFailures=0,statusTag='',statusEpoch=0;
function invalidateStatus(){statusTag='';statusEpoch++}
function pollOverview(){
 if(document.hidden||Date.now()<statusDue)return scheduleStatus();
 clearTimeout(statusTimer);statusTimer=setTimeout(pollOverview,30000);
 if(($('settingsMenu').open||configLoaded&&$('overview').hidden)&&currentPane!==$('runtimeDialog')&&$('connectionNotice').hidden)return;
 return refreshStatus()
}
function statusFailed(){
 statusFailures=Math.min(statusFailures+1,5);
 scheduleStatus(Math.min(300000,30000*2**(statusFailures-1)))
}
async function refreshStatus(){
 if(polling||document.hidden)return;
 if(!configLoaded)return load();
 polling=true;
 const epoch=statusEpoch,headers={'X-HomeHub-View':'hub'};
 if(statusTag)headers['If-None-Match']=statusTag;
 try{
  let tag;
  const data=await fetchJSON('/api/status',{headers},h=>{tag=h.get('ETag')});
  if(epoch!==statusEpoch)return;
  if(data!==undefined){
   statusMap=new Map((data.device_status??data).map(x=>[x.id,x]));
   statusEpoch++;paintStatus();refreshDeviceMetrics(data.device_metrics);statusTag=tag
  }
  clearConnection();
  if($('runtimeDialog').open)refreshResources()
 }catch(e){
  if(epoch!==statusEpoch)return;
  if(e.status===401)loadDirectLinks([],true);
  statusFailed();showConnection(e.status===401?'登录已失效，请保存未提交的操作并重新登录。':'HomeHub 连接暂时中断，保留当前页面，恢复后将自动刷新状态。'+e.message,e.status===401)
 }finally{polling=false}
}
$('retryConnection').onclick=refreshStatus;
window.addEventListener('online',refreshStatus);
const metricErrors={pending:'等待设备指标采集',unsupported:'设备未返回支持的指标',invalid_response:'指标响应异常或过大',tls_certificate:'指标证书校验失败',timeout:'指标采集超时',http_error:'指标 HTTP 请求失败',unreachable:'指标端点无法连接'};
function metricText(d){
 if(!d)return '';
 if(d.state!=='ok')return metricErrors[d.state]||'设备指标暂不可用';
 const values=[];
 if(typeof d.cpu_percent==='number')values.push('CPU '+d.cpu_percent.toFixed(1)+'%')
 if(d.memory_total_bytes>0&&typeof d.memory_available_bytes==='number')values.push('内存 '+(100*(1-d.memory_available_bytes/d.memory_total_bytes)).toFixed(1)+'%')
 if(d.root_size_bytes>0&&typeof d.root_available_bytes==='number')values.push('根分区 '+(100*(1-d.root_available_bytes/d.root_size_bytes)).toFixed(1)+'%')
 if(typeof d.load_1==='number')values.push('负载 '+d.load_1.toFixed(2))
 return values.join(' · ')||'指标在线'
}
async function refreshDeviceMetrics(snapshot){
 const epoch=statusEpoch;
 let metrics;
 try{metrics=snapshot??await fetchJSON('/api/device-metrics')}catch{}
 if(epoch!==statusEpoch)return;
 for(const node of document.querySelectorAll('[data-metrics-id]')){
  updateText(node,metricText(metrics?.[node.dataset.metricsId]))
 }
}
let statusTimer,statusDue=Date.now()+30000;
function scheduleStatus(delay){
 clearTimeout(statusTimer);
 if(delay)statusDue=Date.now()+delay;
 if(!document.hidden)statusTimer=setTimeout(pollOverview,Math.max(0,statusDue-Date.now()))
}
function watchVisibility(){
 syncCaptureTimer();scheduleStatus()
}
document.addEventListener('visibilitychange',watchVisibility);
