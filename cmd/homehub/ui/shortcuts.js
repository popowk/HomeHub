let directView=0,privateGroups=[];
function bookmarkLink(url){
 const link=document.createElement('a');
 link.href=url;link.title=url;link.target='_blank';link.rel='noopener noreferrer';
 return link
}
async function loadDirectLinks(initial,changed=false){
 const root=document.createDocumentFragment(),ticket=++directView;
 try{
  const groups=Array.isArray(initial)?initial:await fetchJSON('/api/direct-links');if(ticket!==directView)return;
  if(!Array.isArray(groups))throw Error();
  for(const g of groups){
   root.append(adminNode('h3',(g.Icon?g.Icon+'  ':'')+g.Name,'group-title'));
   for(const b of g.Items){
    const link=bookmarkLink(b.url);link.className='direct-site';
    const copy=adminNode('span','','link-copy');copy.append(adminNode('b',b.title));
    if(b.title!==b.url)copy.append(adminNode('span',b.url));
    if(b.description&&b.description!==b.url)copy.append(adminNode('span',b.description));
    link.append(deviceSymbol('/link-icon/'+encodeURIComponent(b.key),Array.from(b.title)[0]),copy);root.append(bookNotes.wrap(link,'b:'+b.key,b.hasNote))
   }
  }
  privateGroups=groups;$('directLinks').replaceChildren(root)
 }catch(e){
  if(ticket!==directView)return;
  const list=$('directLinks'),denied=e.status===401||e.status===403;
  if(denied||changed){privateGroups=[];list.replaceChildren()}
  list.querySelector('.link-retry')?.remove();
  const note=adminNode('div','','group-title link-retry');
  note.setAttribute('role','status');
  note.append(adminNode('small',denied?'登录或权限已失效':'私密书签暂时无法更新'),adminAction('重试',()=>loadDirectLinks()));
  list.prepend(note);
  if(!denied&&!changed)return
 }
 watchSymbols($('directLinks'),$('overview'));
 // A full configuration load mounts cards once, after device tiles exist.
 if((changed||!Array.isArray(initial))&&typeof cardView!=='undefined')cardView.render();
 if(quickDialog.open&&typeof listDevices==='function')listDevices()
}
$('hubHome').onclick=()=>select('');
function fitTabs(){
 const root=$('tabs'),more=$('devicePicker'),buttons=[...root.children];
 const label=more.querySelector('span');label.hidden=true;
 const available=root.clientWidth;
 for(const b of buttons)b.hidden=false;
 const widths=buttons.map(b=>b.getBoundingClientRect().width+3);
 if(widths.reduce((a,b)=>a+b,0)<=available+3)return;
 label.hidden=false;
 const limit=root.clientWidth+3;let space=limit;
 const selected=buttons.findIndex(b=>b.dataset.id===active);
 if(selected>=0&&widths[selected]<=space)space-=widths[selected];
 for(const [i,b] of buttons.entries()){
  if(i===selected&&widths[i]<=limit)continue;
  b.hidden=widths[i]>space;
  if(!b.hidden)space-=widths[i]
 }
}
const quickDialog=$('allDevices'),quickInput=$('deviceQuery'),choices=$('deviceChoices');
async function showQuickSearch(){
 if(!configLoaded||document.querySelector('dialog[open]'))return;
 quickInput.value='';quickDialog.showModal();quickInput.focus();
 if(typeof listDevices!=='function'){
  setText('quickStatus','加载中…');
  try{await loadUIBundle('search')}catch(e){setText('quickStatus',e.message);return}
 }
 if(quickDialog.open)resetQuickSearch()
}
$('devicePicker').onclick=showQuickSearch;
$('closeDevices').onclick=()=>quickDialog.close();
document.addEventListener('keydown',e=>{
 if(e.isComposing||!(e.metaKey||e.ctrlKey)||e.key.toLowerCase()!=='k'||$('settingsMenu').open)return;
 e.preventDefault();
 if(quickDialog.open){quickInput.focus();quickInput.select()}else showQuickSearch()
});
// Showing the overflow picker changes the observed width. Commit those
// changes after the current observer delivery, once per animation frame.
let tabFrame=0;
new ResizeObserver(()=>{
 if(!tabFrame)tabFrame=requestAnimationFrame(()=>{tabFrame=0;fitTabs()})
}).observe($('tabs'));
