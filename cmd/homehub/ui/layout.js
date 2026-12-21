async function fetchJSON(path,options,onHeaders){
 const controller=new AbortController();const timeout=setTimeout(()=>controller.abort(),path==='/api/update/check'?35000:15000);
 try{
  const r=await fetch(path,{...options,signal:controller.signal,cache:'no-store',credentials:'same-origin'});
  if(!r.ok){
   recordBrowser('api_error','','http',r.status);
   const messages={401:'登录已失效',403:'来源校验或权限不足',429:'请求过于频繁',502:'上游连接失败',503:'服务暂不可用'};
   const e=Error(messages[r.status]||'HTTP '+r.status);e.status=r.status;
   if(path==='/api/security/password')e.passwordReason=r.headers.get('X-HomeHub-Password-Reason');
   if(path==='/api/lan-http'){
    e.lanReason=r.headers.get('X-HomeHub-LAN-Reason')||r.headers.get('X-HomeHub-Auth-Reason');
    if(r.status===400&&e.lanReason&&r.headers.get('Content-Type')?.includes('application/json')){
     try{const d=await r.json();if(d.setup?.reason===e.lanReason)e.lanSocketPath=d.setup.socket_path}catch{}
    }
   }
   throw e
  }
  onHeaders?.(r.headers);return await r.json()
 }catch(e){if(e.name==='AbortError'){recordBrowser('api_error','','timeout');throw Error('连接超时，请重试')}if(e instanceof TypeError){recordBrowser('api_error','','network');throw Error('网络连接失败，请重试')}if(e instanceof SyntaxError)recordBrowser('api_error','','invalid_response');throw e}
 finally{clearTimeout(timeout)}
}
function initLayouts(){
 const width=$('hubWidth'),card=$('cardWidth'),picker=$('layoutPage');
 const prefs={
  hub:{card:240,min:200,max:380,step:10},
  nav:{card:208,min:144,max:320,step:8}
 };
 function preview(){
  const nav=picker.value==='nav',mobile=matchMedia('(max-width:760px)').matches;
  let rail=192;
  try{if(localStorage.getItem('nav.fold')==='1')rail=65}catch{}
  const pad=mobile?10:Math.min(26,Math.max(14,innerWidth*.015));
  const viewport=nav?Math.max(1,document.documentElement.clientWidth-(mobile?0:rail)-2*pad):$('overview').clientWidth||document.documentElement.clientWidth;
  let widthPx=viewport*width.valueAsNumber/100;
  if(!nav||mobile)widthPx=Math.max(Math.min(nav?380:320,viewport),widthPx);
  if(nav)widthPx=Math.min(widthPx,2160);
  const gutter=nav?0:Math.min(28,Math.max(12,innerWidth*.015));
  const gap=nav?(mobile?7:10):12;
  const size=nav&&mobile?Math.min(card.valueAsNumber,widthPx/2-4):card.valueAsNumber;
  const columns=Math.max(1,Math.floor((widthPx-2*gutter+gap)/(size+gap)));
  const grid=$('previewCards');
  grid.style.width=widthPx/viewport*100+'%';
  grid.style.gridTemplateColumns='repeat('+columns+',minmax(0,1fr))';
  $('layoutColumns').textContent=columns+' 列';
  $('widthValue').value=width.value+'%';$('cardValue').value=card.value+'px';
  if(grid.childElementCount!==columns*2)grid.replaceChildren(...Array.from({length:columns*2},()=>document.createElement('i')));
  if(!nav){
   $('overview').style.setProperty('--hub-width',$('widthValue').value);
   $('overview').style.setProperty('--card-width',$('cardValue').value)
  }
 }
 const savedPages={},pending={};
 function show(reset=false){
  const pref=prefs[picker.value],saved=reset?null:savedPages[picker.value];
  card.min=pref.min;card.max=pref.max;card.step=pref.step;
  card.value=Number.isFinite(saved?.card)?saved.card:pref.card;
  width.value=Number.isFinite(saved?.width)?saved.width:100;
  $('layoutHint').textContent='';preview()
 }
 function save(){
  preview();
  const page=picker.value,body={page,width:width.valueAsNumber,card:card.valueAsNumber};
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
 function applyHub(){
  $('overview').style.setProperty('--hub-width',(savedPages.hub?.width||100)+'%');
  $('overview').style.setProperty('--card-width',(savedPages.hub?.card||240)+'px')
 }
 picker.value='hub';
 picker.onchange=()=>show();
 width.oninput=card.oninput=preview;
 width.onchange=card.onchange=save;
 window.addEventListener('resize',preview);
 $('layoutReset').onclick=()=>{show(true);save()};
 return info=>{
  for(const page of ['nav','hub'])if(!pending[page])savedPages[page]=info[page];
  applyHub();show()
 }
}
const loadLayouts=initLayouts();
