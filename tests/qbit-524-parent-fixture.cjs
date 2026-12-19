// Optional source replay; obtains no device state and does not launch a browser:
// node tests/qbit-524-parent-fixture.cjs /path/to/official-5.2.4/src/webui/www/private
const fs=require('node:fs'), path=require('node:path'), vm=require('node:vm'), assert=require('node:assert/strict');
if(!process.argv[2]) throw new Error('Pass the private WebUI source folder from official release-5.2.4.');
const read=p=>fs.readFileSync(path.join(process.argv[2],p),'utf8');
const index=read('index.html');
assert.ok(index.indexOf('scripts/client-data.js')>=0);
assert.ok(index.indexOf('scripts/client-data.js')<index.indexOf('scripts/color-scheme.js'));
assert.ok(index.indexOf('scripts/color-scheme.js')<index.indexOf('scripts/client.js'));
const colorScheme=read('scripts/color-scheme.js');
const mocha=read('scripts/lib/mocha-0.9.6.js');
const geometry=[...mocha.matchAll(/parent\.getCoordinates\(\)\.height/g)];
assert.equal(geometry.length,2);
const initializeStyle=read('scripts/client.js').match(/window\.qBittorrent\.ColorScheme\.update\(\);/);
assert.ok(initializeStyle);
const handler=(selfParent,opaque=false)=>{
 let dark=null;
 const window={qBittorrent:{ClientData:{get:()=> 'dark'}}, getCoordinates:()=>({height:441}),
  matchMedia:()=>({matches:false,addEventListener(){}})};
 window.parent=selfParent?window:opaque?new Proxy({},{get(){const e=new Error('opaque iframe boundary');e.name='SecurityError';throw e;}}):{};
 const context={window,parent:window.parent,document:{documentElement:{classList:{toggle(_,value){dark=value;}}}}};
 return {context,getDark:()=>dark};
};
const test=(selfParent,opaque)=>{
 const {context,getDark}=handler(selfParent,opaque);
 if(selfParent){
  vm.runInNewContext(colorScheme,context);
  vm.runInNewContext(initializeStyle[0],context);
  assert.equal(getDark(),true);
  for(const g of geometry) assert.equal(vm.runInNewContext(g[0],context),441);
 }else{
  assert.throws(()=>vm.runInNewContext(colorScheme,context),opaque?{name:'SecurityError'}:/ClientData/);
  assert.throws(()=>vm.runInNewContext(initializeStyle[0],context),/update/);
  for(const g of geometry) assert.throws(()=>vm.runInNewContext(g[0],context),opaque?{name:'SecurityError'}:/getCoordinates/);
 }
};
test(false,false);
test(false,true);
test(true,false);
console.log('Upstream 5.2.4 exact source: nested foreign parent reproduces ClientData, getCoordinates and update; top-level self-parent passes; opaque sandbox must remain isolated.');
