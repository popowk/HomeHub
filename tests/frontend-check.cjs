const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict');
const html=fs.readFileSync('index.html','utf8');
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
console.log('adaptive proxy and connection guidance passed');
