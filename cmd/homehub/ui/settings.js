const adminViews={menuSite:'sitePanel',menuSecurity:'securityPage',menuServices:'editor',menuRuntime:'runtimeDialog',ddnsPanel:'dnsView',diagnostics:'diag'};
let currentPane=null;
function adminPage(key='menuCatalog'){
 const next=key==='menuCatalog'?null:$(adminViews[key]);
 if(next===currentPane){$('adminBody').scrollTop=0;return}
 const prev=currentPane;currentPane=next;
 if(prev===$('securityPage')){$('passwordDetails').open=false}
 if(prev===$('diag')){clearBackups();closeBackupOptions()}
 if(prev instanceof HTMLDialogElement)prev.close();else if(prev)prev.hidden=true;
 clearPasswordFields();
 $('catalogPage').hidden=!!next;
 $('adminTitle').textContent=$(key).textContent;
 for(const b of document.querySelectorAll('.admin-rail .settings-menu button')){
  if(b.id===key)b.setAttribute('aria-current','page');else b.removeAttribute('aria-current')
 }
 if(next){if(next instanceof HTMLDialogElement)next.show();else next.hidden=false;$(key).scrollIntoView({block:'nearest',inline:'nearest'})}
 $('adminBody').scrollTop=0;syncPanelPolling()
}
for(const [key,id] of Object.entries(adminViews)){
 const view=$(id);$('adminPanels').append(view);
 view.setAttribute('aria-labelledby','adminTitle');
 view.addEventListener('close',()=>{if(view===currentPane&&!view.open)adminPage()})
}
$('menuCatalog').onclick=()=>adminPage();
let siteInfo={},logoFileURL='',removeLogo=false;
function applySite(info,logoChanged=false){
 siteInfo=info||{};backdrop.apply(siteInfo);loadLayouts(siteInfo);widgets.apply(siteInfo.widgets);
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
function logoPreview(file){
 if(logoFileURL)URL.revokeObjectURL(logoFileURL);
 logoFileURL=file?URL.createObjectURL(file):'';
 const image=$('logoPreview'),src=logoFileURL||(!removeLogo&&siteInfo.hasLogo?'/site-logo?v='+Date.now():'');
 image.hidden=!src;$('logoEmpty').hidden=!!src;
 if(src)image.src=src;else image.removeAttribute('src')
}
$('menuSite').onclick=()=>{
 if(currentPane===$('sitePanel'))return;
 adminPage('menuSite');const form=$('siteForm');form.reset();removeLogo=false;widgetForm.show();
 for(const el of form.elements)if(el.name)el.value=siteInfo[el.name]||'';
 logoPreview();$('siteMessage').textContent=''
};
$('uploadLogo').onclick=()=>$('logoFile').click();
$('logoFile').onchange=()=>{
 const file=$('logoFile').files[0];if(!file)return;
 if(file.size>204800||(!['image/png','image/jpeg','image/gif','image/x-icon','image/vnd.microsoft.icon'].includes(file.type)&&!/[.]ico$/i.test(file.name))){
  $('logoFile').value='';logoPreview();$('siteMessage').textContent='请选择 200 KB 以内的 PNG、JPG、GIF 或 ICO。';return
 }
 removeLogo=false;$('logoURL').value='';$('siteMessage').textContent='';logoPreview(file)
};
$('logoURL').oninput=()=>{if($('logoURL').value){$('logoFile').value='';removeLogo=false;logoPreview()}};
$('clearLogo').onclick=()=>{removeLogo=true;$('logoFile').value=$('logoURL').value='';logoPreview()};
$('sitePanel').addEventListener('close',()=>{if(logoFileURL)URL.revokeObjectURL(logoFileURL);logoFileURL='';$('logoFile').value=''});
$('siteForm').onsubmit=async e=>{
 e.preventDefault();
 const msg=$('siteMessage'),body=Object.fromEntries(new FormData(e.target));
 body.widgets=widgetForm.read();if(!body.widgets||!lookForm.read(body))return;
 const file=$('logoFile').files[0];body.logoURL=$('logoURL').value.trim();body.removeLogo=removeLogo;
 $('siteSave').disabled=true;msg.textContent='正在保存…';
 try{
  if(file)body.logo=await new Promise((resolve,reject)=>{
   const reader=new FileReader();reader.onload=()=>resolve(reader.result.split(',')[1]);reader.onerror=reject;reader.readAsDataURL(file)
  });
  const info=await fetchJSON('/api/site-settings',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
  applySite(info,true);lookForm.reset();fitTabs();paintStatus();$('logoFile').value=$('logoURL').value='';removeLogo=false;logoPreview();msg.textContent='已保存'
 }catch(err){msg.textContent=err.status===400?'请检查标题和图片，网址需指向公网图片。':err.message}
 finally{$('siteSave').disabled=false}
};
$('menuSecurity').onclick=()=>adminPage('menuSecurity');
$('dnsView').addEventListener('close',()=>{if(!$('dnsView').open)$('dnsView').replaceChildren()});
$('ddnsPanel').onclick=()=>{
 if($('ddnsPanel').hidden||currentPane===$('dnsView'))return;
 adminPage('ddnsPanel');
 const frame=document.createElement('iframe'),status=document.createElement('p');
 frame.title='动态域名';frame.referrerPolicy='same-origin';
 status.textContent='正在连接…';status.setAttribute('role','status');
 frame.onload=()=>{
  const doc=frame.contentDocument;
  if(!doc||!['/ddns/','/ddns/login'].includes(doc.location.pathname)||doc.contentType!=='text/html'){
   status.hidden=false;status.textContent=doc?.contentType==='text/plain'?doc.body.textContent:'面板连接失败，请检查登录状态和本机 ddns-go 服务。';frame.hidden=true;return
  }
  status.hidden=true;
  if($('ddnsPanel').dataset.managed==='true'){
   doc.querySelector('.logout-button')?.remove();
   for(const id of ['Username','Password','NotAllowWanAccess']){
    const input=doc.getElementById(id);
    if(input){input.disabled=true;input.closest('.form-group,.row')?.style.setProperty('display','none','important')}
   }
  }
  const style=doc.createElement('style');
  // Use the official forms and scripts. The login grid normally assumes
  // a full browser window, while the administration rail reduces its width.
  style.textContent=`
   body{margin:0;font:14px/1.55 system-ui,sans-serif}
   body .container{width:100%;max-width:none;padding-inline:16px!important;box-sizing:border-box}
   body main>.row:has(#formDnsConf){margin-inline:0}
   body:has(#formDnsConf) header .navbar{width:100%}
   body .col-md-6.offset-md-3:has(#formDnsConf),body #logs-panel{box-sizing:border-box;width:100%;max-width:100%;flex:0 0 100%;margin-inline:0;padding-inline:16px}
   body #logs-panel{left:2%;width:96%;max-width:96%}
   body .row>*{min-width:0}
   body .form-control,body .form-select{min-width:0;max-width:100%}
   @media(max-width:767px){
    body .col-md-6.offset-md-3:has(#formDnsConf){padding-inline:12px}
    body .form-inline{display:flex;align-items:center;gap:5px;flex-wrap:wrap}
    body .form-inline select[name=Index]{flex:1;min-width:75px}
    body .form-inline label[for=index]{margin-left:0!important}
    body .portlet .portlet__body{padding:12px}
   }
   body :is(.portlet,.card,.form-control,.btn,.form-select){border-radius:9px}
   body .btn-primary{background:#365fd3;border-color:#365fd3}
   body .btn-primary:hover{background:#294eb8}
   body .navbar.bg-dark{background:#192741!important}
   body .navbar .navbar-brand{font-size:15px}
   body .portlet{overflow-wrap:anywhere}
   body:has(#login){--surface:white;--ink:#20304d;--sub:#465976;--line:#dce4ef;--page:#f6f8fc;
    color:var(--ink);background:var(--page)!important}
   body:has(#login) .navbar{display:none!important}
   body .row:has(#login){display:block;margin:clamp(16px,7vh,70px) auto!important;padding-inline:14px;box-sizing:border-box}
   body .row:has(#login)>div:has(#login){flex:none;width:100%;max-width:420px;padding:0;margin:0 auto;box-sizing:border-box}
   #login .portlet{background:var(--surface);border:1px solid var(--line);border-radius:16px;box-shadow:0 6px 24px #1229530b}
   #login .portlet__head{background:transparent;color:var(--ink);border:none;padding:24px 24px 0;font:600 20px/1.4 system-ui}
   #login .portlet__body{display:block;padding:20px 24px 24px}
   #login .form-group.row{display:grid;grid-template-columns:minmax(0,1fr);gap:6px;margin:0 0 16px}
   #login .form-group.row:last-child{margin:0}
   #login .form-group.row>*{max-width:100%;width:100%;margin:0;padding:0;min-width:0}
   #login .col-form-label{white-space:nowrap;text-align:left;font-weight:500;color:var(--sub)}
   #login .form-control{background:var(--surface);border:1px solid var(--line);color:var(--ink);width:100%;height:42px;box-sizing:border-box}
   #login .form-control:focus{border-color:#4668dc;box-shadow:0 0 0 3px #4668dc24}
   #login .login_btn{width:100%;min-height:42px;white-space:normal;line-height:1.4}
   @media(max-width:440px){#login .portlet__head{padding:18px 16px 0}#login .portlet__body{padding:16px}}
   @media(prefers-color-scheme:dark){body:has(#login){--surface:#192231;--ink:#e9eff8;--sub:#c7d4e9;--page:#10151f;--line:#354156}}
  `;
  doc.querySelector('#login #Username')?.setAttribute('autocomplete','username');
  doc.querySelector('#login #Password')?.setAttribute('autocomplete','current-password');
  doc.head.append(style)
 };
 frame.src='/ddns/';$('dnsView').replaceChildren(status,frame)
};
