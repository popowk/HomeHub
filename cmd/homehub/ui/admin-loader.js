let currentPane=null,siteInfo={};
function applyHub(hub){
 const style=$('overview').style;
 style.setProperty('--hub-width',(hub?.width||100)+'%');
 style.setProperty('--card-width',(hub?.card||240)+'px');
 // Override the server-rendered tracks when returning to automatic mode.
 style.setProperty('--hub-tracks',hub?.columns?'repeat('+hub.columns+',minmax(0,1fr))':'initial')
}
function applySite(info,logoChanged=false){
 siteInfo=info||{};backdrop.apply(siteInfo);widgets.apply(siteInfo.widgets);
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
async function openSettings(){
 const button=$('openSettings');
 if(button.disabled||$('settingsMenu').open)return;
 button.disabled=true;
 try{
  if(typeof showSettings!=='function'){
   const meta=$('hubUI').dataset;
   await new Promise((resolve,reject)=>{
    const script=document.createElement('script');
    script.src=meta.admin;script.integrity=meta.integrity;
    script.onload=resolve;script.onerror=()=>{script.remove();reject(Error('管理页面加载失败'))};
    document.head.append(script)
   })
  }
  await showSettings()
 }catch{showConnection('管理页面加载失败，请刷新后重试。',false)}
 finally{button.disabled=false}
}
$('openSettings').onclick=openSettings;
