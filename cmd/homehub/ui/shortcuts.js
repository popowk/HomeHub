let directView=0,privateGroups=[];
async function loadDirectLinks(initial){
 const root=document.createDocumentFragment(),ticket=++directView;
 try{
  const groups=Array.isArray(initial)?initial:await fetchJSON('/api/direct-links');if(ticket!==directView)return;
  for(const g of groups||[]){
   root.append(adminNode('h3',(g.Icon?g.Icon+'  ':'')+g.Name,'group-title'));
   for(const b of g.Items){
    const link=adminNode('a','','direct-site');link.href='/go/'+encodeURIComponent(b.key);link.title=b.description||b.title;link.target='_blank';link.rel='noopener noreferrer';
    const copy=adminNode('span','','link-copy');copy.append(adminNode('b',b.title));
    if(b.description)copy.append(adminNode('span',b.description));
    link.append(deviceSymbol('/link-icon/'+encodeURIComponent(b.key),Array.from(b.title)[0]),copy,adminNode('span','↗','link-arrow'));root.append(bookNotes.wrap(link,'b:'+b.key,b.hasNote))
   }
  }
  privateGroups=groups||[];$('directLinks').replaceChildren(root)
 }catch{if(ticket!==directView)return;privateGroups=[];$('directLinks').replaceChildren()}
 watchSymbols($('directLinks'),$('overview'));
 // A full configuration load mounts cards once, after device tiles exist.
 if(!Array.isArray(initial))cardView.render();
 if($('allDevices').open)listDevices()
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
let quickSites=[],quickTicket=0,quickState='',quickRow=0;
function showQuickSearch(){
 if(!configLoaded||document.querySelector('dialog[open]'))return;
 quickInput.value='';quickState='';quickSites=[];quickRow=0;
 quickDialog.showModal();quickInput.focus();listDevices()
}
$('devicePicker').onclick=showQuickSearch;
$('closeDevices').onclick=()=>quickDialog.close();
quickDialog.onclose=()=>{
 quickTicket++;quickInput.value='';quickSites=[];choices.replaceChildren();$('quickStatus').textContent=''
};
function matchesDevice(s,q){
 return assistant.matches([s.id,s.name,s.group,s.url,/^(nas|dsm|synology)$/i.test(s.name)?'群晖':/^baota$/i.test(s.name)?'宝塔':/^ikuai$/i.test(s.name)?'爱快':''].join(' ').toLowerCase(),q)
}
async function readQuickSites(){
 const ticket=++quickTicket;
 quickState='loading';
 try{
  const rows=await fetchJSON('/api/quick-sites');
  if(ticket!==quickTicket)return;
  quickSites=rows.map(b=>({...b,text:[b.title,b.group,b.url,b.keywords,b.description].join(' ').toLowerCase()}));
  quickState='ready'
 }catch{if(ticket!==quickTicket)return;quickState='failed'}
 if(quickDialog.open)listDevices()
}
function highlightQuickRow(index){
 const rows=choices.children;
 if(!rows.length)return;
 rows[quickRow]?.classList.remove('current');
 quickRow=(index+rows.length)%rows.length;
 rows[quickRow].classList.add('current');
 rows[quickRow].scrollIntoView({block:'nearest'})
}
function launchChoice(node,e){
 const device=node.device;
 if(device){
  quickDialog.close();
  if(!nativePanel&&actualRoute(device)==='direct'&&!canSetupLAN(device)&&!localAssistant(device)&&!preferDirect(device)){
   if(confirmDirect(device))window.open(device.url,'_blank','noopener,noreferrer')
  }else openDevice(device,e)
 }else node.click()
}
function listDevices(){
 const q=quickInput.value.trim().toLowerCase();
 const answer=assistant.answer(q);
 if(answer){
  const row=adminAction('= '+answer,()=>{quickInput.value=answer;quickInput.select()},'quick-answer');
  choices.replaceChildren(row);quickRow=0;$('quickStatus').textContent='回车选中结果';return
 }
 if(q&&!quickState)readQuickSites();
 const results=document.createDocumentFragment();
 let count=0;
 function add(title,kind,group,href,device){
  if(++count>80)return;
  const node=document.createElement(device?'button':'a');
  if(device){node.device=device;node.dataset.launch=device.id;node.onclick=e=>launchChoice(node,e)}
  else{node.href=href;node.target='_blank';node.rel='noopener noreferrer';node.onclick=()=>quickDialog.close()}
  node.append(adminNode('span',title),adminNode('small',kind+(group?' · '+group:'')));
  results.append(node)
 }
 for(const s of services)if(matchesDevice(s,q))add(s.name,'设备',s.group,'',s);
 for(const g of privateGroups)for(const b of g.Items){
  if(assistant.matches([g.Name,b.title,b.description].join(' ').toLowerCase(),q))add(b.title,'书签',g.Name,'/go/'+encodeURIComponent(b.key))
 }
 if(q)for(const b of quickSites)if(assistant.matches(b.text,q))add(b.title,'导航',b.group,b.url);
 choices.replaceChildren(results);deviceTabs.paint();
 if(count)highlightQuickRow(Math.min(quickRow,choices.children.length-1));
 $('quickStatus').textContent=q&&quickState==='failed'?'导航读取失败，请重新打开搜索':count>80?'共 '+count+' 项，请输入更具体的关键词':count?'':q&&quickState==='loading'?'搜索中…':'没有匹配项'
}
quickInput.oninput=()=>{quickRow=0;choices.scrollTop=0;listDevices()};
quickInput.onkeydown=e=>{
 if(e.isComposing||!choices.children.length)return;
 if(e.key==='ArrowDown'||e.key==='ArrowUp'){
  e.preventDefault();highlightQuickRow(quickRow+(e.key==='ArrowDown'?1:-1))
 }else if(e.key==='Enter'&&!e.repeat){
  e.preventDefault();launchChoice(choices.children[quickRow],e)
 }
};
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
// Never include credential drafts in services, JSON exports or backup previews.
