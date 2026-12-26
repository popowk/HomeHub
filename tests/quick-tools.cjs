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

const day='a'.repeat(32),night='b'.repeat(32);
for(const [hour,d,n,opacity,slot] of [[6,day,night,45,'night'],[7,day,night,45,'day'],[18,day,night,45,'day'],[19,day,night,45,'night'],[22,day,'',45,'day'],[10,'',night,45,'night'],[10,day,night,0,''],[10,'invalid','',35,''],[10,'','',50,'']]){
 const links=[],style={},look={day:d,night:n,opacity};
 const document={currentScript:{dataset:look},head:{append:x=>links.push(x)},createElement:()=>({}),addEventListener(){}};
 class Clock extends Date{constructor(...p){super(...(p.length?p:[2026,11,26,hour]))}}
 const b=vm.runInNewContext(source('appearance')+';backdrop',{Date:Clock,document,clearTimeout(){},setTimeout(){}});
 assert.equal(links.length,slot?1:0);
 document.body={style:{setProperty:(k,v)=>style[k]=v},classList:{toggle(){}},dataset:{}};
 b.refresh();
 if(slot){
  const href='/site-wallpaper?slot='+slot+'&v='+look[slot];
  assert.equal(links[0].href,href);assert.equal(links[0].as,'image');assert.equal(links[0].fetchPriority,'high');
  assert.equal(style['--wall'],'url("'+href+'")');
 }else assert.equal(style['--wall'],'none');
 b.apply({look:{opacity:0}});assert.equal(style['--wall'],'none');
}
console.log('Single early wallpaper preload, local clock boundaries, opacity and removal passed');
