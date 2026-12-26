const accountEdits=new WeakMap();
function savedAccount(s){
 return services.find(o=>o.id===s.id.trim()&&o.url===s.url.trim()&&o.mode===s.mode)?.prefill;
}
function addAccount(card,s){
 const panel=adminNode('details','','wide account'),summary=adminNode('summary','密码预填'),status=adminNode('small','');
 const grid=adminNode('div','','form-grid'),note=adminNode('p','仅预填，不自动登录。HTTP 传输不加密。');
 const option=adminNode('label','','auto-fill'),enabled=document.createElement('input');
 enabled.type='checkbox';enabled.checked=!s.disable_prefill;
 enabled.onchange=()=>{if(enabled.checked)delete s.disable_prefill;else s.disable_prefill=true;update()};
 option.append(enabled,'打开时预填');
 summary.append(status);panel.append(summary,option,grid,note);card.append(panel);
 const input=(title,type,limit)=>{
  const label=adminNode('label',title),field=document.createElement('input');
  field.type=type;field.maxLength=limit;field.autocomplete=type==='password'?'new-password':'off';
  label.append(field);grid.append(label);field.oninput=update;field.onchange=update;return field
 };
 const user=input('设备账号（选填）','text',256),password=input('设备密码','password',1024);
 let remove=!!accountEdits.get(s)?.remove;
 const clear=adminAction('',()=>{remove=!remove;user.value=password.value='';update()},'danger');
 panel.append(clear);
 function update(){
  const saved=savedAccount(s);
  panel.hidden=sharedProxyDisabled||['direct','browser'].includes(s.mode);
  if(panel.hidden)panel.open=false;
  clear.hidden=!saved;clear.textContent=remove?'撤销清除':'清除已保存的账号';
  user.disabled=password.disabled=remove;
  user.placeholder=password.placeholder=saved?'留空保留原值':'选填';
  const changed=remove||user.value||password.value;
  if(changed)accountEdits.set(s,{user:user.value,password:password.value,remove});
  else accountEdits.delete(s);
  panel.dataset.state=changed?'changed':saved?'saved':'empty';
  status.textContent=remove?'保存后清除':changed?'待保存':saved?(enabled.checked?'已保存':'已停用'):'未设置';
 }
 const edit=accountEdits.get(s);
 if(edit){user.value=edit.user;password.value=edit.password;panel.open=true}
 for(const key of ['id','url','mode'])card.querySelector('[data-field="'+key+'"]').addEventListener('input',()=>{
  user.value=password.value='';remove=false;update()
 });
 update()
}
$('editor').addEventListener('close',()=>{
 if(!$('editor').open){draft=[];draftBase.clear();draftRevision='';$('serviceRows').replaceChildren();$('config').value=''}
});
function shouldFill(s){
 return !nativePanel&&s.prefill&&!s.disable_prefill&&s.mode!=='browser'&&actualRoute(s)==='proxy'&&!canSetupLAN(s)
}
function openDevice(s,event,newTab=false){
 if(!newTab&&event.isTrusted&&deviceTabs.reuse(s,event))return;
 if(!event.isTrusted||!shouldFill(s)){if(!newTab)select(s.id);return}
 event.preventDefault();
 // As with select(), make the selected device the source for this navigation.
 if(location.pathname!=='/hub'&&!newTab)history.replaceState(null,'','/?device='+encodeURIComponent(s.id));
 const form=document.createElement('form'),id=document.createElement('input');
 form.method='post';form.action='/device-fill';
 if(newTab||event.metaKey||event.ctrlKey){form.target='_blank';form.rel='noopener'}
 id.type='hidden';id.name='id';id.value=s.id;form.append(id);
 document.body.append(form);form.requestSubmit();form.remove()
}
watchVisibility();
load().then(()=>{
 const target=location.hash;
 if(!configLoaded||!['#settings','#search'].includes(target))return;
 history.replaceState(null,'',location.pathname+location.search);
 if(target==='#settings')openSettings();else showQuickSearch()
});
window.addEventListener('pageshow',e=>{if(e.persisted)location.reload()});
