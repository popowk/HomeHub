let quickSites=[],quickTicket=0,quickState='',quickRow=0;
function resetQuickSearch(){
 quickState='';quickSites=[];quickRow=0;listDevices()
}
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
