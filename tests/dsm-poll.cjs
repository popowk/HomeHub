// Exercise the actual bridge hooks with deterministic time and no network.
const assert=require('node:assert/strict'),vm=require('node:vm');
const src=require('node:fs').readFileSync(__dirname+'/../cmd/homehub/query_workspace.js','utf8');
const endpoint='/webapi/entry.cgi',baseURI='https://hub.test/';
const read='api=SYNO.Core.Package&method=list';
let now=0,timer;
const calls=[];
class XHR extends EventTarget{
 open(m,url,async){this.readyState=1;this.url=url}
 send(body){calls.push({at:now,body});this.readyState=4;this.status=200;this.dispatchEvent(new Event('loadend'))}
 abort(){this.readyState=0}
}
const document=Object.assign(new EventTarget(),{baseURI,hidden:false});
const window={fetch:async(u,o)=>{calls.push({at:now,body:o.body});return new Response('ok')}};
const ctx={window,document,URL,URLSearchParams,Headers,Request,DOMException,XMLHttpRequest:XHR,device:'nas',
 performance:{now:()=>now},setTimeout(fn,ms){timer={fn,ms}},clearTimeout(){timer=null},
 patch(p,k,wrap){p[k]=wrap(p[k])},tag:url=>url,routed:url=>new URL(url,baseURI).origin==='https://hub.test'};
vm.runInNewContext(src.slice(src.indexOf('function dsmReadQueue()'),src.indexOf("for(const type of ['WebSocket'")),ctx);
function post(body=read,url=endpoint,async=true){
 const x=new XHR();x.open('POST',url,async);x.send(body);return x
}
function tick(){const {ms,fn}=timer;now+=ms;fn()}
for(let i=0;i<4;i++)post();
assert.equal(calls.length,3);
const cancelled=post();cancelled.abort();
const reused=post();reused.open('POST',endpoint);reused.send('api=SYNO.Core.Package&method=install');
post('api=SYNO.API.Auth&method=login');post(read+'&method=delete');post(read+'&compound=1');
post(read,'https://other.test/webapi/entry.cgi');post(read,endpoint,false);post(new FormData());
assert.equal(calls.length,10);
tick();assert.equal(calls.length,11);assert.equal(now,750);assert.equal(timer,null);
document.hidden=true;
const first=window.fetch(endpoint,{method:'POST',body:read});
const second=window.fetch(endpoint,{method:'POST',body:read});
const ctrl=new AbortController();
window.fetch(endpoint,{method:'POST',body:read,signal:ctrl.signal}).then(()=>assert.fail(),e=>assert.equal(e.name,'AbortError'));
ctrl.abort();
tick();assert.equal(now,3250);assert.equal(calls.length,12);assert.equal(timer,null);
console.log('DSM read pacing, hidden tabs, cancellation and mutation exclusions passed');

Promise.all([first.then(r=>r.text()),second.then(r=>r.text())]).then(values=>assert.deepEqual(values,['ok','ok']));
for(let i=0;i<24;i++)post(read+'&id='+i);
const full=window.fetch(endpoint,{method:'POST',body:read+'&id=too-many'});
full.then(()=>assert.fail('queue overflow'),e=>assert.equal(e.name,'AbortError'));
post('api=SYNO.Core.Package&method=install');
assert.equal(calls.length,13);
