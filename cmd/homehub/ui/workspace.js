const $=s=>document.getElementById(s);let services=[],active='',frames=new Map(),statusMap=new Map(),lanEntry=false,loopbackLANSetup=false,lanManaged=false,secondary='',releaseBackground=false,sharedProxyDisabled=false,adaptiveProxyStatus='unknown',deviceMetricsMap={};
let nativePanel=null;
/*native-panel*/
function localIPv4(host){const p=host.split('.');if(p.length!==4||p.some(x=>!/^\d{1,3}$/.test(x)||Number(x)>255))return false;const [a,b]=p.map(Number);return a===10||(a===172&&b>=16&&b<=31)||(a===192&&b===168)}
function localAddress(host){return localIPv4(host)||/^\[(?:fc|fd)[0-9a-f]{2}:/i.test(host)}
const accessModes=[['auto','自动'],['direct','局域网'],['adapt','代理']];
function editorMode(mode){return ['strip','prefix','browser'].includes(mode)?'adapt':mode}
function modeName(mode){return accessModes.find(([id])=>id===editorMode(mode))?.[1]||'未知'}
function legacyFrame(s){return ['strip','prefix','browser'].includes(s.mode)}
function directAvailable(s){
 // This only adds a user-clicked browser navigation, never a proxy grant.
 if(!s||s.mode==='browser'||!(localAddress(location.hostname)||(lanEntry&&location.hostname==='127.0.0.1')))return false;
 try{
  const u=new URL(s.url);
  return localAddress(u.hostname)&&['http:','https:'].includes(u.protocol)&&!u.username&&!u.password&&u.origin!==location.origin;
 }catch{return false}
}
function sharedHost(s){return new URL(s.url).hostname===location.hostname}
function confirmDirect(s){
 return directAvailable(s)&&(!sharedHost(s)||confirm('设备和 HomeHub 使用同一主机，不同端口也可能共享登录 Cookie。建议使用代理。确认信任此设备并直连？'))
}
function proxyBlock(s){
 if(sharedProxyDisabled)return '共享代理已被管理员关闭。';
 if(legacyFrame(s)&&lanEntry&&s.mode!=='browser')return '';
 if(adaptiveProxyStatus==='ready'&&location.protocol==='https:')return '';
 if(adaptiveProxyStatus==='lan_http_ready'&&location.protocol==='http:'&&lanEntry&&s.mode!=='browser')return '';
 if(adaptiveProxyStatus==='lan_http_unavailable')return '请从授权网段直接打开配置的局域网地址。';
 if(adaptiveProxyStatus==='secure_cookie_disabled')return '在局域网内，请用 HomeHub 的内网 IP 打开此页后再试。';
 return '无法确认代理入口，请核对 HTTPS 地址和端口。';
}
function localAssistant(s){
 return !s?.route&&lanEntry&&s?.mode==='auto'&&[s.name,s.id].some(v=>/^home[ _-]?assistant$/i.test(v?.trim()))&&directAvailable(s)&&!sharedHost(s)
}
// This preference changes only the browser's choice on a verified private entry.
// No LAN discovery, forwarded-header trust, credential transfer or server grant.
function preferDirect(s){
 return s?.prefer_lan===true&&lanEntry&&['adapt','auto'].includes(s.mode)&&directAvailable(s)&&
  !sharedHost(s)&&(!s.prefill||s.disable_prefill)&&!s.tls_pin&&!s.ikuai_tls_target
}
function canSetupLAN(s){
 if(lanManaged||localAssistant(s)||preferDirect(s))return false;
 return navMode(s)&&!sharedProxyDisabled&&['secure_cookie_disabled','lan_http_unavailable'].includes(adaptiveProxyStatus)&&location.protocol==='http:'&&(localIPv4(location.hostname)||(location.hostname==='127.0.0.1'&&loopbackLANSetup));
}
function lanSetupButtonLabel(){
 return adaptiveProxyStatus==='lan_http_unavailable'||location.hostname==='127.0.0.1'?'检查页内代理':'启用页内代理';
}
function actualRoute(s){
 if(s.mode==='direct'||localAssistant(s)||preferDirect(s))return directAvailable(s)?'direct':'blocked';
 // Prefer the in-tab proxy; direct access remains an explicitly labeled fallback.
 if(!proxyBlock(s))return 'proxy';
 if(s.prefer_lan)return 'blocked';
 return directAvailable(s)?'direct':'blocked';
}
function address(s){
 const route=actualRoute(s);
 if(route==='direct')return s.url;
 if(route!=='proxy')return '';
 // Device settings already validated the bookmark; it only selects the first
 // document. The proxy origin and all resource paths remain unchanged.
 if(s.route)return new URL(s.url).pathname+'?hh='+s.route;
 const base='/p/'+s.id;
 if(s.mode==='auto'||s.mode==='adapt'){
  try{return base+(new URL(s.url).pathname||'/')}catch{return ''}
 }
 return base+'/';
}
function adaptiveLaunchBlock(s){
 if(!s?.id||actualRoute(s)!=='blocked')return '';
 if(s.mode==='direct')return '此设备仅限局域网。要从外网访问，请在设备管理中选择「自动」或「代理」。';
 return proxyBlock(s);
}
function directLink(link,s){
 link.hidden=!directAvailable(s);
 link.removeAttribute('href');link.onclick=null;
 if(link.hidden)return;
 if(sharedHost(s)){
  // No href to bypass confirmation via middle-click or the context menu.
  link.setAttribute('role','button');link.tabIndex=0;
  link.onclick=()=>{if(confirmDirect(s))window.open(s.url,'_blank','noopener,noreferrer')};
  link.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();link.click()}};
 }else{
  link.removeAttribute('role');link.removeAttribute('tabindex');link.onkeydown=null;link.href=s.url;
 }
}
function adaptiveSetupAdvice(status){
 if(status==='secure_cookie_disabled')return '仅在没有公网入口的可信局域网：可在「设置 → 账户与安全」查看可用的代理选项，核对当前入口与网段。若已由 HOMEHUB_LAN_HTTP_ADAPT_SUBNET 管理，沿用该设置。公网请使用 HTTPS。';
 if(status==='lan_http_unavailable')return '核对浏览器是否直接访问配置的内网地址，以及客户端和入口是否在获准网段。不要把公网反代加入白名单。';
 if(status==='lan_http_ready')return 'HTTP 不加密密码和会话。只允许在没有公网入口的可信局域网使用。';
 return '请使用已配置的 HTTPS 入口，并核对反向代理转发的主机和端口。';
}
function offerIKuai(s,d){
 if(s?.id!=='ikuai'||s.tls_pin||s.ikuai_tls_target||d?.error!=='tls_certificate'||d.tls_problem!=='address_mismatch'||d.tls_name_shape!=='dns_san_only')return false;
 try{
  const u=new URL(s.url);
  return u.protocol==='https:'&&!u.port&&localAddress(u.hostname)&&u.pathname==='/'&&!u.search&&!u.hash&&!u.username&&!u.password
 }catch{return false}
}
function probeActionAdvice(d,s){
 if(offerIKuai(s,d))return '爱快证书不含内网 IP。可改按爱快域名验证，仍连接原地址。';
 if(d.error==='tls_certificate'&&d.tls_problem==='pin_mismatch')return '设备证书与固定指纹不一致，已拒绝连接。请确认是否换证，换证后应使用能正常验证的新证书；不要直接信任当前返回值。';
 if(d.error==='tls_certificate'&&d.tls_problem==='address_mismatch'&&d.tls_name_shape==='dns_san_only')return '证书只有 DNS 名称。可改用与证书匹配的设备域名，或更换含设备 IP 的证书。也可在 HOMEHUB_DEVICE_TLS_NAMES 为该设备配置匹配的 DNS 名称。必要时同时导入该设备的专用 CA；不要关闭证书校验。';
 if(d.error==='timeout'&&d.error_stage==='tcp_connect'&&d.route?.selection==='selected')return '容器已选到出口，但 TCP 未连通。如果同一浏览器能直连，请先比对爱快宿主与 HomeHub 容器的访问结果，核对容器网络及设备防火墙；当前结果不能确认具体拦截点。';
 return '';
}
function inlineWorkspace(s){
 if(s?.route)return actualRoute(s)==='proxy';
 return !!s&&navSettings.inline_workspace===true&&navSettings.origin_ready===true&&
  ['auto','adapt'].includes(s.mode)&&navSettings.workspaces?.includes(s.id)&&actualRoute(s)==='proxy';
}
function canFrame(s){return !nativePanel&&!!s&&(legacyFrame(s)||inlineWorkspace(s))&&actualRoute(s)==='proxy'}
function discardFrame(id,frame){frame.remove();frames.delete(id)}
function discardExcept(id){for(const [k,f] of frames){if(k!==id)discardFrame(k,f)}}
function ensureFrame(s){
 if(!canFrame(s)||frames.has(s.id))return;
 const f=document.createElement('iframe');f.title=s.name;f.referrerPolicy='same-origin';
 captureFrame(f,s.id,'proxy');f.src=address(s);$('workspace').append(f);frames.set(s.id,f);
 document.dispatchEvent(new CustomEvent('deviceframe',{detail:{id:s.id,frame:f}}))
}

function adminNode(tag,text,cls){
 const el=document.createElement(tag);el.textContent=text;if(cls)el.className=cls;return el
}
function adminAction(text,fn,cls){
 const el=adminNode('button',text,cls);el.type='button';el.onclick=fn;return el
}
