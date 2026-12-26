// Only coordinate live HomeHub frames, never external sites or proxy credentials.
const deviceTabs=(()=>{
 let channel,showing='',timer,live=true,last='',until=0;
 const peers=new Map(),mine=Date.now()+'-'+Math.random(),notice=$('tabNotice');
 const tell=(kind,id='')=>channel?.postMessage({kind,id,sender:mine});
 function paint(){
  const ids=new Set(peers.values());
  for(const node of document.querySelectorAll('[data-launch]')){
   const seen=ids.has(node.dataset.launch);
   node.classList.toggle('live-elsewhere',seen);
   if(seen)node.setAttribute('aria-details','openTabHint');else node.removeAttribute('aria-details')
  }
 }
 function changed(){
  const next=active&&frames.has(active)&&!nativePanel?active:'';
  if(next!==showing){showing=next;tell('active',next)}
  paint()
 }
 function sync(){
  if(!channel)return;
  // pagehide is not guaranteed on a discarded tab. Expire stale peers on focus.
  const pending=new Map(peers);
  const received=new Set();
  function track(e){if(e.data?.kind==='active')received.add(e.data.sender)}
  channel.addEventListener('message',track);tell('query');
  setTimeout(()=>{
   channel.removeEventListener('message',track);
   for(const [k,v] of pending)if(!received.has(k)&&peers.get(k)===v)peers.delete(k);
   paint()
  },750)
 }
 try{
  channel=new BroadcastChannel('homehub-device-tabs-v1');
  channel.onmessage=({data:m})=>{
   if(!live||!m||typeof m.sender!=='string'||m.sender.length>80||typeof m.id!=='string')return;
   if(m.kind==='query'){if(showing)tell('active',showing);return}
   if(m.kind==='visit'&&showing&&m.id===showing){
    window.focus();tell('active',showing);return
   }
   if(m.kind!=='active')return;
   if(m.id&&peers.size<128)peers.set(m.sender,m.id);else peers.delete(m.sender);
   paint()
  };
  window.addEventListener('focus',sync);
  window.addEventListener('pageshow',()=>{live=true;sync()});
  window.addEventListener('pagehide',()=>{live=false;tell('active')});
  document.addEventListener('visibilitychange',()=>{if(!document.hidden)sync()});
  sync()
 }catch{}
 function reuse(s,event){
  if(event.metaKey||event.ctrlKey||event.shiftKey||nativePanel)return false;
  if(s.id===showing){event.preventDefault();frames.get(s.id)?.focus();return true}
  if(actualRoute(s)!=='proxy'||![...peers.values()].includes(s.id))return false;
  if(last===s.id&&Date.now()<until){notice.hidden=true;last='';return false}
  event.preventDefault();tell('visit',s.id);last=s.id;until=Date.now()+4500;
  notice.textContent=s.name+' 已在其他标签页打开，再点一次可在此打开';notice.hidden=false;
  clearTimeout(timer);timer=setTimeout(()=>{notice.hidden=true},4500);
  return true
 }
 return {changed,reuse,paint}
})();
