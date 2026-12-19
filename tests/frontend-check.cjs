const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict');
const html=fs.readFileSync('cmd/homehub/index.html','utf8');
const scripts=[...html.matchAll(/<script(?:\s[^>]*)?>([\s\S]*?)<\/script>/gi)];
assert(scripts.length>0,'missing script');
const ids=[...html.matchAll(/\bid="([^"]+)"/g)].map(m=>m[1]);
assert.equal(new Set(ids).size,ids.length,'duplicate DOM IDs');
for(const [i,m] of scripts.entries()){
 new vm.Script(m[1],{filename:'index.html-script-'+i+'.js'});
 for(const a of m[1].matchAll(/\$\('([^']+)'\)/g)){
  assert(ids.includes(a[1]),'unknown DOM ID: '+a[1]);
 }
}
console.log('frontend syntax and static element references passed');

const docScript=scripts[0][1];
const section=docScript.slice(docScript.indexOf('function adaptiveSetupAdvice('),docScript.indexOf('function ensureFrame('));
const ctx={workspaceNeedsTopLevel:()=>false};
vm.runInNewContext(section,ctx);
assert.match(ctx.adaptiveSetupAdvice('secure_cookie_disabled'),/HOMEHUB_LAN_HTTP_ADAPT_SUBNET/);
assert.match(ctx.adaptiveSetupAdvice('secure_cookie_disabled'),/没有公网入口/);
assert.doesNotMatch(ctx.adaptiveSetupAdvice('lan_http_unavailable'),/无需重新下载镜像/);
assert.match(ctx.probeActionAdvice({error:'tls_certificate',tls_problem:'address_mismatch',tls_name_shape:'dns_san_only'}),/HOMEHUB_DEVICE_TLS_NAMES/);
assert.equal(ctx.probeActionAdvice({error:'tls_certificate',tls_problem:'address_mismatch',tls_name_shape:'ip_san_only'}),'');
assert.match(ctx.probeActionAdvice({error:'timeout',error_stage:'tcp_connect',route:{selection:'selected'}}),/不能确认/);
assert.equal(ctx.probeActionAdvice({status:200}),'');
Object.assign(ctx,{URL,localAddress:host=>host==='192.168.2.1'});
const ikuai={id:'ikuai',url:'https://192.168.2.1:443'};
const dnsFailure={error:'tls_certificate',tls_problem:'address_mismatch',tls_name_shape:'dns_san_only'};
assert.equal(ctx.offerIKuai(ikuai,dnsFailure),true);
assert.match(ctx.probeActionAdvice(dnsFailure,ikuai),/爱快/);
for(const change of [{id:'nas'},{tls_pin:'saved'},{ikuai_tls_target:'configured'},{url:'https://192.168.2.1:8443'},{url:'http://192.168.2.1'},{url:'https://router.test'}]){
 assert.equal(ctx.offerIKuai({...ikuai,...change},dnsFailure),false);
}
assert.equal(ctx.offerIKuai(ikuai,{...dnsFailure,tls_problem:'untrusted_issuer'}),false);
assert.equal(ctx.offerIKuai(ikuai,{status:200}),false);
console.log('adaptive proxy and connection guidance passed');


const routeScript=docScript.slice(docScript.indexOf('function localIPv4('),docScript.indexOf('function directLink('));
const device={id:'router',mode:'auto',url:'http://192.168.2.2/'};
const config={location:{hostname:'hub.test',protocol:'https:',origin:'https://hub.test'},URL,
 lanEntry:false,devicePagesIsolated:false,navSettings:{},sharedProxyDisabled:false,adaptiveProxyStatus:'ready'};
