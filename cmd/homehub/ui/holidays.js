// State Council holiday notices, linked in README. Inclusive local YYYYMMDD
// ranges followed by any working weekends. Never infer days off from weekdays.
const holidayCalendar=(()=>{
 const plans=[
  ['元旦',20250101,20250101],
  ['春节',20250128,20250204,20250126,20250208],
  ['清明节',20250404,20250406],
  ['劳动节',20250501,20250505,20250427],
  ['端午节',20250531,20250602],
  ['国庆节、中秋节',20251001,20251008,20250928,20251011],

  ['元旦',20260101,20260103,20260104],
  ['春节',20260215,20260223,20260214,20260228],
  ['清明节',20260404,20260406],
  ['劳动节',20260501,20260505,20260509],
  ['端午节',20260619,20260621],
  ['中秋节',20260925,20260927],
  ['国庆节',20261001,20261007,20260920,20261010],

  ['元旦',20270101,20270103],
  ['春节',20270205,20270213,20270131,20270214],
  ['清明节',20270403,20270405],
  ['劳动节',20270501,20270505,20270508],
  ['端午节',20270609,20270609],
  ['中秋节',20270915,20270915],
  ['国庆节',20271001,20271007,20270926,20271009]
 ].map(([name,start,end,...work])=>({name,start,end,work}));
 function key(date){return date.getFullYear()*10000+(date.getMonth()+1)*100+date.getDate()}
 function mark(date){
  for(const p of plans){
   if(date>=p.start&&date<=p.end)return {name:p.name,type:'rest',badge:'休',label:p.name+'放假'};
   if(p.work.includes(date))return {name:p.name,type:'work',badge:'班',label:p.name+'补班'}
  }
 }
 function short(date){return Math.floor(date/100)%100+'月'+date%100+'日'}
 function range({start,end}){
  if(start===end)return short(start);
  return short(start)+'–'+(Math.floor(start/100)===Math.floor(end/100)?end%100+'日':short(end))
 }
 function summary(year,month){
  const base=year*10000+month*100,rows=[];
  for(const p of plans){
   if(p.start<=base+31&&p.end>base)rows.push({type:'rest',name:p.name,dates:range(p)});
   const work=p.work.filter(k=>k>base&&k<=base+31);
   if(work.length)rows.push({type:'work',name:p.name,dates:work.map(short).join('、')})
  }
  return rows
 }
 return {key,mark,summary,range,next:after=>plans.find(p=>p.start>after),
  covers:year=>plans.some(p=>Math.floor(p.start/10000)===year)}
})();
