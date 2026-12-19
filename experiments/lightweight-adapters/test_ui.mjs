/* Optional UI wiring smoke test. Node built-ins, no browser, no external packages.
   python3 verify.py starts both synthetic devices and passes an ephemeral URL/key. */
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {runInNewContext} from "node:vm";
const {origin,key}=JSON.parse(readFileSync(0,"utf8"));
const html=await (await fetch(origin+"/")).text();
const names=[...html.matchAll(/ id="(\w+)"/g)].map(x=>x[1]);
class Element{
  constructor(){this.children=[];this.textContent="";this.value=""}
  append(x){this.children.push(x)}
  setAttribute(k,v){this[k]=v}
  replaceChildren(){this.children=[]}
}
const elements=Object.fromEntries(names.map(x=>[x,new Element()]));
const form=new Element(),calls=[],doc={getElementById:id=>elements[id],querySelector:s=>s==="form"?form:null,createElement:()=>new Element()};
let hh="";
const client=async(path,opts)=>{assert.equal(path,"/");const post=JSON.parse(opts.body);calls.push(post.op);const res=await fetch(origin+path,{...opts,headers:{...opts.headers,Origin:origin,...hh?{Cookie:hh}:{}}});const set=res.headers.get("set-cookie");if(set)hh=set.split(";")[0];return res};
const body=html.match(/<script nonce="[^"]+">([\s\S]*?)<\/script>/)[1];
runInNewContext(body,{document:doc,fetch:client,Date,console});
elements.key.value=key;
await form.onsubmit({preventDefault(){}});
assert.equal(elements.panel.hidden,false);
await elements.qbit.onclick();assert.match(elements.rows.children[0].textContent,/42%/);
await elements.jellyfin.onclick();assert.match(elements.rows.children[0].textContent,/客厅媒体库/);
const wait=async(fn)=>{const end=Date.now()+2500;while(!fn()){if(Date.now()>end)throw Error("UI refresh timeout");await new Promise(r=>setTimeout(r,5))}};
elements.status.textContent="pending";elements.refresh.onclick();await wait(()=>elements.status.textContent.startsWith("已更新"));
await elements.logout.onclick();assert.equal(elements.panel.hidden,true);assert.match(elements.status.textContent,/已退出/);
assert.deepEqual(calls,["login","open","read","open","read","read","logout"]);
console.log("Node UI wiring: / login -> qBittorrent -> Jellyfin -> refresh -> logout passed; DOM stub, HTTP+TLS real.");
