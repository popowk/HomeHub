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
