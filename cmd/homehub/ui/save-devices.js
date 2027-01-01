$('importJson').onclick=()=>{try{const v=JSON.parse($('config').value);if(!Array.isArray(v)||v.length>64||v.some(s=>!s||typeof s!=='object'||!['id','name','url','mode'].every(k=>typeof s[k]==='string')))throw Error('请导入合法的服务数组');if(v.some(s=>s.top_nav!==undefined&&(!['','on','off'].includes(s.top_nav)||(s.top_nav&&!navMode(s)))))throw Error('顶部导航设置无效');draft=v.map(({id,name,url,mode,group,top_nav,disable_prefill,prefer_lan})=>({id,name,url,mode,group:typeof group==='string'?group:'',...(top_nav?{top_nav}:{}),...(disable_prefill===true?{disable_prefill:true}:{}),...(prefer_lan===true?{prefer_lan:true}:{})}));delete $('config').dataset.edited;$('filterDevices').value='';editRows();setText('message','已导入，保存后生效')}catch(e){setText('message',e.message)}};
$('cancel').onclick=()=>$('editor').close();
function configRows(list){
 return list.map(s=>serviceEditorFields(s,draftBase.get(s.id)||null))
}
function changedServices(rows){
 return JSON.stringify(rows)!==JSON.stringify(configRows([...draftBase.values()]))
}
async function writeDevice(path,payload){
 if(!draftRevision)throw Error('未收到设备列表版本，无法安全保存。请保留修改内容后刷新页面。');
 const r=await fetch(path,{...jsonPost(payload,{'X-HomeHub-Services-Revision':draftRevision}),signal:AbortSignal.timeout(15000)});
 if(r.status===412)throw Error('其他页面已修改设备列表，已停止保存。请保留修改内容后刷新页面。');
 if(r.status===401)throw Error('登录已失效，草稿已保留。');
 const body=(await r.text()).trim();
 if(/^</.test(body)||r.headers.get('Content-Type')?.includes('text/html')){
  throw Error(/网站防火墙|请求带有不合法参数|web application firewall/i.test(body)?'网站防火墙拦截了设备配置，草稿已保留。请核对新增或修改的地址和防火墙日志。':'收到网页响应，无法确认保存。草稿已保留，请检查登录状态或反向代理。')
 }
 if(!r.ok)throw Error(body&&body.length<=200&&!body.includes('<')?body:'保存失败，HTTP '+r.status+'。草稿已保留。');
 if(!/^\{\s*\}$/.test(body))throw Error('保存响应异常，草稿已保留。请检查设备列表。');
 return r.headers.get('X-HomeHub-Services-Revision')
}
$('save').onclick=async()=>{
 const b=$('save'),msg=$('message');
 const rows=configRows(draft),pending=[];
 for(const [i,s] of draft.entries()){
  for(const key of ['name','url','id']){
   if(rows[i][key])continue;
   msg.textContent='请填写'+labels[key];revealDevice(i).querySelector('[data-field='+key+']').focus();return
  }
  const change=accountEdits.get(s);
  if(!change)continue;
  if(!change.remove&&!change.password){
   const panel=revealDevice(i).querySelector('.account');panel.open=true;
   panel.querySelector('input[type=password]').focus();
   msg.textContent=rows[i].name+'：请填写设备密码，账号可留空。';return
  }
  const {id,mode,name}=rows[i];pending.push({s,name,data:{id,mode,...change}})
 }
 if(services.some(o=>o.prefill&&!draft.some(s=>s.id.trim()===o.id&&savedAccount(s)&&!accountEdits.get(s)?.remove))&&!confirm('移除设备、更改地址或模式、选择清除账号后，原有预填凭据将被删除。继续保存？'))return;
 if(rows.some(s=>s.mode!=='direct'&&!services.some(o=>o.id===s.id&&o.mode===s.mode&&o.url===s.url))&&!confirm('路径代理与 HomeHub 同源，可能访问其他管理服务。仅添加完全可信的应用；是否继续？'))return;
 const changed=changedServices(rows);
 if(!changed&&!pending.length){$('editor').close();return}
 b.disabled=true;$('editor').inert=true;msg.textContent='正在保存…';
 $('deviceGuard').hidden=true;
 let saved=false;
 try{
  if(changed){
   const payload=rows.map(({url,...fields})=>draftBase.get(fields.id)?.url===url?{...fields,keep_url:true}:{...fields,url});
   const token=await writeDevice('/api/config',payload);
   saved=true;
   resetDraftBase(rows,/^[0-9a-f]{64}$/.test(token)?token:'')
  }
  for(const {s,data} of pending){
   await writeDevice('/api/device-login',data);
   saved=true;accountEdits.delete(s)
  }
  $('editor').close()
 }catch(e){
  const reason=e.name==='TimeoutError'?'保存超时，草稿已保留。请核实保存结果。':e.message;
  const missing=pending.filter(x=>accountEdits.has(x.s)).map(x=>x.name);
  msg.textContent=saved&&missing.length?'密码预填未完成：'+missing.join('、')+'。'+reason:reason
 }finally{
  // Never advance this draft to a newer revision fetched by load().
  if(saved){await load();if($('editor').open)editRows()}
  $('editor').inert=false;b.disabled=false
 }
};
$('split').onclick=()=>{if(secondary){secondary='';select(active);return}const root=$('splitChoices');root.replaceChildren();for(const s of services.filter(x=>x.id!==active&&legacyFrame(x)&&canFrame(x))){const b=document.createElement('button');b.textContent=s.name;b.onclick=()=>{secondary=s.id;$('splitDialog').close();$('settingsMenu').close();select(active)};root.append(b)}$('splitDialog').showModal()};$('splitClose').onclick=()=>$('splitDialog').close();
$('autoClose').onclick=()=>{if(!releaseBackground&&!confirm('切换时将关闭后台页面，未保存的内容可能丢失。继续？'))return;releaseBackground=!releaseBackground;setText('autoClose',releaseBackground?'后台释放':'后台保留');select(active)};
$('closeBackground').onclick=()=>{for(const [k,f] of frames){if(k!==active&&k!==secondary){f.remove();frames.delete(k)}}select(active)};
