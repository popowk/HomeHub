// Keep a calendar anchor when a shorter month clips the renewal date.
function nextCycle(due,months,today=new Date()){
 if(!due)return '';
 const [y,m,d]=due.split('-').map(Number),year=today.getFullYear(),month=today.getMonth();
 let n=Math.max(0,Math.floor(((year-y)*12+month-m+1)/months));
 for(let i=0;i<2;i++,n++){
  const index=m-1+n*months;
  const date=new Date(y,index,Math.min(d,new Date(y,index+1,0).getDate()));
  if(date>=new Date(year,month,today.getDate()))
   return [date.getFullYear(),String(date.getMonth()+1).padStart(2,'0'),String(date.getDate()).padStart(2,'0')].join('-')
 }
 return ''
}
function expenseSummary(rows){
 const totals=new Map();
 for(const r of rows)totals.set(r.currency,(totals.get(r.currency)||0)+r.cents*(12/r.months));
 return [...totals].map(([currency,year])=>({currency,year,month:Math.round(year/12)}))
}
const toolsPanel=(()=>{
 const pane=$('utilityShelf'),info=$('toolInfo'),msg=$('toolMessage');
 const tabs={trends:['全网热榜','trendPane'],costs:['订阅费用','costPane'],network:['网络信息','networkPane']};
 let networkOnLoad,current='',serial=0,feed=[],platform='',rows=[],revision='',editing=-1,saving=false;
 const labels={douyin:'抖音',weibo:'微博',zhihu:'知乎',bilibili:'B站'};
 function close(){
  current='';serial++;pane.hidden=true;
  for(const key in tabs)$(key+'Toggle').setAttribute('aria-expanded','false')
 }
 function configure(settings){
  networkOnLoad??=!!settings.network;
  close();
  let count=0;
  for(const key in tabs){
   $(key+'Toggle').hidden=!settings[key];if(settings[key])count++
  }
  $('toolTabs').hidden=!count;
  if(!settings.costs){rows=[];revision='';$('costRows').replaceChildren();$('costTotals').replaceChildren();$('costForm').reset()}
  if(!settings.network)$('exitGrid').replaceChildren();
  return !!count
 }
 function renderTrends(){
  const results=$('trendResults');results.replaceChildren();
  const filter=$('trendFilter').value.toLowerCase().trim().split(/[\s,，]+/).filter(Boolean);
  for(const b of $('trendTabs').children)b.setAttribute('aria-pressed',String(b.dataset.source===platform));
  const selected=feed.filter(group=>!platform||platform===group.source);
  // Interleave by rank so a single source never fills the first page.
  const seen=new Set();
  for(let i=0;i<30;i++)for(const g of selected){
   const item=g.items?.[i];if(!item||seen.has(item.title)||filter.some(k=>!item.title.toLowerCase().includes(k)))continue;
   seen.add(item.title);
   const a=adminNode('a','','headline');
   a.href=item.url;a.target='_blank';a.rel='noopener noreferrer';
   a.append(adminNode('small',String(i+1)),adminNode('span',item.title),adminNode('small',labels[g.source]));
   results.append(a)
  }
  msg.textContent=seen.size?'':'没有匹配的热点'
 }
 $('trendFilter').oninput=renderTrends;
 async function trends(ticket){
  $('trendResults').replaceChildren();$('trendTabs').replaceChildren();$('trendFilter').value='';
  const data=await fetchJSON('/api/trends');
  if(ticket!==serial)return;
  feed=data.groups;platform='';
  const missing=feed.filter(g=>!g.items?.length).map(g=>labels[g.source]);
  info.textContent=(data.stale?'缓存 · ':'')+new Date(data.updated).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit'})+(missing.length?' · '+missing.join('、')+'暂不可用':'');
  for(const source of ['',...feed.filter(g=>g.items?.length).map(g=>g.source)]){
   const tab=adminAction(labels[source]||'综合',()=>{platform=source;renderTrends()});
   tab.dataset.source=source;$('trendTabs').append(tab)
  }
  renderTrends()
 }
 function money(cents,currency){
  return currency+' '+(cents/100).toLocaleString('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2})
 }
 function showRows(){
  const list=$('costRows'),totals=$('costTotals');
  list.replaceChildren();totals.replaceChildren();
  info.textContent=rows.length+' 项';
  for(const t of expenseSummary(rows)){
   const block=adminNode('div','','cost-total');
   block.append(adminNode('small','月均'),adminNode('strong',money(t.month,t.currency)),adminNode('small','全年'),adminNode('b',money(t.year,t.currency)));
   totals.append(block)
  }
  if(!rows.length)list.append(adminNode('span','还没有订阅，添加一笔后会按币种分别汇总。'));
  rows.map((r,i)=>({r,i,due:nextCycle(r.due,r.months)}))
   .sort((a,b)=>(a.due||'~').localeCompare(b.due||'~')).forEach(({r,i,due})=>{
    const row=adminNode('div','','cost-row'),name=adminNode('span','');
    name.append(adminNode('b',r.name),adminNode('small',due?'下次 '+due:'未设续费日'));
    const price=money(r.cents,r.currency)+' / '+({1:'月',3:'季',6:'半年',12:'年'})[r.months];
    row.append(name,adminNode('span',price),adminAction('编辑',()=>edit(i)),adminAction('删除',()=>{
     if(!saving&&confirm('删除订阅“'+r.name+'”？'))save(rows.filter((_,j)=>i!==j))
    },'danger'));
    list.append(row)
   });
  cancelEdit()
 }
 function cancelEdit(){
  $('costForm').hidden=true;$('costForm').reset();editing=-1;
  $('costAdd').hidden=rows.length>=128;$('costRows').inert=false
 }
 function edit(i){
  const r=rows[i];editing=i;
  $('costForm').hidden=false;$('costAdd').hidden=true;$('costRows').inert=true;
  $('costName').value=r?.name||'';$('costCurrency').value=r?.currency||'CNY';
  $('costPrice').value=r?(r.cents/100).toFixed(2):'';$('costMonths').value=String(r?.months||1);
  $('costDue').value=r?.due||'';$('costName').focus()
 }
 async function costs(ticket){
  $('costRows').replaceChildren();$('costTotals').replaceChildren();$('costAdd').hidden=$('costForm').hidden=true;
  const data=await fetchJSON('/api/subscriptions');
  if(ticket!==serial)return;
  revision=data.revision;rows=data.items||[];msg.textContent='';showRows()
 }
 async function save(next){
  if(saving)return;
  saving=true;const ticket=serial;
  msg.textContent='保存中…';$('costPane').inert=true;
  try{
   const data=await fetchJSON('/api/subscriptions',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({items:next,revision})});
   if(ticket!==serial)return;
   rows=data.items||[];revision=data.revision;msg.textContent='';showRows()
  }catch(e){if(ticket===serial)msg.textContent=e.status===409?'其他页面已修改，请收起后重新打开。':'保存失败，请检查金额和名称。'}
  finally{saving=false;$('costPane').inert=false}
 }
 $('costAdd').onclick=()=>edit(-1);$('costCancel').onclick=cancelEdit;
 $('costForm').onsubmit=e=>{
  e.preventDefault();
  const name=$('costName').value.trim(),cents=Math.round($('costPrice').valueAsNumber*100);
  if(!name||!Number.isSafeInteger(cents)||cents<1){msg.textContent='请检查名称和金额';return}
  const next=rows.slice();
  next[editing<0?next.length:editing]={name,cents,currency:$('costCurrency').value,months:+$('costMonths').value,due:$('costDue').value};
  save(next)
 };
 async function browserExit(){
  const controller=new AbortController(),timer=setTimeout(()=>controller.abort(),4500);
  try{
   const res=await fetch('https://ipinfo.io/json',{cache:'no-store',redirect:'error',referrerPolicy:'no-referrer',credentials:'omit',signal:controller.signal});
   if(!res.ok)throw Error();
   const data=await res.json();if(!data.ip)throw Error();
   return data
  }finally{clearTimeout(timer)}
 }
 async function ping(){
  const start=performance.now();
  const response=await fetch('/healthz',{cache:'no-store',credentials:'omit',redirect:'error',signal:AbortSignal.timeout(4500)});
  if(!response.ok)throw Error();
  return {ip:Math.round(performance.now()-start)+' ms',city:'到 HomeHub 的 HTTP 往返时间'}
 }
 async function network(ticket){
  const grid=$('exitGrid');grid.replaceChildren();msg.textContent='';
  const jobs=[['HomeHub 出口',()=>fetchJSON('/api/network')],['访问延迟',ping]];
  if(!nativePanel){
   if(networkOnLoad)jobs.unshift(['浏览器出口',browserExit]);
   else msg.textContent='首次开启后请刷新书签页，以允许浏览器查询出口 IP。'
  }
  $('networkRetry').disabled=true;
  await Promise.all(jobs.map(async ([title,get])=>{
   const item=adminNode('div','','net-item'),ip=adminNode('b','检测中…'),area=adminNode('small','');
   item.append(adminNode('small',title),ip,area);grid.append(item);
   try{
    const value=await get();
    if(ticket!==serial)return;
    ip.textContent=value.ip;
    area.textContent=[...new Set([value.country,value.region,value.city,value.org].filter(Boolean))].join(' · ')
   }catch{ip.textContent='暂不可用';area.textContent='可稍后重试'}
  }));
  if(ticket===serial)$('networkRetry').disabled=false
 }
 async function open(key){
  if(current===key||saving){if(!saving)close();return}
  if(!$('monthPanel').hidden)$('calendarToggle').click();
  close();current=key;const ticket=serial;
  pane.hidden=false;$(key+'Toggle').setAttribute('aria-expanded','true');
  $('toolTitle').textContent=tabs[key][0];info.textContent='';msg.textContent='加载中…';
  for(const k in tabs)$(tabs[k][1]).hidden=k!==key;
  try{await ({trends,network,costs})[key](ticket)}
  catch(e){if(ticket===serial)msg.textContent=e.status===401?'登录已过期':e.status===404?'请刷新书签页后重试':'暂时无法读取，请稍后重试'}
 }
 $('networkRetry').onclick=()=>{if(!saving){close();open('network')}};
 $('toolClose').onclick=close;
 $('calendarToggle').addEventListener('click',close);
 for(const key in tabs)$(key+'Toggle').onclick=()=>open(key);
 return {configure,close}
})();