vm.runInNewContext(routeScript,config);
assert.equal(config.address(device),'/p/router/');
const bookmarked={id:'peerban',url:'http://192.168.2.5:9898/dashboard',mode:'adapt'};
assert.equal(config.address(bookmarked),'/p/peerban/dashboard');
assert.equal(config.address({...bookmarked,mode:'auto'}),'/p/peerban/dashboard');
assert.equal(config.address({...bookmarked,url:'https://192.168.2.5/portal/v2/'}),'/p/peerban/portal/v2/');
assert.equal(config.address({...device,mode:'direct'}),'');
assert.equal(config.directAvailable(device),false);
for(const status of ['unknown','secure_cookie_disabled','lan_http_ready','lan_http_unavailable']){
 config.adaptiveProxyStatus=status;
 assert.equal(config.address(device),'');
 assert.equal(config.address({...device,mode:'adapt'}),'');
}
config.location={hostname:'192.168.2.1',protocol:'http:',origin:'http://192.168.2.1:8098'};
config.lanEntry=true;
assert.equal(config.address(device),device.url);
assert.equal(config.address({...device,mode:'direct'}),device.url);
assert.equal(config.address({...device,mode:'adapt'}),device.url);
const sameHost={...device,url:'https://192.168.2.1/'};
assert.equal(config.address(sameHost),sameHost.url);
config.confirm=()=>false;
assert.equal(config.confirmDirect(sameHost),false,'other port requires explicit confirmation');
config.adaptiveProxyStatus='lan_http_ready';
assert.equal(config.address(sameHost),'/p/router/');
assert.equal(config.address({...device,mode:'auto'}),'/p/router/','available proxy wins over LAN direct');
assert.equal(config.address({...device,mode:'adapt'}),'/p/router/');
config.sharedProxyDisabled=true;
assert.equal(config.address(device),device.url);
assert.equal(config.address({...device,mode:'adapt'}),device.url);
for(const url of ['https://public.test/','https://user@192.168.2.2','javascript:alert(1)','http://192.168.2.1:8098/']){
 assert.equal(config.directAvailable({...device,url}),false);
}
config.lanEntry=false;
assert.equal(config.address(device),device.url,'container subnet does not block a user-clicked private link');
assert.equal(config.address({...device,mode:'adapt'}),device.url);
assert.ok(config.proxyBlock({...device,mode:'adapt'}),'direct fallback is not a proxy grant');
assert.equal(config.address({...device,mode:'browser'}),'');
config.location={hostname:'hub.test',protocol:'https:',origin:'https://hub.test'};
assert.equal(config.address(device),'');
console.log('three device routes and public-ingress isolation passed');

assert.ok(!/id="pin(?:Fingerprint|Verified|Apply)"/.test(html),'no manual certificate enrollment controls');
assert.match(html,/button\.hidden=!saved\?\.tls_pin/,'recovery appears for saved certificate settings');
assert.match(html,/previous:saved\.tls_pin\|\|'',remove:true/,'leaf pin recovery can only remove the existing saved pin');

const headerEls = Object.fromEntries(['address','external','directExternal'].map(id=>[id,{
 attrs:{}, setAttribute(k,v){this.attrs[k]=v}, removeAttribute(k){delete this.attrs[k]}
}]));
const headerCtx = {$:id=>headerEls[id], directLink(link,s){link.service=s?.id??''},
 calls:0};
