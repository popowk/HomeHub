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
const ctx={};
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
 lanEntry:false,sharedProxyDisabled:false,adaptiveProxyStatus:'ready'};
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

const batchContext={URL,TextEncoder,localAddress:config.localAddress};
const batchCode=docScript.slice(docScript.indexOf('function batchServiceURL('),docScript.indexOf('function editRows('));
vm.runInNewContext(batchCode,batchContext);
const own='https://10.1.2.3:8098', prior=[
 {id:'service-1',name:' Existing dashboard ',url:'http://10.1.2.4:8080',mode:'adapt',top_nav:'on',group:' Keep '},
 {id:'keep',name:'Pinned device',url:'https://10.1.2.5',mode:'direct',tls_pin:'existing_pin',tls_pin_target:'existing_binding'},
];
const before=JSON.stringify(prior);
const planned=batchContext.planServiceAppend('Duplicate http://10.1.2.4:8080/\r\nMedia Dashboard http://10.1.2.4:8080/dashboard\r\nhttps://[fd80::1234]:9443/\r\nsame https://[fd80:0:0:0:0:0:0:1234]:9443/\r\n',prior,own);
assert.equal(planned.duplicates,2);
assert.equal(JSON.stringify(prior),before,'does not mutate or drop existing settings');
assert.deepEqual(JSON.parse(JSON.stringify(planned.entries)),[
 {id:'service-2',name:'Media Dashboard',url:'http://10.1.2.4:8080/dashboard',mode:'direct'},
 {id:'service-3',name:'[fd80::1234]:9443',url:'https://[fd80::1234]:9443/',mode:'direct'},
]);
for(const invalid of ['https://example.test/','http://203.0.113.4','http://127.0.0.1:8000','http://0x0a010204','http://10.1.02.4','http://10.1.2.4:0','http://10.1.2.4:08080','http://10.1.2.4:65536','http://@10.1.2.4:8080','http://user:secret@10.1.2.4','http://10.1.2.4/path?','http://10.1.2.4/#','http://10.1.2.4\\@203.0.113.4','https://[fe80::1]/',own+'/','javascript:alert(1)']){
 assert.throws(()=>batchContext.planServiceAppend('Good http://10.1.2.4:8090\n'+invalid,prior,own),/第 2 行/);
 assert.equal(JSON.stringify(prior),before,'bad batch does not mutate draft');
}
assert.throws(()=>batchContext.planServiceAppend('长'.repeat(41)+' http://10.1.2.4:8090',prior,own),/名称/);
assert.throws(()=>batchContext.planServiceAppend('http://10.1.2.4:8090',Array.from({length:64},(_,i)=>({...prior[0],id:'keep-'+i})),own),/64/);
assert.match(html,/id="batchServices"/);
assert.match(docScript,/'X-HomeHub-Services-Revision':draftRevision/);
console.log('safe append planning, URL validation and draft preservation passed');


async function checkBatchEditorIntegration(){
 const fields=new Map();
 const make=id=>({id,value:'',textContent:'',disabled:false,showModal(){this.open=true},close(){this.open=false}});
 const $=id=>{if(!fields.has(id))fields.set(id,make(id));return fields.get(id)};
 const requests=[];
 const ui={$,URL,TextEncoder,localAddress:config.localAddress,location:{origin:own},services:prior,draft:[],draftBase:new Map(),
  servicesRevision:'a'.repeat(64),draftRevision:'',confirm:()=>true,navMode:s=>s.mode==='auto'||s.mode==='adapt',
  editRows(){},load:async()=>{ui.servicesRevision='b'.repeat(64)},
  fetch:async(path,options)=>{requests.push({path,options});return {ok:false,status:412,text:async()=>'服务清单冲突，未保存'}},
 };
 const handlers=docScript.slice(docScript.indexOf("$('settings').onclick="),docScript.indexOf("$('split').onclick="));
 vm.runInNewContext(batchCode+handlers,ui);
 $('settings').onclick();
 assert.doesNotMatch($('config').value,/existing_pin|existing_binding/,'JSON preview omits trust metadata');
 $('batchServices').value='Media http://10.1.2.20:8123';
 $('appendServices').onclick();
 assert.equal(requests.length,0,'append only changes the draft, with no request');
 assert.equal(ui.draft.length,3);
 await $('save').onclick();
 assert.equal(requests.length,1);
 assert.equal(requests[0].path,'/api/config');
 assert.equal(requests[0].options.headers['X-HomeHub-Services-Revision'],'a'.repeat(64));
 const first=JSON.parse(requests[0].options.body)[0];
 assert.equal(first.top_nav,'on','preserves earlier choices');
 assert.equal(first.name,' Existing dashboard ','preexisting name stays byte-identical');
 assert.equal(first.group,' Keep ','preexisting group stays byte-identical');
 assert.doesNotMatch(requests[0].options.body,/existing_pin|existing_binding/,'does not serialize trust fields in the editor');
 assert.match($('message').textContent,/未保存.*只重新追加.*不要载入旧整份 JSON/);
 assert.equal(ui.draft.length,3,'keeps the draft after conflict');
 assert.equal($('editor').open,true,'conflict does not close editor');
 assert.equal(ui.servicesRevision,'b'.repeat(64),'refreshes the base for a later edit');
 assert.equal(ui.draftRevision,'a'.repeat(64),'does not silently rebase and retry with stale changes');
 console.log('editor drafts, conditional save and conflict recovery passed');
}
checkBatchEditorIntegration().catch(e=>{console.error(e);process.exitCode=1});

