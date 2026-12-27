// No endpoint, credential or JSON document is needed to display a saved card.
const cardView=(()=>{
 let items=[],observer;
 const states=new Map();
 function node(tag,txt,cls){
  const el=document.createElement(tag);
  if(cls)el.className=cls;
  el.textContent=txt;return el
 }
 function paint(s){
  const {root,item,data}=s;
  root.replaceChildren(node('strong',item.title));
  if(!data||data.error){
   root.append(node('span',data?.error||'读取中…','api-info'));return
  }
  for(const v of data.values||[]){
   const line=node('div','','api-row'),value=node('b',v.value+(v.unit?' '+v.unit:''));
   value.title=value.textContent;line.append(node('span',v.label),value);root.append(line)
  }
 }
 function tick(s){
  clearTimeout(s.timer);
  if(!s.visible||document.hidden||s.busy||!s.root.isConnected)return;
  const delay=s.due-Date.now();
  if(delay>0){s.timer=setTimeout(()=>tick(s),delay);return}
  s.busy=true;
  (async()=>{
   try{
    const res=await fetch('/api/card-values',{method:'POST',headers:{'Content-Type':'application/json'},cache:'no-store',body:JSON.stringify({id:s.item.id})});
    if(!res.ok)throw res;
    s.data=await res.json()
   }catch(err){
    s.data={error:err.status===401?'请重新登录':err.status===404?'卡片已变更，请刷新页面':'暂时无法读取'}
   }finally{
    s.busy=false;
    if(states.get(s.item.id)===s){
     s.due=Date.now()+(s.data?.error?30:s.item.interval)*1000;
     paint(s);tick(s)
    }
   }
  })()
 }
 function render(list){
  if(list)items=list;
  if(!items.length&&!states.size)return;
  observer?.disconnect();
  for(const s of states.values()){clearTimeout(s.timer);s.root.remove()}
  states.clear();
  const stand=document.getElementById('apiCards');
  const hosts=new Map(Array.from(document.querySelectorAll('[data-card-ref]'),el=>[el.dataset.cardRef,el]));
  observer=new IntersectionObserver(entries=>{
   for(const e of entries){
    const s=states.get(e.target.dataset.apiId);
    if(s&&s.root===e.target){s.visible=e.isIntersecting;tick(s)}
   }
  });
  for(const item of items){
   const host=item.ref?hosts.get(item.ref):stand;
   if(!host)continue;
   const root=node('div','','api-strip'),s={item,root,due:0};
   root.dataset.apiId=item.id;states.set(item.id,s);
   paint(s);host.append(root);observer.observe(root)
  }
  if(stand)stand.hidden=!stand.childElementCount||document.getElementById('directLinks').hidden
 }
 document.addEventListener('visibilitychange',()=>states.forEach(tick));
 return {render}
})();
