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
 const labels={douyin:'抖音',weibo:'微博',zhihu:'知乎',bilibili:'B站',hupu:'虎扑',ithome:'IT之家',smzdm:'什么值得买'};
 function close(){
  current='';serial++;clearTimeout(retryTimer);pane.hidden=true;$('costAdd').hidden=true;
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
 const ranks=$('trendResults'),filterBox=$('trendFilter'),retry=$('trendRetry'),official=$('trendOfficial');
 const origins={douyin:'https://www.douyin.com/hot',weibo:'https://s.weibo.com/top/summary',zhihu:'https://www.zhihu.com/hot',bilibili:'https://www.bilibili.com/v/popular/all',
  hupu:'https://bbs.hupu.com/all-gambia',ithome:'https://m.ithome.com/rankm/',smzdm:'https://www.smzdm.com/top/'};
 function rankingName(group){
  if(group?.source==='hupu')return '步行街';
  if(group?.source==='ithome')return '日榜';
  if(group?.source==='smzdm')return group.items[0].url.startsWith('https://post.smzdm.com/')?'今日热文':'好价热榜';
  return ''
 }
 let feedInfo={},busy=false,feedError='',retryTimer;
 function showRetry(){
  clearTimeout(retryTimer);
  if(retry.hidden||current!=='trends')return;
  const deadlines=feed.filter(g=>(!platform||g.source===platform)&&(!g.items?.length||g.stale)).map(g=>g.retryAt||0);
  const wait=deadlines.length?Math.ceil((Math.min(...deadlines)-Date.now())/1000):0;
  retry.disabled=wait>0;
  retry.textContent=wait>0?wait+' 秒后可重试':platform?'重试':'重试未加载项';
  if(wait>0)retryTimer=setTimeout(showRetry,1000)
 }
 function renderTrends(){
  const before=ranks.scrollTop;ranks.replaceChildren();
  const filter=filterBox.value.toLowerCase().trim().split(/[\s,，]+/).filter(Boolean);
  for(const b of $('trendTabs').children)b.setAttribute('aria-pressed',String(b.dataset.source===platform));
  const selected=feed.filter(g=>!platform||platform===g.source);
  const loaded=selected.filter(g=>g.items?.length);
  const seen=new Set();
  for(let i=0;i<30;i++)for(const g of loaded){
   const item=g.items[i];
   if(!item||seen.has(item.title)||filter.some(k=>!item.title.toLowerCase().includes(k)))continue;
   seen.add(item.title);
   const a=adminNode('a','','headline');
   a.href=item.url;a.target='_blank';a.rel='noopener noreferrer';a.title=item.title;
   const kind=rankingName(g);
   if(kind)a.title=kind+' · '+a.title;
   a.append(adminNode('small',String(i+1)),adminNode('span',item.title),adminNode('small',labels[g.source]));
   ranks.append(a)
  }
  ranks.scrollTop=before;
  const stale=selected.some(g=>g.stale),missing=selected.filter(g=>!g.items?.length&&!g.pending);
  const time=platform?selected[0]?.updated:feedInfo.updated;
  const stamp=time?new Date(time).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit'}):'';
  info.textContent=[platform&&rankingName(loaded[0]),stamp,stale?'缓存':'',busy?'更新中':missing.length&&loaded.length?missing.map(g=>labels[g.source]).join('、')+'暂不可用':''].filter(Boolean).join(' · ');
  retry.hidden=busy||!(feedError||stale||missing.length||!loaded.length);
  showRetry();
  msg.textContent=feedError||(!loaded.length?(busy?'正在获取热榜…':'暂未获取到榜单，稍后可重试。'):seen.size?'':'没有匹配的热点');
  official.replaceChildren();
  if(!busy&&!loaded.length){
   for(const source of platform?[platform]:Object.keys(labels)){
    const link=adminNode('a',labels[source]+' ↗');link.href=origins[source];link.rel='noopener noreferrer';link.target='_blank';
    official.append(link)
   }
  }
 }
 filterBox.oninput=()=>{ranks.scrollTop=0;renderTrends()};
 function buildTabs(){
  const root=$('trendTabs');root.replaceChildren();
  for(const source of ['',...Object.keys(labels)]){
   const tab=adminAction(labels[source]||'综合',()=>{platform=source;ranks.scrollTop=0;renderTrends()});
   tab.dataset.source=source;root.append(tab)
  }
 }
 async function trends(ticket,source){
  const initial=source===undefined;
  if(initial){
   feed=[];feedInfo={};platform='';filterBox.value='';ranks.scrollTop=0;buildTabs()
  }
  const url='/api/trends'+(source?'?source='+encodeURIComponent(source):'');
  busy=true;feedError='';renderTrends();
  try{
   for(let pass=0;pass<2;pass++){
    const data=await fetchJSON(url+(pass?(source?'&':'?')+'wait=1':''));
    if(ticket!==serial)return;
    if(!Array.isArray(data.groups))throw Error();
    feedInfo=data;
    feed=Object.keys(labels).map(key=>data.groups.find(g=>g?.source===key)||{source:key,items:[]});
    for(const g of feed)if(g.retry)g.retryAt=Date.now()+g.retry*1000;
    if(!data.pending)break;
    renderTrends()
   }
  }catch(e){
   if(ticket!==serial)return;
   feedError=e.status===401?'登录已过期':e.status===404?'请刷新书签页后重试':e.status?'热榜请求失败（HTTP '+e.status+'）':'热榜连接失败，请稍后重试'
  }finally{
   if(ticket===serial){busy=false;renderTrends()}
  }
 }
 retry.onclick=()=>{if(!busy&&current==='trends')trends(serial,platform)};
 function amount(cents){
  return (cents/100).toLocaleString('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2})
 }
 function dueLabel(date,today){
  if(!date)return ['未设置续费日',''];
  const days=(Date.parse(date)-Date.UTC(today.getFullYear(),today.getMonth(),today.getDate()))/86400000;
  const short=date.slice(5).replace('-','月')+'日';
  return [date.slice(0,4)===String(today.getFullYear())?short:date,days===0?'今天续费':days===1?'明天续费':days<=7?days+' 天后续费':'']
 }
 const addCost=$('costAdd'),form=$('costForm'),list=$('costRows'),totals=$('costTotals'),del=$('costDelete');
 function showRows(){
  const today=new Date();
  list.replaceChildren();totals.replaceChildren();totals.hidden=!rows.length;
  info.textContent=rows.length?rows.length+' 项':'';
  for(const t of expenseSummary(rows)){
   const block=adminNode('div','','cost-total');
   for(const [label,cents] of [['月均',t.month],['全年',t.year]]){
    const cell=adminNode('div');
    cell.append(adminNode('small',label+' · '+t.currency),adminNode('strong',amount(cents)));
    block.append(cell)
   }
   totals.append(block)
  }
  if(!rows.length)list.append(adminNode('span','暂时没有订阅','cost-empty'));
  rows.map((r,i)=>({r,i,due:nextCycle(r.due,r.months,today)}))
   .sort((a,b)=>a.due===b.due?0:!a.due?1:!b.due?-1:a.due.localeCompare(b.due))
   .forEach(({r,i,due})=>{
    const row=adminNode('div','','cost-row'),name=adminNode('div','','cost-name');
    const icon=adminNode('span',Array.from(r.name.trim())[0]?.toUpperCase()||'·','cost-icon');
    icon.setAttribute('aria-hidden','true');
    const [date,soon]=dueLabel(due,today),detail=adminNode('small',due?'下次 '+date:date);
    if(soon)detail.append(adminNode('em',soon));
    name.append(adminNode('b',r.name),detail);
    const price=adminNode('div','','cost-price');
    price.append(adminNode('b',r.currency+' '+amount(r.cents)),adminNode('small',({1:'每月',3:'每季',6:'每半年',12:'每年'})[r.months]));
    const modify=adminAction('编辑',()=>edit(i));modify.setAttribute('aria-label','编辑 '+r.name);
    row.append(icon,name,price,modify);list.append(row)
   });
  cancelEdit()
 }
 function confirmDelete(value){
  $('costFields').hidden=value;$('costButtons').hidden=value;$('deleteCostLine').hidden=!value;
  if(value){
   $('deleteCostLabel').textContent='删除“'+rows[editing].name+'”？';
   $('keepCost').focus()
  }
 }
 function cancelEdit(){
  form.hidden=true;form.reset();editing=-1;confirmDelete(false);
  list.hidden=false;addCost.hidden=rows.length>=128;msg.textContent=''
 }
 function edit(i){
  const r=rows[i];editing=i;
  form.hidden=false;addCost.hidden=list.hidden=true;msg.textContent='';
  $('costEditTitle').textContent=r?'编辑订阅':'新增订阅';del.hidden=!r;
  $('costName').value=r?.name||'';$('costCurrency').value=r?.currency||'CNY';
  $('costPrice').value=r?(r.cents/100).toFixed(2):'';$('costMonths').value=String(r?.months||1);
  $('costDue').value=r?.due||'';$('costName').focus()
 }
 del.onclick=()=>{if(editing>=0)confirmDelete(true)};
 $('keepCost').onclick=()=>{confirmDelete(false);del.focus()};
 $('removeCost').onclick=()=>{if(editing>=0)save(rows.filter((_,i)=>i!==editing))};
 async function costs(ticket){
  list.replaceChildren();totals.replaceChildren();form.hidden=true;
  const data=await fetchJSON('/api/subscriptions');
  if(ticket!==serial)return;
  revision=data.revision;rows=data.items||[];showRows()
 }
 async function save(next){
  if(saving)return;
  saving=true;const ticket=serial;
  msg.textContent='保存中…';$('costPane').inert=true;
  try{
   const data=await fetchJSON('/api/subscriptions',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({items:next,revision})});
   if(ticket!==serial)return;
   rows=data.items||[];revision=data.revision;showRows()
  }catch(e){if(ticket===serial)msg.textContent=e.status===409?'其他页面已修改，请收起后重新打开。':'保存失败，请检查金额和名称。'}
  finally{saving=false;$('costPane').inert=false}
 }
 addCost.onclick=()=>edit(-1);$('costCancel').onclick=cancelEdit;
 form.onsubmit=e=>{
  e.preventDefault();
  if(!$('deleteCostLine').hidden)return;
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
    if(value.stale&&value.updated)item.firstChild.textContent=title+' · 缓存 '+new Date(value.updated).toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit'});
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
