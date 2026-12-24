function initLayouts(){
 const width=$('hubWidth'),card=$('cardWidth'),picker=$('layoutPage');
 const choice=$('layoutColumns');
 for(let i=1;i<=12;i++)choice.add(new Option('手动：'+i+' 列',String(i)));
 const prefs={
  hub:{card:240,min:200,max:380,step:10},
  nav:{card:208,min:144,max:320,step:8}
 };
 function preview(){
  const nav=picker.value==='nav',mobile=matchMedia(nav?'(max-width:760px)':'(max-width:680px)').matches;
  let rail=192;
  try{if(localStorage.getItem('nav.fold')==='1')rail=65}catch{}
  const pad=mobile?10:Math.min(26,Math.max(14,innerWidth*.015));
  const viewport=nav?Math.max(1,document.documentElement.clientWidth-(mobile?0:rail)-2*pad):$('overview').clientWidth||document.documentElement.clientWidth;
  let widthPx=mobile&&!nav?viewport:viewport*width.valueAsNumber/100;
  if(!nav||mobile)widthPx=Math.max(Math.min(nav?380:320,viewport),widthPx);
  if(nav)widthPx=Math.min(widthPx,2160);
  const gutter=nav?0:Math.min(28,Math.max(12,innerWidth*.015));
  const gap=nav?(mobile?7:10):12;
  const size=nav&&mobile?Math.min(card.valueAsNumber,widthPx/2-4):card.valueAsNumber;
  const auto=mobile&&!nav?2:Math.max(1,Math.floor((widthPx-2*gutter+gap)/(size+gap)));
  const manual=Number(choice.value),columns=mobile?auto:manual||auto;
  choice.options[0].textContent='自动：'+auto+' 列';
  $('mobileColumns').hidden=!mobile||!manual;
  $('mobileColumns').textContent='手机 '+columns+' 列';
  card.disabled=manual>0;
  width.disabled=mobile&&!nav;
  const grid=$('previewCards');
  grid.style.width=widthPx/viewport*100+'%';
  grid.style.gridTemplateColumns='repeat('+columns+',minmax(0,1fr))';
  $('widthValue').value=width.value+'%';$('cardValue').value=card.value+'px';
  if(grid.childElementCount!==columns*2)grid.replaceChildren(...Array.from({length:columns*2},()=>document.createElement('i')));
  if(!nav)applyHub({width:width.valueAsNumber,card:card.valueAsNumber,columns:manual})
 }
 const savedPages={},pending={};
 function show(reset=false){
  const pref=prefs[picker.value],saved=reset?null:savedPages[picker.value];
  choice.value=String(saved?.columns||0);
  card.min=pref.min;card.max=pref.max;card.step=pref.step;
  card.value=Number.isFinite(saved?.card)?saved.card:pref.card;
  width.value=Number.isFinite(saved?.width)?saved.width:100;
  $('layoutHint').textContent='';preview()
 }
 function save(){
  preview();
  const page=picker.value,body={page,width:width.valueAsNumber,card:card.valueAsNumber};
  body.columns=Number(choice.value);
  savedPages[page]=body;
  $('layoutHint').textContent='保存中…';
  const update=async()=>{
   try{
    const value=await fetchJSON('/api/layout',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
    siteInfo[page]=value;
    if(savedPages[page]===body&&picker.value===page)$('layoutHint').textContent='已保存，所有浏览器刷新后生效'
   }catch{
    if(savedPages[page]===body){
     savedPages[page]=siteInfo[page];
     if(picker.value===page){show();$('layoutHint').textContent='保存失败，请重试'}
     else applyHub()
    }
   }finally{if(pending[page]===task)delete pending[page]}
  };
  const task=(pending[page]||Promise.resolve()).then(update);
  pending[page]=task
 }
 function applyHub(hub=savedPages.hub){
  const style=$('overview').style;
  style.setProperty('--hub-width',(hub?.width||100)+'%');
  style.setProperty('--card-width',(hub?.card||240)+'px');
  // Override the server-rendered tracks when returning to automatic mode.
  style.setProperty('--hub-tracks',hub?.columns?'repeat('+hub.columns+',minmax(0,1fr))':'initial')
 }
 picker.value='hub';
 picker.onchange=()=>show();
 width.oninput=card.oninput=preview;
 width.onchange=card.onchange=choice.onchange=save;
 window.addEventListener('resize',preview);
 $('layoutReset').onclick=()=>{show(true);save()};
 return info=>{
  for(const page of ['nav','hub'])if(!pending[page])savedPages[page]=info[page];
  applyHub();show()
 }
}
const loadLayouts=initLayouts();
