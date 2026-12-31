let currentPane=null,siteInfo={};
function applyHub(hub){
 const style=$('overview').style;
 style.setProperty('--hub-width',(hub?.width||100)+'%');
 style.setProperty('--card-width',(hub?.card||240)+'px');
 // Override the server-rendered tracks when returning to automatic mode.
 style.setProperty('--hub-tracks',hub?.columns?'repeat('+hub.columns+',minmax(0,1fr))':'initial')
}
function applySite(info,logoChanged=false){
 siteInfo=info||{};backdrop.apply(siteInfo);showWidgets(siteInfo.widgets);
 if(typeof loadLayouts==='function')loadLayouts(siteInfo);else applyHub(siteInfo.hub);
 const brand=$('hubBrand'),title=siteInfo.hubTitle||'我的书签';
 brand.querySelector('span').textContent=title;brand.title=title+' · 返回书签页';
 $('settingsTitle').textContent=title;
 const img=brand.querySelector('img'),svg=brand.querySelector('svg');
 img.hidden=!siteInfo.hasLogo;svg.toggleAttribute('hidden',!!siteInfo.hasLogo);
 img.onerror=()=>{img.hidden=true;svg.removeAttribute('hidden')};
 let favicon=document.querySelector('link[rel=icon]');
 if(siteInfo.hasLogo){
  const src=logoChanged?'/site-logo?v='+Date.now():img.getAttribute('src')||'/site-logo';
  if(img.getAttribute('src')!==src)img.src=src;
  if(!favicon){favicon=document.createElement('link');favicon.rel='icon';document.head.append(favicon)}
  favicon.href=src
 }else{img.removeAttribute('src');favicon?.remove()}
 const device=services.find(s=>s.id===active);
 document.title=device?device.name+' · '+title:title
}

// Native and prefill workspaces still use the complete embedded script.
const uiBundles=new Map();
function loadUIBundle(name){
 if(uiBundles.has(name))return uiBundles.get(name);
 const meta=$('hubUI').dataset;
 const task=new Promise((resolve,reject)=>{
  const script=document.createElement('script');
  script.src=meta[name];script.integrity=meta[name+'Integrity'];
  script.onload=resolve;
  script.onerror=()=>{uiBundles.delete(name);script.remove();reject(Error('界面加载失败，请刷新后重试。'))};
  document.head.append(script)
 });
 uiBundles.set(name,task);
 return task
}
async function needUI(name){
 try{await loadUIBundle(name);return true}
 catch(e){showConnection(e.message,false);return false}
}
let networkOnLoad,widgetRequest=0,cardRequest=0;
async function showWidgets(value={}){
 networkOnLoad??=!!value.network;
 $('overview').classList.toggle('hide-address',!!value.hideAddress);
 const request=++widgetRequest;
 if(typeof widgets==='undefined'){
  if(!value.calendar&&!value.weather&&!value.costs&&!value.trends&&!value.network){
   $('dayStrip').hidden=true;paintSky(document.body,'');return
  }
  if(!await needUI('widget')||request!==widgetRequest)return
 }
 widgets.apply(value)
}
async function showCards(items){
 items??=[];
 const request=++cardRequest;
 if(typeof cardView==='undefined'&&(!items.length||!await needUI('cards')||request!==cardRequest))return;
 cardView.render(items)
}
async function openSettings(){
 const button=$('openSettings');
 if(button.disabled||$('settingsMenu').open)return;
 button.disabled=true;
 try{
  await Promise.all([typeof showSettings==='function'||loadUIBundle('admin'),typeof matchesDevice==='function'||loadUIBundle('search')]);
  await showSettings()
 }catch{showConnection('管理页面加载失败，请刷新后重试。',false)}
 finally{button.disabled=false}
}
$('openSettings').onclick=openSettings;