headerCtx.address=s=>{headerCtx.calls++;return s.path};
vm.runInNewContext(docScript.slice(docScript.indexOf('function renderDeviceHeader('),docScript.indexOf('function select(id)')),headerCtx);
assert.match(docScript,/function select\(id\)[\s\S]*?renderDeviceHeader\(s\)/);
const nasalHeader={id:'nas',name:'群晖 NAS',path:'/p/nas/'};
const routerHeader={id:'ikuai',name:'爱快',path:'/p/ikuai/'};
for(const device of [routerHeader,nasalHeader,routerHeader,nasalHeader]){
 const before=headerCtx.calls;
 headerCtx.renderDeviceHeader(device);
 assert.equal(headerCtx.calls-before,1,'label and link are based on one route snapshot');
 assert.equal(headerEls.address.textContent,device.name+' · 代理 · '+device.path);
 assert.equal(headerEls.external.attrs.href,device.path);
 assert.equal(headerEls.external.hidden,false);
 assert.equal(headerEls.directExternal.service,device.id);
}
headerCtx.renderDeviceHeader(undefined);
assert.equal(headerEls.address.textContent,'总览');
assert.equal(headerEls.external.hidden,true);
assert.equal(Object.hasOwn(headerEls.external.attrs,'href'),false,'overview does not keep the previous device target');
assert.equal(headerEls.directExternal.service,'');
const buildFakeEl=()=>({classList:{toggle(){}},children:[]});
for(const id of ['overview','workspace','closeBackground','split','reload','probe','remote','moreMenu','tabs']){
 headerEls[id]=buildFakeEl();
}
const blockedHeader={id:'blocked',name:'不可用设备',path:'/p/blocked/',mode:'adapt'};
Object.assign(headerCtx,{
 services:[routerHeader,nasalHeader,blockedHeader],workspaceNeedsTopLevel:()=>false,frames:new Map(),active:'',secondary:'',
 releaseBackground:false,navSettings:{inline_workspace:false},document:{querySelector:()=>buildFakeEl()},
 canSetupLAN:()=>false,adaptiveLaunchBlock:s=>s===blockedHeader?'网页代理不可用':'',
 directAvailable:()=>false,recordBrowser(){},actualRoute:()=> 'proxy',canFrame:()=>true,
 inlineWorkspace:()=>false,ensureFrame(){},legacyFrame:()=>true,
 showConnection(message){headerCtx.blockMessage=message}
});
vm.runInNewContext(docScript.slice(docScript.indexOf('function select(id)'),docScript.indexOf('function serviceIcon(')),headerCtx);
headerCtx.select('ikuai');
assert.equal(headerEls.external.attrs.href,'/p/ikuai/');
headerCtx.select('nas');
assert.equal(headerEls.address.textContent,'群晖 NAS · 代理 · /p/nas/');
assert.equal(headerEls.external.attrs.href,'/p/nas/');
headerCtx.select('blocked');
assert.equal(headerCtx.blockMessage,'网页代理不可用');
assert.equal(headerCtx.active,'nas','blocked selection does not replace the current device');
assert.equal(headerEls.external.attrs.href,'/p/nas/');
for(const value of ['', 'no-such-device']){
 headerCtx.select(value);
 assert.equal(headerCtx.active,'');
 assert.equal(headerEls.external.hidden,true);
 assert.equal(Object.hasOwn(headerEls.external.attrs,'href'),false);
 headerCtx.select('ikuai');
 assert.equal(headerEls.external.attrs.href,'/p/ikuai/');
}
console.log('device header selection and stale href clearing passed');

const legacyQbit = {id:'qbit', mode:'auto', url:'http://192.168.2.5:8095/'};
const otherLegacy = {id:'nas', mode:'auto', url:'http://192.168.2.5:5000/'};
config.navSettings={top_level_workspaces:['qbit'],workspaces:['qbit','nas'],inline_workspace:true,origin_ready:true};
config.adaptiveProxyStatus='ready';
config.sharedProxyDisabled=false;
config.devicePagesIsolated=false;
Object.assign(ctx, {navSettings:config.navSettings, workspaceNeedsTopLevel:config.workspaceNeedsTopLevel, actualRoute:config.actualRoute});
assert.equal(config.address(legacyQbit),'/p/qbit/');
assert.equal(ctx.inlineWorkspace(legacyQbit),false,'qBit will use an authenticated top-level document, not another iframe');
assert.equal(ctx.inlineWorkspace(otherLegacy),true,'NAS layout retains its own iframe');
config.devicePagesIsolated=true;
assert.equal(config.actualRoute(legacyQbit),'blocked','no unsafe public direct fallback under isolation');
assert.match(config.proxyBlock(legacyQbit),/不支持当前隔离网页/);
assert.equal(config.actualRoute(otherLegacy),'proxy');
config.location={hostname:'192.168.2.3',protocol:'http:',origin:'http://192.168.2.3:8098'};
config.lanEntry=true;
config.adaptiveProxyStatus='lan_http_ready';
assert.equal(config.actualRoute(legacyQbit),'direct','LAN may use the preexisting explicit original-address link');
assert.equal(config.address(legacyQbit),legacyQbit.url);
assert.equal(config.actualRoute(otherLegacy),'proxy');
console.log('qBittorrent top-level compatibility and isolated fallback passed');
