(()=>{
// Native workspace availability is an explicit server-provided, authenticated capability.
// Legacy device routes are never embedded or opened under the isolated workspace's origin.
let nativeIsolated=false,nativeKinds=new Map(),nativeView=null;
const nativeAPI='/api/native-workspace';
const nativeOperations={
 q:new Set(['q.login','q.read','q.logout']),j:new Set(['j.pair','j.poll','j.libraries','j.titles','j.logout']),
 openwrt:new Set(['openwrt.open','openwrt.login','openwrt.logout']),
 pbh:new Set(['pbh.open','pbh.login','pbh.logout']),
 dsm:new Set(['dsm.open','dsm.login','dsm.logout','dsm.folders'])
};
const nativeDetailKinds=new Set(['openwrt','pbh','dsm']);
function nativeHostLink(s){
 return directAvailable(s)&&!sharedHost(s); // Same host, different port is not a cookie boundary.
}
function workspaceKind(s){return nativeIsolated&&s?nativeKinds.get(s.id):undefined}
function configureNativeWorkspace(d){
 nativeIsolated=d.native_workspace_isolated===true&&d.shared_proxy_disabled===true&&location.protocol==='https:';
 const m=d.native_workspace;nativeKinds=new Map();
 if(!nativeIsolated||!m||typeof m!=='object'||Array.isArray(m)){closeNativeWorkspace();return}
 for(const s of d.services){
  if(Object.prototype.hasOwnProperty.call(m,s.id)&&typeof m[s.id]==='string'&&Object.prototype.hasOwnProperty.call(nativeOperations,m[s.id]))nativeKinds.set(s.id,m[s.id])
 }
}
const nativeText=v=>typeof v==='string'?v.slice(0,512):'';
const nativeID=v=>typeof v==='string'&&/^(?:[0-9a-f]{32}|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})$/i.test(v);
function nativeMessage(text,problem=false){$('nativeStatus').textContent=text;$('nativeStatus').dataset.error=String(problem)}
function clearNativeData(){
 $('nativeQUser').value='';$('nativeQPassword').value='';
 for(const id of ['nativeDetailUser','nativeDetailPassword','nativeDetailToken','nativeDetailOTP'])$(id).value='';
 for(const id of ['nativeQResult','nativeJPair','nativeJLibraries','nativeJTitles','nativeDetailOverview','nativeFolderPage'])$(id).replaceChildren()
}
function closeNativeWorkspace(){
 if(nativeView){nativeView.request?.abort();nativeView=null;clearNativeData();nativeMessage('');$('nativeWorkspace').removeAttribute('aria-busy')}
 $('nativeWorkspace').hidden=true;$('nativeLegacy').hidden=true
}
function nativeToolbar(s,mode){
 document.title=s.name+' · '+(siteInfo.hubTitle||'我的书签');
 active=s.id;secondary='';discardExcept('');$('overview').hidden=true;
 const bar=document.querySelector('.bar');bar.classList.remove('is-overview');
 $('workspace').classList.remove('split-view')
 $('external').hidden=true;$('external').removeAttribute('href');directLink($('directExternal'),null);
 for(const id of ['remote','split','closeBackground'])$(id).hidden=true;
 $('reload').disabled=mode!=='原生只读';$('probe').disabled=false;$('moreMenu').open=false;
 fitTabs();for(const b of $('tabs').children){
  const selected=b.dataset.id===s.id;b.classList.toggle('active',selected);
  if(selected)b.setAttribute('aria-current','page');else b.removeAttribute('aria-current')
 }
}
function selectExistingDevice(s){
 closeNativeWorkspace();nativeToolbar(s,'原有访问');
 $('nativeLegacyHeading').textContent=s.name;$('nativeLegacy').hidden=false;
 const direct=nativeHostLink(s);directLink($('nativeLegacyLink'),direct?s:null);
 $('nativeLegacyStatus').textContent='原生面板未就绪。'+(direct?'下面是手动访问设备原网页。':directAvailable(s)?'当前地址与 HomeHub 共用主机，不能隔离登录会话。':'当前入口不能直连此设备。请从局域网 IP 打开 HomeHub。');
 $('nativeLegacyHeading').focus({preventScroll:true})
}
function selectNativeWorkspace(s,kind){
 const same=nativeView?.id===s.id&&nativeView.kind===kind&&nativeView.url===s.url;
 nativeToolbar(s,'原生只读');$('nativeHeading').textContent=s.name;if(same)return;
 closeNativeWorkspace();
 const view={id:s.id,kind,url:s.url,csrf:'',request:null,detailState:''};nativeView=view;
 $('nativeWorkspace').hidden=false;$('nativeWorkspace').scrollTop=0;
 $('nativeQ').hidden=kind!=='q';$('nativeJ').hidden=kind!=='j';$('nativeDetail').hidden=!nativeDetailKinds.has(kind);$('nativePlain').hidden=true;$('nativeSignIn').hidden=true;
 if(nativeDetailKinds.has(kind))displayNativeDetail(view,'');
 $('nativeHeading').focus({preventScroll:true});requestNativeWorkspace(view)
}
function nativeRate(n){
 if(typeof n!=='number'||!Number.isFinite(n)||n<0)return '—';
 const units=['B/s','KiB/s','MiB/s','GiB/s'];let i=0;
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return (i?n.toFixed(1):Math.round(n))+' '+units[i]
}
function drawNativeQ(snapshot){
 if(!snapshot?.rates||(snapshot.tasks!=null&&!Array.isArray(snapshot.tasks)))throw Error();
 const list=adminNode('ul',null,'native-list');
 for(const t of (snapshot.tasks||[])){
  const row=adminNode('li'),progress=adminNode('progress');progress.max=1;
  progress.value=Number.isFinite(t.progress)?Math.min(1,Math.max(0,t.progress)):0;
  progress.setAttribute('aria-label','完成进度');row.append(adminNode('strong',nativeText(t.name)),adminNode('small',nativeText(t.state)),progress);list.append(row)
 }
 if(!list.childElementCount)list.append(adminNode('li','没有下载任务'));
 const r=snapshot.rates;
 $('nativeQResult').replaceChildren(adminNode('p','下载 '+nativeRate(r.download_bytes_per_second)+' · 上传 '+nativeRate(r.upload_bytes_per_second)),list)
}
function drawNativePair(pair){
 if(!pair||typeof pair.state!=='string')throw Error();
 const p=adminNode('p');
 if(typeof pair.code==='string'&&/^[0-9]{6}$/.test(pair.code)){
  p.append('配对码：',adminNode('output',pair.code),'。在已登录的 Jellyfin 中确认后，等 5 秒再点「检查配对」。')
 }else p.textContent=pair.state==='connected'?'已连接 Jellyfin':'等待配对确认';
 $('nativeJPair').replaceChildren(p)
}
function nativeTitleButton(view,title,id,page){
 const b=adminNode('button',title);b.type='button';b.dataset.nativeTitle='';
 b.addEventListener('click',()=>requestNativeWorkspace(view,'j.titles',{library:id,page}));return b
}
function drawNativeLibraries(view,libraries){
 if(libraries!=null&&!Array.isArray(libraries))throw Error();
 const buttons=adminNode('div',null,'diagactions');
 for(const l of (libraries||[]))if(nativeID(l.id))buttons.append(nativeTitleButton(view,nativeText(l.title),l.id,0));
 if(!buttons.childElementCount)buttons.append(adminNode('p','没有可见的媒体库'));
 $('nativeJLibraries').replaceChildren(buttons);$('nativeJTitles').replaceChildren()
}
function drawNativeTitles(view,d){
 if(!d.Titles||!nativeID(d.Library)||!Number.isInteger(d.Page)||d.Page<0||d.Page>10000||(d.Titles.titles!=null&&!Array.isArray(d.Titles.titles)))throw Error();
 const list=adminNode('ul',null,'native-list'),pager=adminNode('div',null,'diagactions');
 for(const t of (d.Titles.titles||[])){const row=adminNode('li');row.append(adminNode('strong',nativeText(t.title)),adminNode('small',nativeText(t.kind)));list.append(row)}
 if(!list.childElementCount)list.append(adminNode('li','这个媒体库还没有内容'));
 if(d.Page>0)pager.append(nativeTitleButton(view,'上一页',d.Library,d.Page-1));
 if(d.Page<10000&&d.Titles.more===true)pager.append(nativeTitleButton(view,'下一页',d.Library,d.Page+1));
 $('nativeJTitles').replaceChildren(list,pager)
}
function nativeDetailState(v){
 return typeof v==='string'&&Object.prototype.hasOwnProperty.call(nativeDetailMessages,v)?v:''
}
const nativeDetailMessages={
 ready:'',
 auth_required:'需要先登录这台设备。',
 otp_required:'请重新输入设备密码和本次动态验证码。',
 unsupported:'此设备的版本或权限不支持已登记的只读接口。',
 unreachable:'未收到设备的有效响应。'
};
function displayNativeDetail(view,state){
 view.detailState=state;
 const auth=state==='auth_required'||state==='otp_required',token=view.kind==='pbh',otp=view.kind==='dsm'&&state==='otp_required';
 $('nativeDetailForm').hidden=!auth;
 $('nativeDetailUser').maxLength=view.kind==='dsm'?512:128;
 $('nativeDetailPassword').maxLength=view.kind==='dsm'?4096:1024;
 for(const [type,show] of [['User',auth&&!token],['Password',auth&&!token],['Token',auth&&token],['OTP',auth&&otp]]){
  const input=$('nativeDetail'+type);$('nativeDetail'+type+'Row').hidden=!show;input.disabled=!show;input.required=show;
  if(!show)input.value=''
 }
 $('nativeDetailFolders').hidden=view.kind!=='dsm'||state!=='ready';
 $('nativeDetailLogout').hidden=state!=='ready';
 if(state!=='ready'){
  $('nativeDetailOverview').replaceChildren();$('nativeFolderPage').replaceChildren()
 }
}
function nativeDetailSection(view,overview){
 if(overview?.kind!==view.kind||!Array.isArray(overview.sections)||overview.sections.length>8)throw Error();
 const sections=[];
 for(const s of overview.sections){
  if(typeof s?.title!=='string'||!Array.isArray(s.fields)||s.fields.length>20)throw Error();
  const block=adminNode('section',null,'native-detail-block'),list=adminNode('dl');
  for(const f of s.fields){
   if(typeof f?.label!=='string'||typeof f.value!=='string')throw Error();
   const row=adminNode('div');row.append(adminNode('dt',nativeText(f.label)),adminNode('dd',nativeText(f.value)));list.append(row)
  }
  if(list.childElementCount)block.append(adminNode('h3',nativeText(s.title)),list);else block.append(adminNode('p','没有可显示的项目。'));
  sections.push(block)
 }
 $('nativeDetailOverview').replaceChildren(...(sections.length?sections:[adminNode('p','没有可显示的概览数据。','native-note')]))
}
function nativeFolderHandle(v){return typeof v==='string'&&/^[\x21-\x7E]{1,64}$/.test(v)}
function requestDSMPage(view,trail=[{handle:'',name:'共享文件夹'}],offsets=[0],page=0){
 if(view?.kind!=='dsm'||view!==nativeView||view.detailState!=='ready')return;
 const folder=trail.at(-1)?.handle,offset=offsets[page];
 if(folder!==''&&!nativeFolderHandle(folder)||!Number.isSafeInteger(offset)||offset<0)return;
 requestNativeWorkspace(view,'dsm.folders',{folder,offset,trail,offsets,page})
}
function drawNativeFolders(view,reply,context){
 if(!reply||(reply.folders!=null&&!Array.isArray(reply.folders))||(reply.folders?.length||0)>256)throw Error();
 const {trail,offsets,page}=context,list=adminNode('div',null,'native-folder-list'),controls=adminNode('div',null,'diagactions');
 const button=(label,click)=>{
  const b=adminNode('button',label);b.type='button';b.dataset.nativeDetail='page';b.addEventListener('click',click);return b
 };
 for(const r of (reply.folders||[])){
  if(!nativeFolderHandle(r?.handle)||!nativeText(r.name))continue;
  list.append(button(nativeText(r.name),()=>requestDSMPage(view,[...trail,{handle:r.handle,name:nativeText(r.name)}])))
 }
 if(!list.childElementCount)list.append(adminNode('p','没有可见的文件夹。','native-note'));
 if(trail.length>1)controls.append(button('返回上一级',()=>requestDSMPage(view,trail.slice(0,-1))));
 if(page>0)controls.append(button('上一页',()=>requestDSMPage(view,trail,offsets,page-1)));
 if(Number.isSafeInteger(reply.nextOffset)&&reply.nextOffset>offsets[page]){
  controls.append(button('下一页',()=>requestDSMPage(view,trail,[...offsets.slice(0,page+1),reply.nextOffset],page+1)))
 }
 $('nativeFolderPage').replaceChildren(adminNode('h3',trail.map(t=>t.name).join(' / '),'native-folder-title'),list,controls)
}
function nativeControls(view,busy){
 const w=$('nativeWorkspace');if(busy)w.setAttribute('aria-busy','true');else w.removeAttribute('aria-busy');
 for(const b of w.querySelectorAll('[data-native-op],[data-native-title],[data-native-detail]'))b.disabled=busy||!view.csrf
}
async function requestNativeWorkspace(view,op='',fields={}){
 if(!view||view!==nativeView||view.request||op&&(!view.csrf||!nativeOperations[view.kind]?.has(op)))return;
 const detailed=nativeDetailKinds.has(view.kind);
 if(detailed&&op.endsWith('.login')&&!['auth_required','otp_required'].includes(view.detailState))return;
 if(detailed&&(op.endsWith('.logout')||op==='dsm.folders')&&view.detailState!=='ready')return;
 let url=nativeAPI,body;
 if(!op)url+='?'+new URLSearchParams({device:view.id});
 else{
  body=new URLSearchParams({device:view.id,op,csrf:view.csrf});
  if(op==='q.login'){body.set('user',fields.user);body.set('password',fields.password)}
  if(op==='j.titles'){
   if(!nativeID(fields.library)||!Number.isInteger(fields.page)||fields.page<0||fields.page>10000)return;
   body.set('library',fields.library);body.set('page',String(fields.page))
  }
  if(op==='openwrt.login'||op==='dsm.login'){
   body.set('user',fields.user);body.set('password',fields.password);
   if(op==='dsm.login')body.set('otp',fields.otp)
  }
  if(op==='pbh.login')body.set('token',fields.token);
  if(op==='dsm.folders'){
   if((fields.folder!==''&&!nativeFolderHandle(fields.folder))||!Number.isSafeInteger(fields.offset)||fields.offset<0)return;
   body.set('folder',fields.folder);body.set('offset',String(fields.offset))
  }
 }
 const controller=new AbortController(),timer=setTimeout(()=>controller.abort(),16000);view.request=controller;
 nativeControls(view,true);nativeMessage(op?'正在读取设备…':'正在打开原生面板…');
 let failure='',followup='';
 try{
  const r=await fetch(url,{method:op?'POST':'GET',headers:{Accept:'application/json'},body,signal:controller.signal,cache:'no-store',credentials:'same-origin',redirect:'error'});
  if(view!==nativeView)return;
  if(r.status===401){
   view.csrf='';clearNativeData();failure='登录已失效，请重新登录 HomeHub。';$('nativeSignIn').hidden=false;showConnection(failure,true);return
  }
  const json=/^application\/json(?:\s*;|$)/i.test(r.headers.get('Content-Type')||'');
  if(r.status===404&&!json){
   view.csrf='';clearNativeData();failure='设备未登记或地址已改，请刷新此页后重试。';return
  }
  if(!json){
   failure=r.status===403?'原生访问被拒绝。':'原生面板暂不可用，请重试。';return
  }
  const d=await r.json();if(view!==nativeView)return;
  if(d?.Device!==view.id||d.Tab!==view.kind){
   failure='原生设备配置已变更或响应不匹配。请先重试连接。';return
  }
  if(!r.ok){
   if(detailed){
    let state=nativeDetailState(d.State)||'unreachable';
    if(r.status===429&&state==='auth_required'&&view.detailState==='otp_required')state='otp_required';
    if(op!=='dsm.folders'||state==='auth_required'||state==='otp_required')displayNativeDetail(view,state);
    else $('nativeFolderPage').replaceChildren();
    failure=nativeText(d.Note)||nativeDetailMessages[state]||'设备暂不可用，请重试。';return
   }
   if(r.status===403||r.status===409)clearNativeData();
   else if(op==='q.read')$('nativeQResult').replaceChildren();
   else if(op==='j.titles')$('nativeJTitles').replaceChildren();
   failure=nativeText(d.Note)||'设备暂不可用，请重试。';return
  }
  if(!op){
   if(typeof d.CSRF!=='string'||!d.CSRF||d.CSRF.length>256)throw Error();
   view.csrf=d.CSRF;$('nativePlain').hidden=!(view.kind==='q'?d.QPlain===true:view.kind==='j'?d.JPlain===true:d.Plain===true);$('nativeSignIn').hidden=true;
   if(detailed){followup=view.kind+'.open';return}
  }
  if(detailed){
   const state=op.endsWith('.logout')?'auth_required':nativeDetailState(d.State);
   if(!state)throw Error();
   displayNativeDetail(view,state);if(d.Plain===true)$('nativePlain').hidden=false;
   if(state==='ready'){
    if(d.Overview)nativeDetailSection(view,d.Overview);
    if(op==='dsm.folders')drawNativeFolders(view,d.Folders,fields);
    if(op.endsWith('.login')&&!d.Overview)followup=view.kind+'.open';
    if(op.endsWith('.open')&&!d.Overview)$('nativeDetailOverview').replaceChildren(adminNode('p','没有可显示的概览数据。','native-note'));
   }
   nativeMessage(nativeText(d.Note)||nativeDetailMessages[state],state==='unsupported'||state==='unreachable');return
  }
  switch(op){
   case 'q.read':drawNativeQ(d.Snapshot);break;
   case 'j.pair':case 'j.poll':drawNativePair(d.Pair);break;
   case 'j.libraries':drawNativeLibraries(view,d.Libraries);break;
   case 'j.titles':drawNativeTitles(view,d);break;
   case 'q.logout':case 'j.logout':clearNativeData();break;
  }
  nativeMessage(d.Note==='媒体库'?'':nativeText(d.Note))
 }catch(e){
  if(detailed&&view===nativeView&&op.endsWith('.open'))displayNativeDetail(view,'unreachable');
  failure=e?.name==='AbortError'?'设备没有及时响应，请重试。':'暂时无法读取原生面板，请重试。'
 }
 finally{
  clearTimeout(timer);view.request=null;
  if(view===nativeView){if(failure)nativeMessage(failure,true);nativeControls(view,false);if(followup)requestNativeWorkspace(view,followup)}
 }
}
$('nativeQForm').addEventListener('submit',e=>{
 e.preventDefault();const pass=$('nativeQPassword'),password=pass.value;pass.value='';
 if(password&&$('nativeQUser').value)requestNativeWorkspace(nativeView,'q.login',{user:$('nativeQUser').value,password})
});
$('nativeDetailForm').addEventListener('submit',e=>{
 e.preventDefault();const view=nativeView;
 const pass=$('nativeDetailPassword'),token=$('nativeDetailToken'),code=$('nativeDetailOTP');
 const user=$('nativeDetailUser').value,password=pass.value,key=token.value,otp=code.disabled?'':code.value;
 pass.value='';token.value='';code.value='';
 if(!view||!nativeDetailKinds.has(view.kind))return;
 if(view.kind==='pbh'){if(key)requestNativeWorkspace(view,'pbh.login',{token:key})}
 else if(user&&password&&(view.detailState!=='otp_required'||/^[0-9]{6}$/.test(otp)))requestNativeWorkspace(view,view.kind+'.login',{user,password,otp})
});
$('nativeWorkspace').addEventListener('click',e=>{
 const b=e.target.closest('button[data-native-op],button[data-native-detail]'),view=nativeView;
 if(!b||!view||b.type==='submit')return;
 if(b.dataset.nativeOp){requestNativeWorkspace(view,b.dataset.nativeOp);return}
 switch(b.dataset.nativeDetail){
  case 'open':case 'logout':requestNativeWorkspace(view,view.kind+'.'+b.dataset.nativeDetail);break;
  case 'folders':requestDSMPage(view);break;
 }
});
window.addEventListener('pagehide',()=>{if(nativeIsolated)closeNativeWorkspace()});
window.addEventListener('pageshow',e=>{if(e.persisted&&nativeIsolated){select('');load()}});

nativePanel={
 configure(d){
  const previous=nativeView;configureNativeWorkspace(d);
  return previous&&nativeKinds.get(previous.id)===previous.kind&&d.services.some(s=>s.id===previous.id&&s.url===previous.url)?previous.id:''
 },
 select(s){
  if(!s){closeNativeWorkspace();document.title=siteInfo.hubTitle||'我的书签';return}
  const kind=workspaceKind(s);
  if(kind)selectNativeWorkspace(s,kind);else selectExistingDevice(s)
 },
 refresh(){
  if(nativeView)requestNativeWorkspace(nativeView,nativeView.csrf?(nativeView.kind==='q'?'q.read':nativeView.kind==='j'?'j.libraries':nativeView.kind+'.open'):'')
 },
 canLink:nativeHostLink,
 actions(s,actions,open,external){
  const kind=workspaceKind(s);
  if(kind){open.textContent='只读面板';actions.append(open)}
  if(nativeHostLink(s)){external.textContent='直连原页';directLink(external,s);actions.append(external)}
  if(!actions.childElementCount)actions.append(adminNode('span','暂未配置只读面板','tile-pilot-hint'))
 }
};
})();
