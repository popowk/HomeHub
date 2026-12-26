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
