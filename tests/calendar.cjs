// Validate dates independently of the system clock and browser time zone.
const assert=require('node:assert/strict');
const fs=require('node:fs'),vm=require('node:vm');
const script=fs.readFileSync(__dirname+'/../cmd/homehub/ui/holidays.js','utf8');
const cal=vm.runInNewContext(script+'\nholidayCalendar');
for(const [year,rest,work] of [[2025,28,5],[2026,33,6],[2027,29,5],[2028,0,0]]){
 const count={rest:0,work:0};
 for(let d=new Date(year,0,1,12);d.getFullYear()===year;d.setDate(d.getDate()+1)){
  const mark=cal.mark(cal.key(d));
  if(!mark)continue;
  count[mark.type]++;
  if(mark.type==='work')assert.ok([6,0].includes(d.getDay()))
 }
 assert.deepEqual(count,{rest,work},String(year))
}
for(const [key,label] of [[20250128,'春节放假'],[20250204,'春节放假'],[20250602,'端午节放假'],
 [20260104,'元旦补班'],[20260214,'春节补班'],[20260223,'春节放假'],[20260228,'春节补班'],
 [20260920,'国庆节补班'],[20260925,'中秋节放假'],[20261010,'国庆节补班'],
 [20270131,'春节补班'],[20270214,'春节补班'],[20270609,'端午节放假'],[20270915,'中秋节放假']]){
 assert.equal(cal.mark(key)?.label,label,String(key))
}
assert.equal(cal.mark(20261226),undefined);
assert.equal(cal.mark(20270110),undefined);
assert.equal(cal.mark(20270610),undefined);
assert.equal(cal.next(20261226).start,20270101);
assert.equal(cal.next(20271231),undefined);
assert.equal(cal.covers(2028),false);
assert.equal(cal.summary(2025,1).find(x=>x.type==='rest'&&x.name==='春节').dates,'1月28日–2月4日');
assert.equal(cal.summary(2025,2).find(x=>x.type==='rest').dates,'1月28日–2月4日');
assert.equal(cal.summary(2026,2).find(x=>x.type==='work').dates,'2月14日、2月28日');
console.log('Holiday schedules, cross-month holidays and working weekends passed');

const chineseDate=vm.runInNewContext(fs.readFileSync(__dirname+'/../cmd/homehub/ui/almanac.js','utf8')+'\nchineseDate');
for(const [key,lunar,term=''] of [
 [20000101,'冬月廿五'],[20250725,'闰六月初一'],[20260217,'正月初一'],[20260405,'二月十八','清明'],
 [20261226,'冬月十八'],[20270105,'冬月廿八','小寒'],[20270131,'腊月廿四'],[20270204,'腊月廿八','立春'],
 [20270206,'正月初一'],[20270609,'五月初五'],[20270915,'八月十五'],[20280229,'二月初五'],
 [20331222,'闰冬月初一'],[20501231,'冬月十八']
]){
 const info=chineseDate(Math.floor(key/10000),Math.floor(key/100)%100,key%100);
 assert.equal(info.lunar,lunar,String(key));
 assert.equal(info.term,term,String(key));
 assert.equal(info.short,lunar.endsWith('初一')?lunar.slice(0,-2):lunar.slice(-2),String(key))
}
assert.equal(chineseDate(1999,12,31),null);
assert.equal(chineseDate(2051,1,1),null);
const terms='小寒 大寒 立春 雨水 惊蛰 春分 清明 谷雨 立夏 小满 芒种 夏至 小暑 大暑 立秋 处暑 白露 秋分 寒露 霜降 立冬 小雪 大雪 冬至'.split(' ');
let previous='',days=0,leaps=0;
for(let year=2000;year<=2050;year++){
 for(let month=1;month<=12;month++){
  const found=[];
  for(let day=1;day<=new Date(year,month,0).getDate();day++){
   const {lunar,short,term}=chineseDate(year,month,day);
   if(term)found.push(term);
   if(short.endsWith('月')){
    assert.match(previous,/廿九|三十/);
    if(short.startsWith('闰'))leaps++
   }
   previous=lunar;days++
  }
  assert.deepEqual(found,terms.slice((month-1)*2,month*2),year+'-'+month)
 }
}
assert.equal(days,18628);assert.equal(leaps,19);
console.log('Lunar month boundaries, leap months and solar terms passed');
