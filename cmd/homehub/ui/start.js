function apiArea(path){
 const key=path.split(/[/?]/)[2];
 switch(key){
  case 'bookmarks':case 'direct-links':case 'quick-sites':return 'bookmarks';
  case 'probe':case 'device-metrics':case 'device-login':return 'device';
  case 'site-settings':case 'layout':case 'lan-http':return 'settings';
  default:return ['config','status','weather','network','trends','subscriptions','history','runtime','diagnostics','security','notify','update','resources'].includes(key)?key:'other'
 }
}
function jsonPost(value,headers){
 return {method:'POST',headers:{'Content-Type':'application/json',...headers},body:JSON.stringify(value)}
}
async function fetchJSON(path,options,onHeaders){
 const controller=new AbortController();const timeout=setTimeout(()=>controller.abort(),path==='/api/update/check'?35000:15000);
 const signal=options?.signal,abort=()=>controller.abort();
 if(signal?.aborted)abort();else signal?.addEventListener('abort',abort,{once:true});
 const report=(reason,status=0)=>window.recordBrowser?.('api_error','',reason,status,apiArea(path));
 try{
  // One retry within the original deadline for transient read failures only.
  const read=()=>fetch(path,{...options,signal:controller.signal,cache:'no-store',credentials:'same-origin'});
  const retry=(!options?.method||options.method==='GET')&&!options?.body&&/^\/api\/(config|status|bookmarks|direct-links|weather|network|history|runtime|diagnostics|resources)(?:\?|$)/.test(path);
  let r;
  try{r=await read()}catch(e){
   if(!retry||!(e instanceof TypeError)||controller.signal.aborted||navigator.onLine===false)throw e
  }
  if(!r||(retry&&[502,503,504].includes(r.status)&&!r.headers.has('Retry-After'))){
   await new Promise(resolve=>setTimeout(resolve,350));
   r=await read()
  }
  if(r.status===304&&options?.headers?.['If-None-Match'])return null;
  if(!r.ok){
   report('http',r.status);
   const messages={401:'登录已失效',403:'来源校验或权限不足',429:'请求过于频繁',502:'上游连接失败',503:'服务暂不可用'};
   const e=Error(messages[r.status]||'HTTP '+r.status);e.status=r.status;
   if(path==='/api/security/password')e.passwordReason=r.headers.get('X-HomeHub-Password-Reason');
   if(path==='/api/lan-http'){
    e.lanReason=r.headers.get('X-HomeHub-LAN-Reason')||r.headers.get('X-HomeHub-Auth-Reason');
    if(r.status===400&&e.lanReason&&r.headers.get('Content-Type')?.includes('application/json')){
     try{const d=await r.json();if(d.setup?.reason===e.lanReason)e.lanSocketPath=d.setup.socket_path}catch{}
    }
   }
   throw e
  }
  onHeaders?.(r.headers);return await r.json()
 }catch(e){
  if(signal?.aborted)throw e;
  if(e.name==='AbortError'){report('timeout');throw Error('连接超时，请重试')}
  if(e instanceof TypeError){report('network');throw Error('网络连接失败，请重试')}
  if(e instanceof SyntaxError)report('invalid_response');
  throw e
 }
 finally{clearTimeout(timeout);signal?.removeEventListener('abort',abort)}
}

// Start once while the browser parses the page and fetches the UI bundle.
// Consume the result only on first load. Retries always make a fresh request.
async function readHubConfig(){
 let token='';
 const data=await fetchJSON('/api/config',{headers:{'X-HomeHub-View':'hub'}},headers=>{token=headers.get('X-HomeHub-Services-Revision')||''});
 return {data,token}
}
let initialHubConfig=readHubConfig().catch(error=>({error}));
