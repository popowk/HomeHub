const fs=require('node:fs'),vm=require('node:vm'),assert=require('node:assert/strict');
const source=name=>fs.readFileSync(__dirname+'/../cmd/homehub/ui/'+name+'.js','utf8');
const q=vm.runInNewContext(source('assist')+'\nassistant');
for(const [name,query] of [['抖音','dy'],['宝塔','bt'],['群晖','qh'],['爱快','ak'],['小红书','xhs']])assert.ok(q.matches(name,query),name);
assert.ok(!q.matches('抖音','xyz'));
for(const [input,answer] of [
 ['(120+30)*0.5','75'],['300000×0.5%','1500'],['-2^2','-4'],['2^3^2','512'],['5/0',''],
 ['1/0^0','1'],['20km 转 m','20000 m'],['1 GiB to MiB','1024 MiB'],['32°F转°C','0 °c'],['5m转kg',''],
 ['北京21:00转尼泊尔','尼泊尔 18:45'],['北京02:00转纽约','纽约 前一天 13:00'],['北京24:00转东京',''],
 ['globalThis.fetch("x")',''],['192.168.2.1',''],['1+',''],['-1',''],['1 2 + 3','']
])assert.equal(q.answer(input,Date.UTC(2026,11,1,4)),answer,input);
const funcs=source('tools').split('const toolsPanel=')[0];
const e=vm.runInNewContext(funcs+'\n({nextCycle,expenseSummary})');
assert.equal(e.nextCycle('2024-01-31',1,new Date(2024,1,1)),'2024-02-29');
assert.equal(e.nextCycle('2024-01-31',1,new Date(2024,2,1)),'2024-03-31');
assert.equal(e.nextCycle('2024-02-29',12,new Date(2025,1,28)),'2025-02-28');
assert.equal(e.nextCycle('',12),'');
assert.deepEqual(JSON.parse(JSON.stringify(e.expenseSummary([{months:1,cents:2500,currency:'CNY'},{months:3,cents:900,currency:'CNY'},{months:12,cents:1234,currency:'USD'}]))),[{currency:'CNY',month:2800,year:33600},{currency:'USD',month:103,year:1234}]);
console.log('Pinyin search, arithmetic, units, zones, subscription cycles and currencies passed');

const sky=vm.runInNewContext(source('sky')+';weatherScene');
for(const [code,day,expected] of [[null,0,''],[0,1,'sun'],[0,0,'night'],[2,1,'cloud'],[3,0,'cloud'],[48,1,'mist'],[56,1,'rain'],[67,0,'rain'],[77,1,'snow'],[82,0,'rain'],[85,0,'snow'],[95,1,'storm']]){
 assert.equal(sky({weather_code:code,is_day:day}),expected);
}
console.log('Weather scenes, rain, snow, night and fog passed');

function mockBody(style){
 return {style:{setProperty:(k,v)=>style[k]=v},classList:{toggle(){},remove(){}},dataset:{},
  prepend(img){this.image=img;img.remove=()=>{if(img===this.image)delete this.image}}}
}
const day='a'.repeat(32),night='b'.repeat(32);
for(const [hour,d,n,opacity,slot] of [[6,day,night,45,'night'],[7,day,night,45,'day'],[18,day,night,45,'day'],[19,day,night,45,'night'],[22,day,'',45,'day'],[10,'',night,45,'night'],[10,day,night,0,''],[10,'invalid','',35,''],[10,'','',50,'']]){
 const links=[],style={},look={day:d,night:n,opacity};
 const document={currentScript:{dataset:look},head:{append:x=>links.push(x)},createElement:()=>({}),addEventListener(){}};
 class Clock extends Date{constructor(...p){super(...(p.length?p:[2026,11,26,hour]))}}
 const b=vm.runInNewContext(source('appearance')+';backdrop',{Date:Clock,document,clearTimeout(){},setTimeout(){}});
 assert.equal(links.length,slot?1:0);
 document.body=mockBody(style);
 b.refresh();
 if(slot){
  const href='/site-wallpaper?slot='+slot+'&v='+look[slot];
  assert.equal(links[0].href,href);assert.equal(links[0].as,'image');assert.equal(links[0].fetchPriority,'high');
  assert.equal(document.body.image.src,href);
 }else assert.equal(document.body.image,undefined);
 b.apply({look:{opacity:0}});assert.equal(document.body.image,undefined);
}
console.log('Single early wallpaper preload, local clock boundaries, opacity and removal passed');

