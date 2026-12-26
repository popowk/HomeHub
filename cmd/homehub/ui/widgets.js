// Widget data belongs to the signed-in bookmark view only.
const widgets=(()=>{
 const strip=$('dayStrip'),calendar=$('calendarToggle'),month=$('monthPanel');
 let config={},cursor,next=0,sequence=0,loading=false,timer;
 const dayFormat=new Intl.DateTimeFormat('zh-CN',{month:'long',day:'numeric',weekday:'short'});
 function drawMonth(){
  const year=cursor.getFullYear(),m=cursor.getMonth(),now=new Date();
  $('monthLabel').textContent=year+' 年 '+(m+1)+' 月';
  const days=$('monthGrid');days.replaceChildren();
  for(const day of '一二三四五六日')days.append(adminNode('small',day));
  const offset=(new Date(year,m,1).getDay()+6)%7;
  for(let i=0;i<offset;i++)days.append(document.createElement('span'));
  for(let d=1;d<=new Date(year,m+1,0).getDate();d++){
   const cell=adminNode('span',d);
   if(now.getFullYear()===year&&now.getMonth()===m&&now.getDate()===d)cell.setAttribute('aria-current','date');
   days.append(cell)
  }
 }
 function today(){const d=new Date();cursor=new Date(d.getFullYear(),d.getMonth(),1);drawMonth()}
 function expand(show){
  month.hidden=!show;calendar.setAttribute('aria-expanded',String(show));
  if(show)today()
 }
 calendar.onclick=()=>expand(month.hidden);
 $('monthToday').onclick=today;
 for(const [id,delta] of [['monthBack',-1],['monthNext',1]])$(id).onclick=()=>{cursor.setMonth(cursor.getMonth()+delta);drawMonth()};
 document.addEventListener('click',e=>{if(!month.hidden&&!strip.contains(e.target))expand(false)});
 month.addEventListener('keydown',e=>{if(e.key==='Escape'){expand(false);calendar.focus()}});
 function condition(code){
  if(code===0)return '晴';
  if(code<=2)return '多云';
  if(code===3)return '阴';
  if(code===45||code===48)return '雾';
  if(code>=95)return '雷雨';
  if(code>=71&&code<=77||code===85||code===86)return '雪';
  if(code>=51&&code<=57)return '小雨';
  return code>=61&&code<=82?'雨':''
 }
 async function updateWeather(){
  const token=sequence;
  loading=true;
  try{
   const v=await fetchJSON('/api/weather');
   if(sequence!==token)return;
   const c=v.current;
   $('weatherCity').textContent=v.city;
   $('weatherTemp').textContent=Math.round(c.temperature_2m)+'°';
   $('weatherDescription').textContent=condition(c.weather_code)+(v.stale?' · 缓存':'');
   $('weatherHumidity').textContent='湿度 '+c.relative_humidity_2m+'%';
   $('weatherTile').title='更新于 '+new Date(v.updated).toLocaleTimeString()+' · Open-Meteo';
   $('weatherTile').dataset.sky=c.weather_code===0?(c.is_day?'sun':'moon'):'cloud';
   next=Date.now()+(v.stale?120000:900000)
  }catch{
   if(sequence!==token)return;
   $('weatherTemp').textContent='—';$('weatherDescription').textContent='暂不可用';$('weatherHumidity').textContent='';
   $('weatherTile').title='天气暂不可用 · Open-Meteo';
   next=Date.now()+120000
  }finally{if(sequence===token)loading=false}
 }
 function refresh(){
  clearTimeout(timer);
  if(strip.hidden||document.hidden||$('overview').hidden)return;
  const now=new Date();
  if(config.calendar){
   $('todayLabel').textContent=dayFormat.format(now);
   if(!month.hidden)drawMonth()
  }
  if(config.weather&&!loading&&Date.now()>=next)updateWeather();
  timer=setTimeout(refresh,60050-now.getSeconds()*1000-now.getMilliseconds())
 }
 document.addEventListener('visibilitychange',refresh);
 function apply(value={}){
  config=value;sequence++;loading=false;next=0;expand(false);
  $('overview').classList.toggle('hide-address',!!value.hideAddress);
  strip.hidden=!value.calendar&&!value.weather;
  calendar.hidden=!value.calendar;$('weatherTile').hidden=!value.weather;
  $('weatherCity').textContent=value.city||'';$('weatherTemp').textContent='—';
  $('weatherDescription').textContent=$('weatherHumidity').textContent='';
  $('weatherTile').title='Open-Meteo';$('weatherTile').dataset.sky='cloud';
  refresh()
 }
 return {apply,refresh}
})();
