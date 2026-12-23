async function fetchJSON(path,options,onHeaders){
 const controller=new AbortController();const timeout=setTimeout(()=>controller.abort(),path==='/api/update/check'?35000:15000);
 try{
  const r=await fetch(path,{...options,signal:controller.signal,cache:'no-store',credentials:'same-origin'});
  if(!r.ok){
   window.recordBrowser?.('api_error','','http',r.status);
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
 }catch(e){if(e.name==='AbortError'){window.recordBrowser?.('api_error','','timeout');throw Error('连接超时，请重试')}if(e instanceof TypeError){window.recordBrowser?.('api_error','','network');throw Error('网络连接失败，请重试')}if(e instanceof SyntaxError)window.recordBrowser?.('api_error','','invalid_response');throw e}
 finally{clearTimeout(timeout)}
}

// Start once while the browser parses the page and fetches the UI bundle.
// Consume the result only on first load. Retries always make a fresh request.
async function readHubConfig(){
 let token='';
 const data=await fetchJSON('/api/config',{headers:{'X-HomeHub-View':'hub'}},headers=>{token=headers.get('X-HomeHub-Services-Revision')||''});
 return {data,token}
}
let initialHubConfig=readHubConfig().catch(error=>({error}));