{
 const images=[],style={},look={day,night,opacity:45};
 let hour=18,pixels;
 class Clock extends Date{constructor(...p){super(...(p.length?p:[2026,11,26,hour]))}}
 const ctx={drawImage(){},getImageData(){return {data:pixels}}};
 const document={currentScript:{dataset:look},head:{append(){}},addEventListener(){},
  createElement(tag){
   if(tag==='canvas')return {getContext:()=>ctx};
   const el={};if(tag==='img')images.push(el);return el
  }};
 const b=vm.runInNewContext(source('appearance')+';backdrop',{Date:Clock,document,clearTimeout(){},setTimeout(){}});
 assert.equal(images.length,0,'head only preloads');
 document.body=mockBody(style);
 b.refresh();b.refresh();
 assert.equal(images.length,1);
 assert.equal(images[0].src,'/site-wallpaper?slot=day&v='+day);
 hour=19;b.refresh();
 assert.equal(images[1].src,'/site-wallpaper?slot=night&v='+night);
 pixels=[10,40,120,255,20,44,126,255,255,255,255,255];
 images[1].onload();
 assert.equal(style['--wall-color'],'rgb(15,42,123)');
 assert.ok(Math.abs(+style['--wall-light']-.444)<.01);
 pixels=[255,255,255,255];images[0].onload();
 assert.equal(style['--wall-color'],'rgb(15,42,123)','late day image must not retint night');
 hour=7;b.refresh();images[2].onload();
 assert.equal(+style['--wall-light'],1);
 b.apply({nightKey:night,look});assert.equal(style['--wall-color'],'');
 ctx.getImageData=()=>{throw Error('blocked')};
 images[3].onload();assert.equal(style['--wall-color'],'');
 b.apply({dayKey:day,look});b.apply({dayKey:day,look:{opacity:0}});
 ctx.getImageData=()=>({data:pixels});images[4].onload();
 assert.equal(images.length,5);
 b.apply({dayKey:day,look});images[5].onerror();
 assert.equal(document.body.image,undefined);b.refresh();assert.equal(images.length,7);
 assert.equal(style['--wall-color'],'');assert.equal(style['--wall-light'],'');
}
console.log('Dominant tint, luminance, stale loads, restricted canvas and hidden wallpaper passed');

{
 const entries=new Map(),sessionStorage={getItem:k=>entries.get(k)||null,setItem:(k,v)=>entries.set(k,v)};
 let reads=0;
 function paint(key){
  const style={},document={body:mockBody(style),currentScript:{dataset:{day:key,opacity:45}},addEventListener(){},
   createElement(tag){
    if(tag==='canvas')return {getContext:()=>({drawImage(){},getImageData(){reads++;return {data:[30,90,120,255]}}})};
    return {}
   }};
  vm.runInNewContext(source('appearance'),{document,sessionStorage,clearTimeout(){},setTimeout(){}});
  return {style,img:document.body.image}
 }
 const first=paint(day);
 first.img.onload();
 const repeat=paint(day);
 assert.equal(repeat.style['--wall-color'],'rgb(30,90,120)');
 repeat.img.onload?.();
 assert.equal(reads,1);
 repeat.img.onerror();
 assert.equal(repeat.style['--wall-color'],'');
 const changed=paint(night);
 assert.equal(changed.style['--wall-color'],'');
 changed.img.onload();
 entries.set('homehub.tint.day',JSON.stringify([night,800,1,2,.4]));
 const damaged=paint(night);
 assert.equal(damaged.style['--wall-color'],'');
 damaged.img.onload();
 assert.equal(reads,3);
 assert.equal(entries.size,1)
}
console.log('Wallpaper palette reuse, invalidation and invalid storage passed');
