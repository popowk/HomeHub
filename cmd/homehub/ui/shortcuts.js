let directView=0;
async function loadDirectLinks(initial){
 const root=document.createDocumentFragment(),ticket=++directView;
 try{
  const groups=Array.isArray(initial)?initial:await fetchJSON('/api/direct-links');if(ticket!==directView)return;
  for(const g of groups||[]){
   root.append(adminNode('h3',(g.Icon?g.Icon+'  ':'')+g.Name,'group-title'));
   for(const b of g.Items){
    const link=adminNode('a','','direct-site');link.href='/go/'+encodeURIComponent(b.key);link.target='_blank';link.rel='noopener noreferrer';
    const copy=adminNode('span','','link-copy');copy.append(adminNode('b',b.title));
    if(b.description)copy.append(adminNode('span',b.description));
    link.append(deviceSymbol('/link-icon/'+encodeURIComponent(b.key),Array.from(b.title)[0]),copy,adminNode('span','↗','link-arrow'));root.append(link)
   }
  }
  $('directLinks').replaceChildren(root)
 }catch{if(ticket!==directView)return;$('directLinks').replaceChildren()}
 watchIcons($('directLinks'),$('overview'))
}
$('hubHome').onclick=()=>select('');
function fitTabs(){
 const root=$('tabs'),more=$('devicePicker'),buttons=[...root.children];
 const gap=parseFloat(getComputedStyle(root.parentElement).columnGap)||0;
 const available=root.clientWidth+(more.hidden?0:more.offsetWidth+gap);
 for(const b of buttons)b.hidden=false;
 const widths=buttons.map(b=>b.getBoundingClientRect().width+3);
 more.hidden=widths.reduce((a,b)=>a+b,0)<=available+3;
 if(more.hidden)return;
 const limit=root.clientWidth+3;let space=limit;
 const selected=buttons.findIndex(b=>b.dataset.id===active);
 if(selected>=0&&widths[selected]<=space)space-=widths[selected];
 for(const [i,b] of buttons.entries()){
  if(i===selected&&widths[i]<=limit)continue;
  b.hidden=widths[i]>space;
  if(!b.hidden)space-=widths[i]
 }
}
$('devicePicker').onclick=()=>{
 $('deviceQuery').value='';listDevices();$('allDevices').showModal();$('deviceQuery').focus();
};
function matchesDevice(s,q){
 return [s.id,s.name,s.group,s.url].join(' ').toLowerCase().includes(q)
}
function listDevices(){
 const q=$('deviceQuery').value.trim().toLowerCase();
 const root=$('deviceChoices');root.replaceChildren();
 for(const s of services){
  if(!matchesDevice(s,q))continue;
  const b=button(s);b.addEventListener('click',()=>$('allDevices').close(),{capture:true});root.append(b);
 }
 if(!root.children.length)root.textContent='没有匹配的设备';
 watchIcons(root)
}
$('deviceQuery').oninput=listDevices;
$('closeDevices').onclick=()=>$('allDevices').close();
// Showing the overflow picker changes the observed width. Commit those
// changes after the current observer delivery, once per animation frame.
let tabFrame=0;
new ResizeObserver(()=>{
 if(!tabFrame)tabFrame=requestAnimationFrame(()=>{tabFrame=0;fitTabs()})
}).observe($('tabs'));
// Never include credential drafts in services, JSON exports or backup previews.
