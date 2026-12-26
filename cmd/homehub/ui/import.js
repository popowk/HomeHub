// Parse the export in an inert template. Only plain text and validated web
// URLs enter the preview; no imported markup, icon data or handlers are mounted.
function browserBookmarks(html){
 const template=document.createElement('template');
 template.innerHTML=html;
 const folders=new WeakMap(),entries=[];
 let folder='',ignored=0;
 for(const node of template.content.querySelectorAll('h3,dl,a[href]')){
  const tag=node.localName;
  if(tag==='h3'){folder=node.textContent.trim();continue}
  const parent=folders.get(node.parentElement?.closest('dl'))||'';
  if(tag==='dl'){
   folders.set(node,[parent,folder].filter(Boolean).join(' / '));folder='';
   continue
  }
  folder='';
  const raw=node.getAttribute('href').trim();
  try{
   if(!/^https?:\/\//i.test(raw)||/[\\\u0000-\u001f]/.test(raw))throw Error();
   const url=new URL(raw);
   if(url.username||url.password||url.href.length>4096)throw Error();
   entries.push({url:url.href,title:node.textContent.trim()||url.hostname,group:parent||'导入书签',host:url.hostname})
  }catch{ignored++}
 }
 return {entries,ignored}
}
function importText(text,limit){
 text=text.replace(/[\u0000-\u001f\u007f-\u009f]/g,' ').trim();
 const encoder=new TextEncoder();
 if(encoder.encode(text).length<=limit)return text;
 const bytes=new Uint8Array(limit);
 return text.slice(0,encoder.encodeInto(text,bytes).read).trim()
}
function planImport(source,hub){
 const known=new Set(books.map(b=>new URL(b.url).href));
 const names=new Map(categories.map(g=>[g.name,g])),aliases=new Map();
 const result=[],added=new Map();
 let duplicates=0,ignored=source.ignored;
 for(const b of source.entries){
  if(known.has(b.url)){duplicates++;continue}
  // Numeric hosts and LAN names belong in private bookmarks by default.
  if(!hub&&(!b.host.includes('.')||/(\.local(host)?\.?$|^[\d.]+$|:)/i.test(b.host))){ignored++;continue}
  known.add(b.url);
  if(!aliases.has(b.group)){
   const base=importText(b.group,116)||'导入书签';
   let name=base,seq=1;
   while(names.has(name)){
    const g=names.get(name);
    if(!added.has(name)&&!!g.hub===hub&&(g.visibility||'')===(hub?'signed':''))break;
    name=base+' ('+(++seq)+')'
   }
   if(!names.has(name)){
    const g=hub?{name,hub:true,visibility:'signed'}:{name};
    names.set(name,g);added.set(name,g)
   }
   aliases.set(b.group,name)
  }
  result.push({item:{title:importText(b.title,1024)||b.host,url:b.url,group:aliases.get(b.group),visibility:hub?'signed':''},host:b.host,selected:true})
 }
 return {result,added,duplicates,ignored}
}
const importPanel=$('importPanel'),importFile=$('importFile'),importSummary=$('importSummary'),importPreview=$('importPreview');
let importRead=0,importSource,importPlan;
function closeImport(){
 importRead++;importPlan=importSource=null;importFile.value='';$('importArea').value='private';
 importSummary.textContent='';importPreview.replaceChildren();$('applyImport').disabled=true;
 importPanel.hidden=true;$('openImport').setAttribute('aria-expanded','false')
}
$('cancelImport').onclick=closeImport;
$('openImport').onclick=()=>{
 if(writing||!revision)return;
 if(!importPanel.hidden){closeImport();return}
 importPanel.hidden=false;$('openImport').setAttribute('aria-expanded','true');
 importSummary.textContent='选择浏览器导出的 HTML 文件，确认后保存。';importFile.focus()
};
function importSelection(){
 const {result,added,duplicates,ignored}=importPlan;
 const items=result.filter(r=>r.selected).map(r=>r.item);
 const used=new Set(items.map(b=>b.group)),groups=[...added.values()].filter(g=>used.has(g.name));
 const full=books.length+items.length>1500||categories.length+groups.length>256;
 const scope=$('importArea').value==='public'?'公开导航':'私密书签';
 importSummary.textContent=scope+' · '+items.length+' 项 · 新建 '+groups.length+' 类 · 重复 '+duplicates+' · 跳过 '+ignored+
  (full?' · 超出 1500 个网站或 256 个分类的上限':'');
 $('applyImport').disabled=!items.length||full;
 return {items,groups}
}
function previewImport(){
 if(!importSource)return;
 if(importPlan)for(const row of importPlan.result){
  if(row.selected)importSource.excluded.delete(row.item.url);
  else importSource.excluded.add(row.item.url)
 }
 importPlan=planImport(importSource,$('importArea').value==='private');
 const fragment=document.createDocumentFragment();
 for(const row of importPlan.result){
  const label=document.createElement('label'),check=document.createElement('input');
  row.selected=!importSource.excluded.has(row.item.url);
  check.type='checkbox';check.checked=row.selected;
  check.onchange=()=>{row.selected=check.checked;importSelection()};
  label.append(check,adminNode('span',row.item.title),adminNode('small',row.item.group+' · '+row.host));
  label.title=row.item.url;fragment.append(label)
 }
 importPreview.replaceChildren(fragment);importSelection()
}
$('importArea').onchange=previewImport;
importFile.onchange=async()=>{
 const file=importFile.files[0];if(!file)return;
 const ticket=++importRead;
 importFile.value='';importPlan=importSource=null;importPreview.replaceChildren();$('applyImport').disabled=true;
 if(file.size>16*1024*1024){importSummary.textContent='文件超过 16 MB，请分批导入。';return}
 importSummary.textContent='正在读取…';
 try{
  const html=await file.text();
  if(ticket!==importRead)return;
  const source=browserBookmarks(html);
  if(source.entries.length>10000){importSummary.textContent='文件超过一万项，请分批导入。';return}
  importSource={...source,excluded:new Set()};previewImport()
 }catch{if(ticket===importRead)importSummary.textContent='无法读取文件，请检查书签格式。'}
};
$('applyImport').onclick=async()=>{
 if(!revision||writing||!importPlan)return;
 const {items,groups}=importSelection();
 if($('applyImport').disabled)return;
 const ticket=catalogRead;
 writing=true;$('settingsMenu').inert=true;importSummary.textContent='正在导入…';
 try{
  await fetchJSON('/api/bookmarks',{method:'POST',headers:{'Content-Type':'application/json','If-Match':revision},
   body:JSON.stringify({items:books.concat(items),groups:categories.concat(groups)})});
  if(ticket!==catalogRead)return;
  $('filterBook').value='';await readBooks();loadDirectLinks();
  if(revision)$('catalogMessage').textContent='已导入 '+items.length+' 个网站'
 }catch(e){
  if(ticket===catalogRead)importSummary.textContent=e.status===409?'网站已变化，请重新打开设置。':e.status===413?'书签数据超过 2 MB，请分批导入。':'导入失败，请检查网址与分类。'
 }finally{writing=false;$('settingsMenu').inert=false}
};
