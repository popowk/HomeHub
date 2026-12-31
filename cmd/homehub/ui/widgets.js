// Widget data belongs to the signed-in bookmark view only.
const widgets=(()=>{
 const strip=$('dayStrip'),calendar=$('calendarToggle'),month=$('monthPanel');
 let config={},cursor,next=0,weatherAt=0,sequence=0,loading=false,timer;
 let dayKey=0,scene=document.body.dataset.weather||'',firstConfig=true;
 function syncSky(){
  paintSky(document.body,config.weather&&config.weatherScene?scene:'');
  if(!document.hidden&&typeof widgetForm!=='undefined')widgetForm.preview()
 }
 const dayFormat=new Intl.DateTimeFormat('zh-CN',{month:'long',day:'numeric',weekday:'short'});
 function monthNotes(year,m,now){
  const notes=$('monthNotes'),jump=$('nextHoliday');
  notes.replaceChildren();
  if(!holidayCalendar.covers(year))notes.textContent=year+' 年放假安排暂未收录';
  for(const {type,name,dates} of holidayCalendar.summary(year,m+1)){
   const row=adminNode('div','');
   const status=adminNode('span',type==='rest'?'放假':'补班');
   status.dataset.duty=type;
   row.append(status,adminNode('span',name),adminNode('span',dates));
   notes.append(row)
  }
  const next=holidayCalendar.next(holidayCalendar.key(now));
  const present=year===now.getFullYear()&&m===now.getMonth();
  jump.hidden=!present||!next||Math.floor(next.start/100)===year*100+m+1;
  if(!jump.hidden){
   jump.replaceChildren(adminNode('span','下一假期'),adminNode('b',next.name),adminNode('span',holidayCalendar.range(next)+'  ›'));
   jump.onclick=()=>{
    cursor=new Date(Math.floor(next.start/10000),Math.floor(next.start/100)%100-1,1);
    drawMonth();$('monthToday').focus({preventScroll:true})
   }
  }
 }
 function dayDetails(info,mark){
  return [info&&'农历'+info.lunar,info?.term,mark?.label].filter(Boolean).join(' · ')
 }
 function drawMonth(now=new Date()){
  const year=cursor.getFullYear(),m=cursor.getMonth(),todayKey=holidayCalendar.key(now);
  $('monthLabel').textContent=year+' 年 '+(m+1)+' 月';
  const days=document.createDocumentFragment();
  for(const day of '一二三四五六日')days.append(adminNode('small',day));
  const offset=(cursor.getDay()+6)%7;
  for(let i=0;i<offset;i++)days.append(document.createElement('span'));
  const length=new Date(year,m+1,0).getDate();
  for(let d=1;d<=length;d++){
   const date=year*10000+(m+1)*100+d,mark=holidayCalendar.mark(date);
   const info=chineseDate(year,m+1,d);
   const cell=adminNode('span',''),number=adminNode('span',d,'day-number');
   cell.append(number);
   if(todayKey===date)cell.setAttribute('aria-current','date');
   if(mark){
    cell.dataset.duty=mark.type;
    number.append(adminNode('b',mark.badge))
   }
   if(info){
    cell.append(adminNode('small',info.term||info.short,info.term?'solar-term':''));
   }
   if(info||mark){
    cell.title=(m+1)+'月'+d+'日 · '+dayDetails(info,mark);
    cell.setAttribute('role','img');cell.setAttribute('aria-label',cell.title)
   }
   days.append(cell)
  }
  $('monthGrid').replaceChildren(days);
  monthNotes(year,m,now);month.scrollTop=0
 }
 function today(){const d=new Date();cursor=new Date(d.getFullYear(),d.getMonth(),1);drawMonth(d)}
 function expand(show){
  month.hidden=!show;calendar.setAttribute('aria-expanded',String(show));
  if(show)today()
 }
 const tools=['trends','costs','network'];
 let toolRequest=0;
 calendar.onclick=()=>{
  toolRequest++;
  if(typeof toolsPanel!=='undefined')toolsPanel.close();
  expand(month.hidden)
 };
 for(const key of tools)$(key+'Toggle').onclick=async()=>{
  const ticket=++toolRequest;
  if(typeof toolsPanel==='undefined'&&!await needUI('tools'))return;
  if(ticket!==toolRequest||!config[key])return;
  toolsPanel.open(key)
 };
 $('monthToday').onclick=today;
 for(const [id,delta] of [['monthBack',-1],['monthNext',1]])$(id).onclick=()=>{cursor.setMonth(cursor.getMonth()+delta);drawMonth()};
 document.addEventListener('click',e=>{
  if(!month.hidden&&!e.composedPath().includes(calendar)&&!e.composedPath().includes(month))expand(false)
 });
 document.addEventListener('keydown',e=>{
  if(!month.hidden&&e.key==='Escape'){expand(false);calendar.focus()}
 });
 function updateDay(now){
  const key=holidayCalendar.key(now);
  if(dayKey===key)return;
  const follow=!month.hidden&&Math.floor(dayKey/100)===Math.floor(holidayCalendar.key(cursor)/100);
  dayKey=key;
  $('todayLabel').textContent=dayFormat.format(now);
  const mark=holidayCalendar.mark(key),badge=$('dayBadge');
  const info=chineseDate(now.getFullYear(),now.getMonth()+1,now.getDate());
  const lunar=$('todayLunar');
  lunar.hidden=!info;
  lunar.textContent=info?.term||info?.lunar||'';
  lunar.classList.toggle('solar-term',!!info?.term);
  badge.hidden=!mark;
  calendar.title=dayDetails(info,mark)||'查看月历';
  if(mark){
   badge.dataset.duty=mark.type;
   badge.replaceChildren(adminNode('span',mark.name+' '),document.createTextNode(mark.badge))
  }
  if(follow)cursor=new Date(now.getFullYear(),now.getMonth(),1);
  if(!month.hidden)drawMonth(now)
 }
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
   weatherAt=Date.parse(v.updated);
   $('weatherTile').title='更新于 '+new Date(v.updated).toLocaleTimeString();
   scene=weatherScene(c);syncSky();
   $('weatherTile').dataset.sky=c.weather_code===0?(c.is_day?'sun':'moon'):'cloud';
   next=Date.now()+(v.stale?120000:900000)
  }catch(e){
   if(sequence!==token)return;
   const age=Date.now()-weatherAt;
   if((!e.status||e.status>=500)&&age>=0&&age<3600000){
    $('weatherDescription').textContent='缓存 · '+new Date(weatherAt).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit'});
    next=Date.now()+Math.min(120000,3600000-age);return
   }
   weatherAt=0;
   $('weatherTemp').textContent='—';$('weatherDescription').textContent='暂不可用';$('weatherHumidity').textContent='';
   $('weatherTile').title='天气暂不可用';scene='';syncSky();
   next=Date.now()+120000
  }finally{if(sequence===token)loading=false}
 }
 function refresh(){
  clearTimeout(timer);
  if(strip.hidden||document.hidden||$('overview').hidden)return;
  const now=new Date();
  if(config.calendar)updateDay(now);
  if(config.weather&&!loading&&Date.now()>=next)updateWeather().then(refresh);
  // Wake only for the next local date or weather expiry. A suspended tab
  // catches up on visibilitychange, without changing the month being browsed.
  const midnight=new Date(now.getFullYear(),now.getMonth(),now.getDate()+1).getTime();
  const due=Math.min(config.calendar?midnight:Infinity,config.weather&&!loading?next:Infinity);
  if(Number.isFinite(due))timer=setTimeout(refresh,Math.max(50,due-Date.now()+50))
 }
 document.addEventListener('visibilitychange',refresh);
 window.addEventListener('pageshow',refresh);
 function apply(value={}){
  const changed=['weather','city','lat','lon'].some(key=>config[key]!==value[key]);
  config=value;expand(false);
  toolRequest++;
  if(typeof toolsPanel!=='undefined')toolsPanel.configure(value);
  const enabled=tools.some(k=>value[k]);
  for(const key of tools)$(key+'Toggle').hidden=!value[key];
  $('toolTabs').hidden=!enabled;
  strip.hidden=!value.calendar&&!value.weather&&!enabled;
  calendar.hidden=!value.calendar;$('weatherTile').hidden=!value.weather;
  if(changed){
   sequence++;loading=false;next=weatherAt=0;
   $('weatherCity').textContent=value.city||'';$('weatherTemp').textContent='—';
   $('weatherDescription').textContent=$('weatherHumidity').textContent='';
   $('weatherTile').removeAttribute('title');$('weatherTile').dataset.sky='cloud';
   if(!firstConfig||!value.weather||!value.weatherScene)scene=''
  }
  firstConfig=false;syncSky();refresh()
 }
 return {apply,refresh,sky:()=>scene}
})();
