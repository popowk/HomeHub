let books=[],categories=[],revision='',editing=-1,editGroupIndex=-1,lookup=0,lastAuto='',timer,writing=false;
const audiences={'':'始终显示',signed:'仅登录后显示',guest:'仅未登录显示',hidden:'始终隐藏'};
const expandedGroups=new Set();
let privateDraft=null;
$('quickLink').onclick=()=>{
 if(writing||!revision)return;
 const groups=categories.filter(g=>g.hub&&g.visibility==='signed');
 let name='私密书签',n=1;
 while(categories.some(g=>g.name===name))name='私密书签 '+(++n);
 privateDraft={name,hub:true,visibility:'signed'};
 editBook(-1,groups[0]?.name||'',groups)
};
function newPrivateGroup(){return privateDraft&&$('bookGroup').value===''}
function selectedBookGroup(){
 return newPrivateGroup()?privateDraft:categories.find(g=>g.name===$('bookGroup').value)
}
function audiencesFor(el,hub,value){
 el.replaceChildren(...Object.entries(audiences).filter(([k])=>!hub||k==='signed'||k==='hidden').map(([k,v])=>new Option(v,k)));
 el.value=hub&&value!=='hidden'?'signed':value||'';
}
function bookMessage(msg){setText('bookStatus',msg)}
function cancelLookup(){clearTimeout(timer);lookup++}
function bookScope(){
 const g=selectedBookGroup();
 const v=$('bookAudience').value;
 const incompatible=g?.visibility==='hidden'||v==='hidden'||(g?.visibility&&v&&g.visibility!==v);
 setText('bookScope',incompatible?'仅后台可见。':g?.hub?'直连将在浏览器中显示目标网址。':g?.visibility&&!v?'沿用分类范围：'+audiences[g.visibility]:'');
}
function scopeChanged(value){
 $('privateNameRow').hidden=!newPrivateGroup();
 $('privateName').required=!!newPrivateGroup();
 const g=selectedBookGroup();
 audiencesFor($('bookAudience'),!!g?.hub,value);bookScope();
}
$('bookGroup').onchange=()=>scopeChanged($('bookAudience').value);
$('bookAudience').onchange=bookScope;
const bookFields={url:'bookURL',title:'bookTitle',keywords:'bookTags',description:'bookDescription',note:'bookNote'};
function editBook(i=-1,group='',privateGroups=null){
 if(writing||!revision)return;
 if(!categories.length&&!privateGroups){editGroup();return}
 cancelLookup();editing=i;lastAuto='';
 const b=books[i];setText('bookHeading',b?'编辑网站':privateGroups?'添加私密书签':'添加网站');
 $('bookTitle').placeholder=privateGroups?'填写标题或点「自动获取」':'自动识别或手动填写';
 for(const [key,id] of Object.entries(bookFields))$(id).value=b?.[key]||'';
 $('bookGroup').replaceChildren(...(privateGroups||categories).map(g=>new Option((g.hub?'私密 · ':'')+g.name,g.name)));
 if(privateGroups){
  $('bookGroup').add(new Option('＋ 新建私密分类',''));$('privateName').value=privateGroups.length?'':privateDraft.name
 }
 $('bookGroup').value=privateGroups?group:b?.group||group||categories[0].name;scopeChanged(b?.visibility||'');
 $('removeBook').hidden=!b;bookMessage('');$('bookEditor').showModal();$('bookURL').focus();
}
function groupScope(value){
 const hub=$('groupArea').value==='hub';
 audiencesFor($('groupAudience'),hub,value);
 setText('groupScope',hub?'仅登录后可见，支持公网或内网直连。':'仅支持公开网址。');
}
$('groupArea').onchange=()=>groupScope($('groupAudience').value);
function editGroup(i=-1){
 if(writing||!revision)return;
 editGroupIndex=i;const g=categories[i];
 $('groupIcon').value=g?.icon||'';
 $('groupName').value=g?.name||'';setText('groupHeading',g?'编辑分类':'添加分类');
 $('groupArea').value=g?.hub?'hub':'front';groupScope(g?.visibility||'');
 $('removeGroup').hidden=!g;setText('groupStatus','');
 $('groupEditor').showModal();$('groupName').focus();
}
let undoOrder=null;
function catalogPost(data){return jsonPost(data,{'If-Match':revision})}
// Adds are appended, removals retain their original positions. Dragging uses /order.
function catalogEdits(before,after){
 if(after.length<before.length){
  const keep=new Set(after);
  if(before.filter(row=>keep.has(row)).length!==after.length)throw Error('请重新读取书签');
  return before.flatMap((row,index)=>keep.has(row)?[]:[{index,remove:true}])
 }
 const edits=[];
 after.forEach((row,index)=>{
  const old=before[index];
  if(row===old)return;
  if(!old){edits.push({index,set:row});return}
  const set={};
  for(const key of new Set([...Object.keys(old),...Object.keys(row)])){
   const blank=key==='hub'?false:'';
   if((old[key]??blank)!==(row[key]??blank))set[key]=row[key]??blank
  }
  if(Object.keys(set).length)edits.push({index,set})
 });
 return edits
}
async function storeBooks(items,groups){
 const ticket=catalogRead,changes={items:catalogEdits(books,items),groups:catalogEdits(categories,groups)};
 const privateNames=new Set([...categories,...groups].filter(g=>g.hub).map(g=>g.name));
 changes.links=changes.groups.some(e=>categories[e.index]?.hub||groups[e.index]?.hub)||
  changes.items.some(e=>privateNames.has(books[e.index]?.group)||privateNames.has(e.set?.group));
 const result=await fetchJSON('/api/bookmarks/changes',catalogPost(changes));
 if(!result.revision)throw Error('书签保存响应无效');
 if(changes.links)loadDirectLinks(result.direct_links,true);
 if(ticket!==catalogRead)return;
 const edit=!changes.groups.length&&changes.items.length===1?changes.items[0]:null;
 const prev=books[edit?.index],next=items[edit?.index];
 const local=prev&&prev.group===next?.group&&books.length===items.length&&!bulkMode&&!$('healthFilter').value&&!healthBySite.size&&!trimmed('filterBook');
 const row=local&&[...$('bookList').children].find(n=>n.sortItem===prev);
 books=items;categories=groups;revision=result.revision;
 clearSiteTools();resetUndo();setText('catalogMessage','');
 if(row)row.replaceWith(bookRow(next));else listBooks()
}
function resetUndo(){undoOrder=null;$('undoSort').disabled=true}
$('undoSort').onclick=()=>{if(undoOrder)orderRows(...undoOrder,true)};
// Move the existing row and any expanded children, preserving focus and scroll.
function moveCatalogRow(list,from,to,group){
 const item=list[from],step=from<to?1:-1;
 for(let i=from+step;i!==to+step;i+=step){
  if(group||list[i].group===item.group){list[from]=list[i];from=i}
 }
 list[to]=item;
 const root=$('bookList'),rows=[...root.children],row=rows.find(n=>n.sortItem===item);
 if(!row)return;
 const panel=$('adminBody'),top=panel.scrollTop,focus=document.activeElement;
 const start=rows.indexOf(row);
 let end=start+1;
 if(group)while(rows[end]?.dataset.kind==='bookmark')end++;
 const trailing=new Set(list.slice(to+1));
 let anchor=rows.find(n=>trailing.has(n.sortItem)&&(group||n.sortItem.group===item.group));
 if(!group&&!anchor)anchor=rows.slice(end).find(n=>n.dataset.kind==='category');
 for(const n of rows.slice(start,end))root.insertBefore(n,anchor||null);
 if(focus?.isConnected&&document.activeElement!==focus)focus.focus({preventScroll:true});
 panel.scrollTop=top
}
async function orderRows(group,from,to,undo=false){
 if(writing||!revision||from===to)return;
 const list=group?categories:books,ticket=catalogRead,msg=$('catalogMessage'),root=$('bookList');
 const privateChange=group?list[from].hub:categories.some(g=>g.hub&&g.name===list[from].group);
 writing=true;msg.textContent='';$('undoSort').disabled=true;root.setAttribute('aria-busy','true');
 moveCatalogRow(list,from,to,group);
 try{
  const result=await fetchJSON('/api/bookmarks/order',catalogPost({kind:group?'category':'bookmark',from,to}));
  if(privateChange)loadDirectLinks();
  if(ticket!==catalogRead)return;
  revision=result.revision;undoOrder=undo?null:[group,to,from]
 }catch(e){
  if(ticket!==catalogRead)return;
  moveCatalogRow(list,to,from,group);
  if(e.status===409){resetUndo();msg.textContent='其他页面已更新，请重新打开设置。'}
  else msg.textContent='排序保存失败，已恢复原顺序。'
 }finally{writing=false;root.removeAttribute('aria-busy');$('undoSort').disabled=!undoOrder}
}
// Only reorder siblings. Crossing the privacy boundary requires the edit dialog.
function sortGrip(row,item,group){
 const type=group?'category':'bookmark',name=group?item.name:item.title;
 const grip=adminNode('span','⠿','grip');
 grip.title='拖动排序，或按 ↑ ↓ 调整';grip.tabIndex=0;grip.setAttribute('role','button');
 grip.setAttribute('aria-label','排序 '+name);grip.setAttribute('aria-keyshortcuts','ArrowUp ArrowDown');
 row.sortItem=item;row.dataset.kind=type;
 const siblings=()=>group?categories:books.filter(b=>b.group===item.group);
 function move(target){
  if(!target||target===item||writing||!revision||!siblings().includes(target))return;
  const next=group?categories:books,from=next.indexOf(item),to=next.indexOf(target);
  if(from<0||to<0)return;
  orderRows(group,from,to)
 }
 grip.onkeydown=e=>{
  if(e.key!=='ArrowUp'&&e.key!=='ArrowDown')return;
  e.preventDefault();const seq=[...$('bookList').querySelectorAll('[data-kind='+type+']')].map(n=>n.sortItem).filter(b=>group||b.group===item.group);move(seq[seq.indexOf(item)+(e.key==='ArrowUp'?-1:1)])
 };
 grip.onpointerdown=e=>{
  if(e.button!==0||!e.isPrimary||writing)return;
  e.preventDefault();grip.setPointerCapture(e.pointerId);
  const eligible=new Set(siblings());let target;
  function clear(){target?.classList.remove('drop-target','after');target=null}
  grip.onpointermove=ev=>{
   const panel=$('adminBody'),box=panel.getBoundingClientRect();
   if(ev.clientY<box.top+36)panel.scrollTop-=18;
   if(ev.clientY>box.bottom-36)panel.scrollTop+=18;
   let over=document.elementFromPoint(ev.clientX,ev.clientY)?.closest('.catalogRow');
   if(group&&over?.dataset.kind==='bookmark')while(over&&over.dataset.kind!=='category')over=over.previousElementSibling;
   clear();
   if(!over||over===row||!eligible.has(over.sortItem))return;
   target=over;target.classList.add('drop-target');
   target.classList.toggle('after',!!(row.compareDocumentPosition(over)&Node.DOCUMENT_POSITION_FOLLOWING))
  };
  grip.onpointerup=()=>{const picked=target?.sortItem;clear();move(picked)};
  grip.onlostpointercapture=()=>{clear();grip.onpointermove=grip.onpointerup=null}
 };
 return grip
}
const selectedSites=new Set(),healthBySite=new Map();
let bulkMode=false,healthRequest=0,checking=false;
const healthNames={missing:'疑似失效',uncertain:'待复查',restricted:'受限',ok:'正常'};
function clearSiteTools(){
 closeImport();
 checking=false;bulkMode=false;selectedSites.clear();healthBySite.clear();healthRequest++;clearTimeout(healthTimer);
 $('bulkBar').hidden=$('healthBar').hidden=true;
 setText('bulkMode','批量管理');$('showChecks').setAttribute('aria-expanded','false');
 $('healthFilter').value='';setText('checkMessage','');$('bulkTarget').replaceChildren();
 $('runChecks').disabled=true;$('dailyChecks').disabled=true
}
function syncSelection(){
 const count=selectedSites.size;
 const visible=[...$('bookList').querySelectorAll('.childRow')];
 const all=$('selectVisible'),n=visible.filter(r=>selectedSites.has(r.sortItem)).length;
 setText('bulkCount','已选 '+count+(count>n?' · 当前 '+n+' · 筛选外 '+(count-n):''));
 $('bulkCount').classList.toggle('has-hidden',count>n);
 all.disabled=!visible.length;all.checked=!!visible.length&&n===visible.length;all.indeterminate=n>0&&!all.checked;
 for(const b of $('bulkBar').querySelectorAll('button'))b.disabled=!count||writing;
 const destinations=$('bulkTarget'),value=destinations.value;
 const scope=new Map(categories.map(g=>[g.name,g]));
 const sources=[...new Set([...selectedSites].map(b=>scope.get(b.group)))];
 const options=categories.filter(g=>sources.every(s=>!!s.hub===!!g.hub&&(s.visibility||'')===(g.visibility||'')));
 destinations.replaceChildren(new Option('移至分类…',''),...options.map(g=>new Option(g.name,g.name)));
 destinations.value=options.some(g=>g.name===value)?value:'';
 destinations.disabled=!count||!options.length;
 $('moveSites').disabled=!destinations.value||!count||writing;
 setText('bulkNote',count&&!options.length?'只能移至相同可见范围的分类。':'')
}
$('bulkTarget').onchange=syncSelection;
$('bulkMode').onclick=()=>{
 if(!revision||writing)return;
 bulkMode=!bulkMode;selectedSites.clear();$('bulkBar').hidden=!bulkMode;
 setText('bulkMode',bulkMode?'完成选择':'批量管理');listBooks()
};
$('selectVisible').onchange=()=>{
 const checked=$('selectVisible').checked;
 for(const row of $('bookList').querySelectorAll('.childRow')){
  if(checked)selectedSites.add(row.sortItem);else selectedSites.delete(row.sortItem);
  row.querySelector('input').checked=checked
 }
 syncSelection()
};
async function changeSelection(action){
 if(!bulkMode||!selectedSites.size||writing||!revision)return;
 const dest=$('bulkTarget').value;
 if(action==='move'&&!dest)return;
 const desc={move:'移至「'+dest+'」',hide:'设为隐藏',remove:'删除'}[action];
 if(!confirm('将选中的 '+selectedSites.size+' 个网站'+desc+'？包括筛选前勾选的网站。'))return;
 const items=books.flatMap(b=>!selectedSites.has(b)?[b]:action==='remove'?[]:[action==='move'?{...b,group:dest}:{...b,visibility:'hidden'}]);
 const msg=$('catalogMessage'),ticket=catalogRead;
 writing=true;$('catalogPage').inert=true;msg.textContent='正在保存…';
 try{
  if(action==='move')expandedGroups.add(dest);
  await storeBooks(items,categories);
  if(ticket===catalogRead)msg.textContent=''
 }catch(e){if(ticket===catalogRead)msg.textContent=e.status===409?'其他页面已修改网站，请重新打开设置。':'批量操作失败，请重新核对。'}
 finally{writing=false;$('catalogPage').inert=false}
}
$('moveSites').onclick=()=>changeSelection('move');
$('hideSites').onclick=()=>changeSelection('hide');
$('removeSites').onclick=()=>changeSelection('remove');
function decorateSite(row,b,title){
 if(bulkMode){
  const check=document.createElement('input');check.type='checkbox';check.checked=selectedSites.has(b);
  check.setAttribute('aria-label','选择 '+b.title);
  check.onchange=()=>{if(check.checked)selectedSites.add(b);else selectedSites.delete(b);syncSelection()};
  row.prepend(check)
 }
 const state=healthBySite.get(b);
 if(state){
  const marker=adminNode('span',healthNames[state.state]+(state.code?' '+state.code:''),'linkState');
  marker.dataset.state=state.state;title.prepend(marker)
 }
}
$('showChecks').onclick=()=>{
 if(!revision||writing)return;
 const bar=$('healthBar');bar.hidden=!bar.hidden;$('showChecks').setAttribute('aria-expanded',String(!bar.hidden));
 if(bar.hidden){
  clearTimeout(healthTimer);healthRequest++;$('healthFilter').value='';healthBySite.clear();listBooks()
 }else queryChecks()
};
$('healthFilter').onchange=listBooks;
$('runChecks').onclick=()=>queryChecks(checking?'stop':'run');
$('dailyChecks').onchange=()=>queryChecks($('dailyChecks').checked?'enable':'disable');
async function queryChecks(action=''){
 if(!action&&!checksVisible())return;
 const request=++healthRequest,msg=$('checkMessage'),run=$('runChecks'),daily=$('dailyChecks');
 clearTimeout(healthTimer);
 run.disabled=daily.disabled=true
 try{
  const state=await fetchJSON('/api/bookmarks/checks',action?catalogPost({action}):undefined);
  if(request!==healthRequest)return;
  if(state.revision!==revision){
   if(writing){checking=true;if(checksVisible())healthTimer=setTimeout(queryChecks,1500);return}
   throw Object.assign(Error(),{status:409})
  }
  checking=state.running;daily.checked=state.daily;
  run.textContent=checking?'停止检测':'立即检测';run.disabled=!checking&&!state.eligible;daily.disabled=false;
  const results=Object.values(state.results),missing=results.filter(x=>x.state==='missing').length;
  const stamp=state.checked?new Date(state.checked*1000).toLocaleString()+' · 疑似失效 '+missing+' 个':'可检测 '+state.eligible+' 个公开网站';
  msg.textContent=state.failed?'检测记录读写失败':checking?'检测中 '+state.done+' / '+state.total:stamp;
  if(checking){if(checksVisible())healthTimer=setTimeout(queryChecks,1800);return}
  healthBySite.clear();
  for(const [i,result] of Object.entries(state.results))if(books[i])healthBySite.set(books[i],result);
  listBooks()
 }catch(e){
  if(request!==healthRequest)return;
  if(action==='enable'||action==='disable')daily.checked=!daily.checked;
  run.disabled=daily.disabled=e.status===409;
  msg.textContent=e.status===409?'网站有变化，请重新打开设置。':e.status===429?'请间隔 30 秒再检测。':'无法获取检测状态。'
 }
}
function bookRow(b){
 const child=adminNode('div','','catalogRow childRow');
 const edit=()=>editBook(books.indexOf(b)),title=adminAction(b.title,edit,'rowName');
 title.title=b.url;title.append(adminNode('span',b.url,'rowURL'));
 child.append(sortGrip(child,b,false),title,adminNode('span',audiences[b.visibility||''],'badge'),adminAction('编辑',edit));decorateSite(child,b,title);
 return child
}
function listBooks(){
 const filter=$('healthFilter').value;
 const q=trimmed('filterBook').toLowerCase();
 const root=$('bookList');root.replaceChildren();
 setText('bookCount',categories.length+' 个分类 · '+books.length+' 个网站');
 const byGroup=new Map();
 for(const b of books){
  if(filter&&healthBySite.get(b)?.state!==filter)continue;
  if(q&&![b.group,b.title,b.url,b.keywords,b.description,b.note].join(' ').toLowerCase().includes(q))continue;
  if(!byGroup.has(b.group))byGroup.set(b.group,[]);
  byGroup.get(b.group).push(b)
 }
 categories.forEach(g=>{
  const items=byGroup.get(g.name)||[];
  if(filter&&!items.length)return;
  if(q&&!items.length&&!g.name.toLowerCase().includes(q))return;
  const row=adminNode('div','','catalogRow'),open=bulkMode||!!filter||!!q||expandedGroups.has(g.name);
  const name=adminAction((open?'▾  ':'▸  ')+g.name+'  ·  '+items.length,()=>{if(open)expandedGroups.delete(g.name);else expandedGroups.add(g.name);listBooks()},'rowName');
  name.setAttribute('aria-expanded',String(open));row.append(sortGrip(row,g,true),name,adminNode('span',(g.hub?'私密 · ':'')+audiences[g.visibility||''],'badge'),adminAction('编辑',()=>editGroup(categories.indexOf(g))),adminAction('＋',()=>editBook(-1,g.name)));
  row.lastChild.setAttribute('aria-label','添加网站到'+g.name);root.append(row);
  if(open)for(const b of items)root.append(bookRow(b))
 });
 if(bulkMode)syncSelection();
 if(!root.children.length)root.append(adminNode('p',q||filter?'没有匹配的网站':'先添加一个分类，再添加网站。'));
}
let catalogRead=0;
function clearCatalog(){
 clearSiteTools();
 resetUndo();catalogRead++;revision='';books=[];categories=[];$('bookList').replaceChildren();$('bookForm').reset()
}
function lockCatalog(disabled){
 for(const id of ['manageCards','openImport','manageBookmarks','quickLink','newGroup'])$(id).disabled=disabled
}
async function readBooks(){
 clearSiteTools();
 resetUndo();const ticket=++catalogRead;
 revision='';lockCatalog(true);
 $('bookList').replaceChildren();setText('catalogMessage','正在读取…');
 try{
  const data=await fetchJSON('/api/bookmarks');if(ticket!==catalogRead)return;
  books=data.items;categories=data.groups;revision=data.revision;if($('settingsMenu').open)listBooks();setText('catalogMessage','');
  lockCatalog(false);
 }catch{if(ticket===catalogRead)setText('catalogMessage','无法读取导航，请重新打开设置。')}
}
$('manageBookmarks').onclick=()=>editBook();
$('newGroup').onclick=()=>editGroup();
$('filterBook').oninput=listBooks;
$('closeBook').onclick=()=>$('bookEditor').close();
$('closeGroup').onclick=()=>$('groupEditor').close();
$('bookEditor').onclose=()=>{cancelLookup();privateDraft=null;$('bookForm').reset()};
async function recognizeTitle(force){
 const url=trimmed('bookURL'),field=$('bookTitle');
 if(!/^https?:\/\//i.test(url)||!$('bookURL').validity.valid){if(force)bookMessage('请填写完整网址');return}
 if(!force&&(selectedBookGroup()?.hub||field.value&&field.value!==lastAuto))return;
 const id=++lookup;bookMessage('正在识别…');
 try{
  const result=await fetchJSON('/api/bookmarks/title',jsonPost({url}));
  if(id!==lookup)return;
  if(!result.title)throw Error();
  lastAuto=field.value=result.title;bookMessage('已识别，可修改标题。');
 }catch{if(id===lookup)bookMessage('未能识别，请手动填写标题。')}
}
$('bookURL').oninput=()=>{
 cancelLookup();bookMessage('');
 if($('bookTitle').value===lastAuto)$('bookTitle').value='';
 if(!selectedBookGroup()?.hub)timer=setTimeout(()=>recognizeTitle(false),650);
};
$('bookTitle').oninput=()=>{lastAuto='';cancelLookup();bookMessage('')};
$('recognize').onclick=()=>{cancelLookup();recognizeTitle(true)};
async function publishBooks(items,groups,dialog,msg){
 if(writing||!revision)return;
 writing=true;cancelLookup();msg.textContent='正在保存…';
 const panel=$(dialog);
 panel.inert=true;
 try{
  await storeBooks(items,groups);
  panel.close();statusFilter='all';filterHubCards()
 }catch(e){msg.textContent=e.status===409?'数据已在其他页面更改，请重新打开设置。':'保存失败。请检查网址、分类、登录状态，内网地址请使用直连分类。'}
 finally{writing=false;panel.inert=false}
}
function saveBooks(remove){
 const next=books.slice(),b={group:$('bookGroup').value,visibility:$('bookAudience').value};
 for(const [key,id] of Object.entries(bookFields)){
  const value=trimmed(id);
  if(value||key!=='note')b[key]=value
 }
 if(newPrivateGroup()){
  privateDraft.name=trimmed('privateName');
  if(!privateDraft.name||categories.some(g=>g.name===privateDraft.name))return bookMessage('请填写不重复的私密分类名。');
  b.group=privateDraft.name
 }
 if(remove){
  if(editing<0||!confirm('删除网站「'+books[editing].title+'」？'))return;
  next.splice(editing,1);
 }else{
  if(!b.title||!b.group)return bookMessage('请填写标题和分类。');
  if(next.some((x,i)=>i!==editing&&x.url===b.url))return bookMessage('这个网址已存在。');
  if(editing>=0&&books[editing].group!==b.group&&!confirm('移动到「'+b.group+'」后将按新分类的显示范围展示，确认移动？'))return;
  if(editing<0)next.push(b);else next[editing]=b;
 }
 expandedGroups.add(b.group);publishBooks(next,newPrivateGroup()?[...categories,privateDraft]:categories,'bookEditor',$('bookStatus'));
}
function saveCategory(remove){
 const i=editGroupIndex,prev=categories[i],next=categories.slice(),msg=$('groupStatus');
 const icon=trimmed('groupIcon');
 if(!remove&&Array.from(icon).length>4){msg.textContent='请使用单字或简短表情。';return}
 const g={icon,name:trimmed('groupName'),hub:$('groupArea').value==='hub',visibility:$('groupAudience').value};
 let items=books;
 if(remove){
  if(!prev)return;
  if(books.some(b=>b.group===prev.name)){msg.textContent='请先移动或删除分类内的网站。';return}
  if(!confirm('删除空分类「'+prev.name+'」？'))return;
  next.splice(i,1)
 }else{
  if(!g.name||next.some((x,j)=>j!==i&&g.name===x.name)){msg.textContent='请填写不重复的分类名。';return}
  if(prev){
   if(prev.hub&&!g.hub&&!confirm('移至首页导航？请先确认分类中的链接适合展示。'))return;
   next[i]=g;items=books.map(b=>b.group===prev.name?{...b,group:g.name}:b)
  }else next.push(g);
  expandedGroups.add(g.name);
 }
 publishBooks(items,next,'groupEditor',msg)
}
$('groupForm').onsubmit=e=>{e.preventDefault();saveCategory(false)};
$('removeGroup').onclick=()=>saveCategory(true);
for(const id of ['bookEditor','groupEditor'])$(id).oncancel=e=>{if(writing)e.preventDefault()};
$('bookForm').onsubmit=e=>{e.preventDefault();saveBooks(false)};
$('removeBook').onclick=()=>saveBooks(true);
