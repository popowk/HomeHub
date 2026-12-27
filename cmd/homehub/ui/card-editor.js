// Loaded with the admin bundle. The token field never receives stored secrets.
(()=>{
 const dialog=$('cardEditor'),select=$('cardSelect'),target=$('cardTarget'),fields=$('cardFields');
 const auth=$('cardAuth'),secret=$('cardToken'),status=$('cardStatus'),form=$('cardForm');
 let items=[],rev='',busy=false;
 function message(text){status.textContent=text;status.scrollIntoView({block:'nearest'})}
 function authChanged(){
  $('cardTokenRow').hidden=!auth.value;
  const saved=items.find(c=>c.id===select.value);
  secret.placeholder=saved?.hasToken&&saved.auth===auth.value&&saved.url===$('cardURL').value.trim()?'已保存，留空沿用':'请输入请求头凭据'
 }
 auth.onchange=()=>{secret.value='';authChanged()};
 $('cardURL').oninput=authChanged;
 function updateRows(){
  $('addField').disabled=fields.children.length>=4;
  for(const b of fields.querySelectorAll('button'))b.disabled=fields.children.length<=1
 }
 function addField(field={}){
  const row=document.createElement('div');
  for(const [key,placeholder,limit] of [['label','名称',24],['path','data.count',200],['unit','单位',16]]){
   const input=document.createElement('input');
   input.dataset.key=key;input.value=field[key]||'';input.maxLength=limit;
   input.placeholder=placeholder;input.required=key!=='unit';input.setAttribute('aria-label',key==='path'?'JSON 路径':placeholder);row.append(input)
  }
  const remove=adminAction('×',()=>{row.remove();updateRows()});
  remove.setAttribute('aria-label','移除字段');row.append(remove);fields.append(row);updateRows()
 }
 $('addField').onclick=()=>{if(fields.children.length<4){addField();fields.lastChild.firstChild.focus()}};
 function choose(){
  const c=items.find(v=>v.id===select.value);
  $('deleteCard').hidden=!c;
  $('cardName').value=c?.title||'';$('cardURL').value=c?.url||'';
  auth.value=c?.auth||'';secret.value='';authChanged();
  $('cardInterval').value=c?.interval||300;
  target.replaceChildren(new Option('书签页 · 独立卡片','standalone'));
  for(const d of services)target.add(new Option('设备 · '+d.name,'device:'+d.id+'@'+d.url));
  const visible=v=>!v||v==='signed';
  const groups=new Map(categories.filter(g=>visible(g.visibility)).map(g=>[g.name,g]));
  for(const b of books){
   const g=groups.get(b.group);
   if(g&&visible(b.visibility))target.add(new Option((g.hub?'书签':'导航')+' · '+b.group+' / '+b.title,'site:'+b.url))
  }
  target.value=c?.target||'standalone';
  if(!target.value){target.add(new Option('原目标已不可用，请重选',''));target.value=''}
  fields.replaceChildren();for(const field of c?.fields||[{}])addField(field);
  status.textContent=''
 }
 select.onchange=choose;
 function payload(){
  return {id:select.value,title:$('cardName').value.trim(),url:$('cardURL').value.trim(),
   target:target.value==='standalone'?'':target.value,auth:auth.value,token:auth.value?secret.value:'',
   interval:Number($('cardInterval').value),fields:Array.from(fields.children,row=>
    Object.fromEntries(Array.from(row.querySelectorAll('input'),el=>[el.dataset.key,el.value.trim()])))}
 }
 async function run(action){
  if(busy)return;
  if(action==='delete'&&!confirm('删除这张 API 卡片及其凭据？'))return;
  if((action==='test'||action==='save')&&!form.reportValidity())return;
  const card=action==='delete'?{id:select.value}:action?payload():null;
  busy=$('cardControls').disabled=true;
  status.textContent=action==='test'?'正在测试…':'读取中…';
  try{
   const res=await fetch('/api/cards',action?{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action,revision:rev,card})}:{cache:'no-store'});
   if(res.status===401)throw Error('请重新登录');
   const data=await res.json();
   if(!res.ok||data.error)throw Error(data.error||'操作失败');
   if(action==='test'){message(data.values.map(v=>v.label+'  '+v.value+(v.unit||'')).join('  ·  '));return}
   rev=data.revision;items=data.cards;
   select.replaceChildren(new Option('＋ 新建卡片',''),...items.map(c=>new Option(c.title,c.id)));
   select.value=action==='save'?card.id||items.at(-1).id:items[0]?.id||'';
   choose();
   if(action){
    cardView.render(data.views);
    message(action==='save'?'已保存。导航页刷新后生效。':'已删除')
   }
  }catch(err){message(err instanceof SyntaxError?'请求失败，请稍后再试。':err.message)}
  finally{busy=false;$('cardControls').disabled=!rev}
 }
 $('manageCards').onclick=()=>{
  if(busy||!revision)return;
  secret.value='';rev='';dialog.showModal();run('')
 };
 $('closeCards').onclick=()=>{if(!busy)dialog.close()};
 dialog.oncancel=e=>{if(busy)e.preventDefault()};
 dialog.onclose=()=>{if(dialog.open)return;secret.value='';items=[];rev='';select.replaceChildren();target.replaceChildren();fields.replaceChildren();form.reset();status.textContent=''};
 $('testCard').onclick=()=>run('test');
 $('deleteCard').onclick=()=>run('delete');
 form.onsubmit=e=>{e.preventDefault();run('save')}
})();
