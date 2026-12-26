// Each document closes over its own route. No global active device or routing cookie.
(()=>{
'use strict';
const id=document.currentScript.dataset.device;
if(!/^[a-z][a-z0-9-]{0,31}\.[A-Za-z0-9_-]{22}$/.test(id))return;
const origin=new URL(document.currentScript.dataset.origin);
const namespace='hh:'+id+':';
const device=id.split('.')[0];
// qBittorrent's desktop expects parent to be itself for ClientData and
// MooTools geometry. Leave its own child dialogs and other devices alone.
if(device==='qbit'&&window.parent===window.top&&window!==window.top&&['/','/index.html'].includes(location.pathname)){
 try{Object.defineProperty(window,'parent',{configurable:true,value:window})}catch{}
}
const explicitAuth='X-HomeHub-Application-Auth';
function routed(value){try{const u=new URL(value,document.baseURI);return u.origin===location.origin&&u.searchParams.get('hh')===id}catch{return false}}
function tag(value){
 const s=String(value);
 if(!s||s[0]==='#')return s;
 let u;try{u=new URL(s,document.baseURI)}catch{return s}
 if(!['http:','https:','ws:','wss:'].includes(u.protocol)||u.username||u.password)return s;
 const ws=u.protocol.startsWith('ws');
 if(u.host===origin.host&&u.protocol.replace(/^ws/,'http')===origin.protocol){
  u.protocol=ws?location.protocol.replace(/^http/,'ws'):location.protocol;u.host=location.host;
 }
 if(u.host!==location.host||u.protocol.replace(/^ws/,'http')!==location.protocol)return s;
 // DSM joins the root '/' and an absolute Socket.IO path. Correct only
 // this exact same-host endpoint. Never treat //other-host as local.
 if(device==='nas'&&u.pathname==='//synoscgi.sock/socket.io/')u.pathname='/synoscgi.sock/socket.io/';
 const route=u.searchParams.getAll('hh');
 if(route.length&& (route.length!==1||route[0]!==id))throw new TypeError('HomeHub device mismatch');
 if(!route.length)u.search+=(u.search?'&':'?')+'hh='+id;
 return u.href;
}
function patch(proto,key,wrap){
 const old=proto[key];if(typeof old==='function')proto[key]=wrap(old)
}
const internal=new WeakSet();
patch(XMLHttpRequest.prototype,'open',old=>function(method,url,...rest){url=tag(url);if(routed(url))internal.add(this);else internal.delete(this);return old.call(this,method,url,...rest)});
patch(XMLHttpRequest.prototype,'setRequestHeader',old=>function(k,v){if(internal.has(this)&&String(k).toLowerCase()==='authorization')return old.call(this,explicitAuth,id+' '+v);return old.call(this,k,v)});
patch(window,'fetch',old=>function(arg,init){
 if(arg instanceof Request){const url=tag(arg.url);if(url!==arg.url)arg=new Request(url,arg)}
 else arg=tag(arg);
 if(routed(arg instanceof Request?arg.url:arg)){
  const headers=new Headers(init?.headers??(arg instanceof Request?arg.headers:undefined));
  if(headers.has('Authorization')){headers.set(explicitAuth,id+' '+headers.get('Authorization'));headers.delete('Authorization');init={...init,headers}}
 }
 return old.call(this,arg,init)
});
// Pace only known DSM dashboard reads. Do not parse uploads, replay requests,
// cache responses or delay mutations, authentication or compound commands.
function dsmReadQueue(){
 const reads=new Set([
  'SYNO.Core.Package:list','SYNO.Core.Package:get','SYNO.Core.Package.Server:list',
  'SYNO.Core.Package.Installation:status','SYNO.Core.System.Utilization:get',
  'SYNO.Core.System:info','SYNO.Core.System.Status:get','SYNO.Core.System.Process:list',
  'SYNO.Core.Notification:list','SYNO.Core.TaskScheduler:list'
 ]);
 function eligible(url,body){
  if(typeof body!=='string'||body.length>8192||!routed(url))return false;
  const u=new URL(url,document.baseURI);
  if(u.pathname!=='/webapi/entry.cgi'||[...u.searchParams.keys()].some(k=>k!=='hh'))return false;
  const p=new URLSearchParams(body);
  return p.getAll('api').length===1&&p.getAll('method').length===1&&
   !p.has('compound')&&!p.has('action')&&reads.has(p.get('api')+':'+p.get('method'))
 }
 let credit=3,last=performance.now(),timer,failures=0,until=0;
 const queue=[],pending=new Map(),peers=new Map();
 // Share only anonymous pacing signals. Never send the route, request or reply.
 let bus,peer;
 function connect(){
  if(!window.BroadcastChannel||bus)return;
  try{
   peer=window.crypto.randomUUID?.()||Array.from(window.crypto.getRandomValues(new Uint8Array(18)),n=>n.toString(16).padStart(2,'0')).join('');
   bus=new window.BroadcastChannel('homehub-dsm-reads');
   bus.onmessage=({data})=>{
    if(typeof data!=='string'||data.length!==36||data===peer)return;
    if(peers.size<16||peers.has(data))peers.set(data,performance.now())
   }
  }catch{bus=null}
 }
 connect();
 window.addEventListener?.('pagehide',()=>{bus?.close();bus=null;peers.clear()});
 window.addEventListener?.('pageshow',connect);
 function gapFor(now){
  for(const [key,seen] of peers)if(now-seen>10000)peers.delete(key);
  return Math.max(document.hidden?2500:750,750*(1+peers.size))
 }
 function result(status){
  if(!status||status===429||status>=500){
   failures=Math.min(failures+1,4);
   until=performance.now()+500*2**failures
  }else if(status<400){failures=0;until=0}
 }
 function drain(){
  clearTimeout(timer);
  while(queue.length){
   const item=queue[0];
   if(item.cancelled){queue.shift();continue}
   const now=performance.now(),gap=gapFor(now);
   credit=Math.min(document.hidden?1:3,credit+(now-last)/gap);last=now;
   const delay=Math.max(until-now,(1-credit)*gap);
   if(delay>0){timer=setTimeout(drain,Math.ceil(delay));return}
   queue.shift();credit--;bus?.postMessage(peer);item.start()
  }
 }
 document.addEventListener('visibilitychange',drain);
 function enqueue(item){
  for(let i=queue.length-1;i>=0;i--)if(queue[i].cancelled)queue.splice(i,1);
  if(queue.length>=24){item.overflow();return}
  queue.push(item);drain()
 }
 const requests=new WeakMap(),proto=XMLHttpRequest.prototype;
 patch(proto,'open',old=>function(method,url,...args){
  const prev=requests.get(this);if(prev)prev.cancelled=true;
  requests.delete(this);
  const ret=old.call(this,method,url,...args);
  if(String(method).toUpperCase()==='POST'&&(args[0]===undefined||args[0]))requests.set(this,{url:tag(url)});
  return ret
 });
 patch(proto,'abort',old=>function(){
  const item=requests.get(this);if(item)item.cancelled=true;
  requests.delete(this);return old.call(this)
 });
 patch(proto,'send',old=>function(body){
  const item=requests.get(this);
  if(item?.start)throw new DOMException('Request already sent','InvalidStateError');
  if(!item||this.readyState!==1||!eligible(item.url,body))return old.call(this,body);
  item.overflow=()=>{
   queueMicrotask(()=>{
    if(item.cancelled||requests.get(this)!==item)return;
    requests.delete(this);this.abort();
    this.dispatchEvent(new ProgressEvent('abort'));this.dispatchEvent(new ProgressEvent('loadend'))
   })
  };
  item.start=()=>{
   if(this.readyState!==1||requests.get(this)!==item)return;
   this.addEventListener('loadend',()=>{if(!item.cancelled)result(this.status)},{once:true});
   old.call(this,body)
  };
  enqueue(item)
 });
 patch(window,'fetch',old=>function(arg,init){
  if(arg instanceof Request||String(init?.method).toUpperCase()!=='POST'||!eligible(tag(arg),init.body))return old.call(this,arg,init);
  const target=tag(arg),options={...init,headers:new Headers(init.headers)},signal=options.signal;
  // Share identical, queued, signal-free fetch reads within one document only.
  // Stop sharing on dispatch so a later read cannot reuse a pre-write response.
  const key=!signal&&Object.keys(init).every(k=>['body','headers','method','credentials','cache'].includes(k))?
   JSON.stringify([target,options.body,[...options.headers],options.credentials,options.cache]):null;
  if(key&&pending.has(key))return pending.get(key).then(response=>response.clone());
  let queued=true;
  const promise=new Promise((resolve,reject)=>{
   const item={overflow:()=>{queued=false;signal?.removeEventListener('abort',cancel);reject(new DOMException('Read queue full','AbortError'))},start:()=>{
    queued=false;if(key)pending.delete(key);
    signal?.removeEventListener('abort',cancel);
    old.call(this,target,options).then(r=>{result(r.status);resolve(r)},e=>{if(!signal?.aborted)result(0);reject(e)})
   }};
   function cancel(){item.cancelled=true;reject(signal.reason||new DOMException('Aborted','AbortError'))}
   if(signal?.aborted){cancel();return}
   signal?.addEventListener('abort',cancel,{once:true});
   enqueue(item)
  });
  if(key&&queued){
   pending.set(key,promise);
   // Allow queued followers to clone before the first caller consumes the body.
   return promise.then(response=>response)
  }
  return promise
 })
}
if(device==='nas')dsmReadQueue();
for(const type of ['WebSocket','EventSource','Worker','SharedWorker']){
 if(window[type])window[type]=new Proxy(window[type],{construct(fn,args,t){args[0]=tag(args[0]);return Reflect.construct(fn,args,t)}})
}
for(const method of ['pushState','replaceState'])patch(History.prototype,method,old=>function(a,b,u){return old.call(this,a,b,u==null?u:tag(u))});
const attrs={SCRIPT:'src',LINK:'href',IMG:'src',A:'href',IFRAME:'src',AUDIO:'src',VIDEO:'src',SOURCE:'src',FORM:'action',TRACK:'src'};
for(const [name,key] of Object.entries(attrs)){
 const proto=Object.getPrototypeOf(document.createElement(name));
 wrapSetter(proto,key,tag)
}
function wrapSetter(proto,key,convert){
 const desc=Object.getOwnPropertyDescriptor(proto,key);
 if(desc?.configurable&&desc.set)Object.defineProperty(proto,key,{...desc,set(v){desc.set.call(this,convert(v,this))}})
}
// Sandboxed Markdown frames have an opaque origin and cannot use the
// login cookie. Fetch the one known CSS file in the parent. Pass only
// CSS bytes to the frame, never credentials, routing data or script access.
let previewSheet;
function preview(value,frame){
 if(typeof value!=='string'||!value.includes('github-markdown-css.css'))return value;
 const link=/(<link\b[^>]*?\shref\s*=\s*)(["'])(?:\.?\/)?style\/github-markdown-css\.css\2/gi;
 const pending=value.replace(link,'$1$2data:text/css,$2');
 if(pending===value)return value;
 previewSheet??=fetch('/style/github-markdown-css.css',{redirect:'error'}).then(async r=>{
  if(!r.ok||!/^text\/css(?:;|$)/i.test(r.headers.get('content-type')||''))return '';
  const bytes=new Uint8Array(await r.arrayBuffer());
  if(!bytes.length||bytes.length>131072)return '';
  let text='';for(let i=0;i<bytes.length;i+=8192)text+=String.fromCharCode(...bytes.subarray(i,i+8192));
  return 'data:text/css;base64,'+btoa(text)
 }).catch(()=>'');
 previewSheet.then(uri=>{
  if(!uri||frame.getAttribute('srcdoc')!==pending)return;
  nativeSet.call(frame,'srcdoc',value.replace(link,(_,head,q)=>head+q+uri+q))
 });
 return pending;
}
if(device==='peerbanhelper')wrapSetter(HTMLIFrameElement.prototype,'srcdoc',preview);
const nativeSet=Element.prototype.setAttribute;
patch(Element.prototype,'setAttribute',old=>function(k,v){
 const key=String(k).toLowerCase();
 if(attrs[this.tagName]===key)v=tag(v);
 else if(device==='peerbanhelper'&&this.tagName==='IFRAME'&&key==='srcdoc')v=preview(v,this);
 return old.call(this,k,v)
});
document.addEventListener('click',ev=>{
 const a=ev.target.closest?.('a[href]');if(a&&a.getAttribute('href')?.[0]!=='#')nativeSet.call(a,'href',tag(a.href))
},true);
// Device applications may also share login state over these APIs.
if(window.BroadcastChannel)window.BroadcastChannel=new Proxy(window.BroadcastChannel,{
 construct(fn,args,t){args[0]=namespace+args[0];return Reflect.construct(fn,args,t)}
});
if(window.IDBFactory){
 for(const key of ['open','deleteDatabase'])patch(IDBFactory.prototype,key,old=>function(name,...args){
  return old.call(this,namespace+name,...args)
 })
}
window.addEventListener('storage',e=>{
 if(!e.key?.startsWith(namespace))e.stopImmediatePropagation()
},true);
function formRoute(f){
 const u=new URL(tag(f.action||location.href));if(u.origin!==location.origin)return;
 f.action=u.href;
 if(f.method.toLowerCase()==='get'&&!f.querySelector('input[name=hh]')){
  const h=document.createElement('input');h.type='hidden';h.name='hh';h.value=id;f.append(h)
 }
}
document.addEventListener('submit',e=>formRoute(e.target),true);
patch(HTMLFormElement.prototype,'submit',old=>function(){formRoute(this);return old.call(this)});
// Mirror Go's device-specific cookie names only for this document. The browser
// still enforces HttpOnly and cookie path constraints.
const prefix=document.currentScript.dataset.cookie;
const encode=n=>btoa(n).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'');
const decode=n=>atob(n.replace(/-/g,'+').replace(/_/g,'/'));
const cookie=Object.getOwnPropertyDescriptor(Document.prototype,'cookie');
if(cookie?.get&&cookie?.set)Object.defineProperty(document,'cookie',{configurable:true,get(){
 const visible=[];
 for(const part of cookie.get.call(this).split(/;\s*/)){
  const i=part.indexOf('=');if(i<=prefix.length||!part.startsWith(prefix))continue;
  try{visible.push(decode(part.slice(prefix.length,i))+part.slice(i))}catch{}
 }
 return visible.join('; ')
},set(v){
 const s=String(v),i=s.indexOf('=');if(i>0)cookie.set.call(this,prefix+encode(s.slice(0,i).trim())+s.slice(i))
}});
// Reduce ordinary name collisions. JS shims cannot supply origin isolation.
for(const key of ['localStorage','sessionStorage']){
 try{
  const store=window[key],ns=namespace;
  const names=()=>Object.keys(store).filter(k=>k.startsWith(ns)).map(k=>k.slice(ns.length));
  const methods={getItem:k=>store.getItem(ns+k),setItem:(k,v)=>store.setItem(ns+k,v),removeItem:k=>store.removeItem(ns+k),key:i=>names()[i]??null,clear:()=>names().forEach(k=>store.removeItem(ns+k))};
  const view=new Proxy(Object.create(Storage.prototype),{
   get(t,k){if(typeof k==='symbol')return Reflect.get(t,k);if(k==='length')return names().length;if(Object.hasOwn(methods,k))return methods[k];return methods.getItem(k)??Reflect.get(t,k)},
   set(t,k,v){methods.setItem(k,v);return true},deleteProperty(t,k){methods.removeItem(k);return true},
   ownKeys:names,has:(t,k)=>Reflect.has(t,k)||typeof k==='string'&&methods.getItem(k)!==null,
   getOwnPropertyDescriptor(t,k){if(typeof k==='string'&&methods.getItem(k)!==null)return {value:methods.getItem(k),configurable:true,writable:true,enumerable:true}}
  });
  Object.defineProperty(window,key,{configurable:true,get:()=>view})
 }catch{}
}
})();
