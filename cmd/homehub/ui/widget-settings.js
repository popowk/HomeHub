const widgetForm=(()=>{
 const weather=$('showWeather'),query=$('cityQuery'),list=$('cityChoices'),msg=$('cityHint');
 let results=[],ticket=0;
 const effect=$('weatherScene'),sample=$('sceneSample'),demo=$('sceneTest'),tone=$('sceneTone');
 function preview(){
  sample.hidden=!effect.checked||!weather.checked;
  sample.dataset.tone=tone.value;
  paintSky(sample,sample.hidden?'':demo.value||(typeof widgets!=='undefined'&&widgets.sky())||'sun')
 }
 effect.onchange=demo.onchange=tone.onchange=preview;
 function options(rows){
  results=rows;list.replaceChildren();
  rows.forEach((v,i)=>list.add(new Option([...new Set([v.name,v.admin1,v.country].filter(Boolean))].join(' · '),String(i))));
  list.hidden=!rows.length
 }
 function show(){
  const v=siteInfo.widgets||{};
  for(const name of ['Trends','Network','Costs'])$('show'+name).checked=!!v[name.toLowerCase()];
  lookForm.reset();
  $('showCalendar').checked=!!v.calendar;weather.checked=!!v.weather;$('hideAddress').checked=!!v.hideAddress;
  $('weatherSettings').hidden=!weather.checked;
  effect.checked=!!v.weatherScene;demo.value=tone.value='';preview();
  query.value=v.city||'';ticket++;msg.textContent='';
  options(v.city?[{name:v.city,latitude:v.lat,longitude:v.lon}]:[])
 }
 weather.onchange=()=>{$('weatherSettings').hidden=!weather.checked;preview();if(weather.checked)query.focus()};
 query.oninput=()=>{ticket++;options([]);msg.textContent=''};
 $('cityFind').onclick=async()=>{
  const name=query.value.trim();
  if(Array.from(name).length<2){msg.textContent='请输入至少两个字';return}
  const id=++ticket;msg.textContent='查找中…';
  try{
   const data=await fetchJSON('/api/weather/cities',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name})});
   if(ticket!==id)return;
   options(data||[]);msg.textContent=results.length?'':'未找到城市，请尝试拼音或去掉「市」';
   if(results.length)list.focus()
  }catch{if(ticket===id)msg.textContent='城市查询失败，请稍后重试'}
 };
 query.onkeydown=e=>{if(e.key==='Enter'&&!e.isComposing){e.preventDefault();$('cityFind').click()}};
 function read(){
  const selected=results[list.selectedIndex];
  if(weather.checked&&!selected){msg.textContent='请先查找并选择城市';query.focus();return null}
  const data={...siteInfo.widgets,calendar:$('showCalendar').checked,hideAddress:$('hideAddress').checked,weather:weather.checked,weatherScene:effect.checked};
  for(const name of ['Trends','Network','Costs'])data[name.toLowerCase()]=$('show'+name).checked;
  if(selected)Object.assign(data,{city:selected.name,lat:selected.latitude,lon:selected.longitude});
  return data
 }
 return {show,read,preview}
})();
