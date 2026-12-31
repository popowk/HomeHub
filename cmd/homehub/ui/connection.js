$('appLANManage').onclick=()=>openLANSetup(null,true);
async function openLANSetup(target,manage){
 if(typeof showLANSetup!=='function'&&!await needUI('access'))return;
 if(!$('lanHTTPSettings').open)showLANSetup(target,manage)
}
async function openCertificate(saved,draftRow,enable){
 if(typeof showCertificate!=='function'&&!await needUI('access'))return;
 if(!$('devicePinDialog').open&&services.some(s=>s.id===saved.id&&s.url===saved.url))showCertificate(saved,draftRow,enable)
}
function ikuaiButton(s){return adminAction('使用爱快证书',()=>openCertificate(s,null,true))}
// A peer certificate proves a TCP connection, not a working HTTPS page.
function portOnly(p){
 return p?.error==='tls_certificate'&&p.error_stage==='tls_handshake'&&
  ['untrusted_issuer','address_mismatch','certificate_time'].includes(p.tls_problem)
}
function probeFailure(p){
 if(p.error==='tls_certificate')return {pin_mismatch:'设备证书指纹不匹配',untrusted_issuer:'设备证书颁发者不受信任',address_mismatch:'设备地址与证书不匹配',certificate_time:'设备证书已过期或尚未生效'}[p.tls_problem]||'设备证书校验失败';
 if(p.error==='timeout')return {tcp_connect:'TCP 连接超时',tls_handshake:'TLS 握手超时',http_send:'发送 HTTP 请求超时',http_response:'已连接，等待 HTTP 响应超时'}[p.error_stage]||'连接超时';
 return {dns:'设备域名解析失败',tls:'TLS 握手失败',connection_refused:'设备端口拒绝连接',unreachable:'HomeHub 主机无法到达设备',connection_closed:'设备提前关闭连接',invalid_target:'设备地址不正确'}[p.error]||'连接失败';
}
async function testDevice(id){
 const device=services.find(s=>s.id===id);
 if(!device)return;
 const dialog=$('probeDialog'),root=$('probeAdvice'),retry=$('probeRetry');
 pendingProbe?.abort();
 const request=new AbortController();
 pendingProbe=request;
 root.textContent='正在从 HomeHub 检测 '+device.name+'…';
 root.setAttribute('aria-busy','true');
 directLink($('probeDirect'),null);
 $('probeDetails').open=false;$('probeDetails').hidden=true;$('probeResult').textContent='';$('probeCertificate').textContent='';
 $('probeCopy').hidden=true;$('probeCopy').onclick=null;$('probeCopyText').hidden=true;$('probeCopyText').value='';
 $('probeCopyStatus').textContent='';
 retry.onclick=()=>testDevice(id);retry.disabled=true;
 if(!dialog.open)dialog.showModal();
 dialog.scrollTop=0;
 try{
  const [data]=await Promise.all([
   fetchJSON('/api/probe',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id}),signal:request.signal}),
   typeof showProbeReport==='function'?null:loadUIBundle('probe')
  ]);
  if(request.signal.aborted||!dialog.open)return;
  const current=services.find(s=>s.id===id);
  if(!current||current.url!==device.url||current.mode!==device.mode){
   root.textContent='设备配置已变更，请关闭后重新选择设备。';return
  }
  if(data?.service!==id||(!data.error&&!(data.status>=100&&data.status<=599)))throw Error('检测结果不完整，请重新检测。');
  showProbeReport(data,current)
 }catch(e){
  if(!request.signal.aborted&&dialog.open){
   request.abort();
   root.textContent=e.status===404?'设备已变更，请刷新页面后再试。':'未能取得检测结果。'+e.message
  }
 }finally{
  if(pendingProbe===request){pendingProbe=null;retry.disabled=false;root.removeAttribute('aria-busy')}
 }
}
let pendingProbe=null;
$('probeClose').onclick=()=>$('probeDialog').close();
$('probeDialog').onclose=()=>{
 if($('probeDialog').open)return;
 pendingProbe?.abort();
 $('probeCopy').onclick=null;$('probeRetry').onclick=null;$('probeCopyText').value='';
 directLink($('probeDirect'),null)
};

// Keep error capture running even if the administrator never opens settings.
let captureEnabled=false,browserQueue=[],browserSending=false,logsClearing=false,captureTimer;
function setCapture(enabled){
 captureEnabled=enabled;
 if(!enabled)browserQueue=[];
 if($('logCapture'))$('logCapture').checked=enabled;
 syncCaptureTimer()
}
function recordBrowser(kind,service,detail,status=0,area){
 if(!captureEnabled)return;
 if(service&&!services.some(s=>s.id===service))service='';
 if(browserQueue.length>=120)browserQueue.shift();
 browserQueue.push({kind,service,detail,status,area});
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
function syncCaptureTimer(){
 clearInterval(captureTimer);
 if(captureEnabled&&!document.hidden)captureTimer=setInterval(flushBrowser,4000)
}
