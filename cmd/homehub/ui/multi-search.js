const multiSearch=(()=>{
 const options=document.querySelector('#multiOptions'),sheet=document.querySelector('#multiSheet');
 const picks=sheet.querySelector('fieldset'),retry=sheet.querySelector('.retry'),hint=sheet.querySelector('p');
 const ids=Object.keys(engines),label=id=>engine.querySelector('option[value="'+id+'"]').textContent;
 let selected=['baidu','bing'];
 try{
  const saved=JSON.parse(localStorage.getItem('nav.multi'));
  const valid=ids.filter(k=>Array.isArray(saved)&&saved.includes(k));
  if(valid.length>=2)selected=valid
 }catch{}
 for(const id of ids){
  const item=document.createElement('label'),box=document.createElement('input');
  box.type='checkbox';box.value=id;item.append(box,label(id));picks.append(item)
 }
 options.onclick=()=>{
  retry.replaceChildren();picks.hidden=false;
  sheet.querySelector('button[value="save"]').hidden=false;
  for(const box of picks.querySelectorAll('input'))box.checked=selected.includes(box.value);
  hint.textContent='至少选择两个引擎。在任意搜索模式下按 Ctrl / ⌘ + Enter 也能同时搜索。';
  sheet.showModal()
 };
 function dismiss(){
  sheet.close();
  retry.replaceChildren();
  query.focus()
 }
 sheet.querySelector('button[value="close"]').onclick=dismiss;
 sheet.oncancel=e=>{e.preventDefault();dismiss()};
 sheet.querySelector('button[value="save"]').onclick=()=>{
  const chosen=Array.from(picks.querySelectorAll(':checked'),el=>el.value);
  if(chosen.length<2){hint.textContent='请至少选两个引擎';return}
  selected=chosen;
  try{localStorage.setItem('nav.multi',JSON.stringify(chosen))}catch{}
  choose();dismiss()
 };
 function run(term){
  retry.replaceChildren();
  for(const id of selected){
   const url=engines[id]+encodeURIComponent(term);
   let tab;
   try{
    tab=window.open('about:blank','_blank');
    if(tab){tab.opener=null;tab.location.replace(url);continue}
   }catch{try{tab?.close()}catch{}}
   const a=document.createElement('a');
   a.href=url;a.target='_blank';a.rel='noopener noreferrer';a.textContent='打开'+label(id);retry.append(a)
  }
  if(retry.childElementCount){
   picks.hidden=true;sheet.querySelector('button[value="save"]').hidden=true;
   hint.textContent='浏览器拦截了部分标签页，可逐个打开，或允许本站弹出窗口。';sheet.showModal()
  }
 }
 function sync(){
  options.hidden=engine.value!=='multi';
  if(!options.hidden)query.placeholder=selected.map(label).join(' + ')
 }
 return {run,sync}
})();
