// Isolated control-panel fixture; no LAN, real account, or update request.
const fs=require('node:fs');
const path=require('node:path');
const assert=require('node:assert/strict');
const read=file=>fs.readFileSync(path.join(__dirname,'../cmd/homehub',file),'utf8');
const html=require('./hub-page.cjs');

async function checkConnectionReport(page){
 let reply={status:404,duration_ms:12,timings:{tcp_ms:0,tls_ms:7,http_ms:5}};
 const handler=route=>{
  assert.equal(route.request().method(),'POST');
  assert.deepEqual(route.request().postDataJSON(),{id:'nas'});
  return route.fulfill({json:{service:'nas',...reply}})
 };
 await page.route('**/api/probe',handler);
 const dialog=page.locator('#probeDialog'),advice=page.locator('#probeAdvice');
 const retry=page.locator('#probeRetry');
 const state=page.locator('[data-status-id=nas]');
 await page.evaluate(()=>{
  const old=statusMap.get('nas');
  const probe={error:'tls_certificate',error_stage:'tls_handshake',tls_problem:'address_mismatch'};
  statusMap.set('nas',{state:'unreachable',probe});paintStatus();
  const tile=document.querySelector('[data-status-id=nas]');
  if(tile.dataset.state!=='tcp'||tile.textContent!=='已连通')throw Error('certificate notice');
  for(const reason of ['untrusted_issuer','certificate_time','other']){
   probe.tls_problem=reason;paintStatus();
   if(tile.textContent!=='已连通'||!tile.title.includes('网页未验证'))throw Error('TCP label '+reason)
  }
  probe.tls_problem='pin_mismatch';paintStatus();
  if(tile.dataset.state!=='unreachable')throw Error('pin change must remain visible');
  statusMap.set('nas',old);paintStatus()
 });
 await state.click();
 await advice.filter({hasText:'已连通，未找到页面'}).waitFor();
 assert.deepEqual(await page.locator('.probe-steps b').allTextContents(),['已建立','已完成','HTTP 404']);
 assert.match(await advice.textContent(),/<1 ms/);
 assert.equal(await page.locator('#probeResult').isVisible(),false);
 await page.locator('#probeDetails summary').click();
 assert.equal(JSON.parse(await page.locator('#probeResult').textContent()).status,404);
 await page.locator('#probeCopy').click();
 await page.locator('#probeCopyText').waitFor();
 const summary=await page.locator('#probeCopyText').inputValue();
 assert.match(summary,/HTTP 404/);assert.doesNotMatch(summary,/192\.168|nas|https?:/i);
 reply={error:'tls_certificate',error_stage:'tls_handshake',tls_problem:'untrusted_issuer',duration_ms:8,timings:{tcp_ms:1,tls_ms:7}};
 await retry.click();
 await advice.filter({hasText:'TCP 已连通'}).waitFor();
 assert.deepEqual(await page.locator('.probe-steps b').allTextContents(),['已建立','未通过验证','未执行']);
 assert.equal(await page.locator('#probeCertificate').isVisible(),false);
 await page.locator('#probeDetails summary').click();
 await page.locator('#probeCertificate').filter({hasText:'设备证书颁发者不受信任'}).waitFor();
 reply={...reply,tls_problem:'pin_mismatch'};
 await retry.click();
 await advice.filter({hasText:'设备证书指纹不匹配'}).waitFor();
 assert.deepEqual(await page.locator('.probe-steps b').allTextContents(),['已建立','证书异常','未执行']);
 assert.equal(await page.locator('#probeResult').isVisible(),false);
 assert.equal(await page.locator('#probeCopyText').inputValue(),'');
 reply={error:'timeout',error_stage:'tcp_connect',duration_ms:4000,timings:{tcp_ms:4000},route:{selection:'selected',target_relation:'outside_source_subnet'}};
 await retry.click();
 await advice.filter({hasText:'跨网段'}).waitFor();
 assert.deepEqual(await page.locator('.probe-steps b').allTextContents(),['超时','未执行','未执行']);
 for(const width of [320,390]){
  await page.setViewportSize({width,height:780});
  assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1&&el.getBoundingClientRect().width<=innerWidth),'connection report fits')
 }
 reply={status:200,compatibility:{sample_incomplete:true}};
 await retry.click();
 await advice.filter({hasText:'网页采样未完成'}).waitFor();
 assert.doesNotMatch(await advice.textContent(),/undefined|NaN|超时/);
 reply={service:'old',status:200};
 await retry.click();
 await advice.filter({hasText:'检测结果不完整'}).waitFor();
 assert.equal(await page.locator('#probeResult').textContent(),'');
 assert.equal(await page.locator('#probeCopy').isVisible(),false);
 await page.keyboard.press('Escape');
 await dialog.waitFor({state:'hidden'});
 // Compact cards still have a reachable target separate from the stretched link.
 const compact=await page.locator('body').getAttribute('data-compact');
 await page.evaluate(()=>document.body.dataset.compact='true');
 reply={status:200,duration_ms:4,timings:{tcp_ms:1,tls_ms:2,http_ms:1}};
 for(const width of [320,1024]){
  await page.setViewportSize({width,height:780});
  const box=await state.boundingBox();
  assert.ok(box&&box.width>=30&&box.height>=30,'compact connection test hit area');
  assert.equal(await state.evaluate(el=>getComputedStyle(el).fontSize),'0px');
  assert.ok(await state.evaluate(el=>el.parentElement.scrollWidth<=el.parentElement.clientWidth+6));
  await state.click();
  await advice.filter({hasText:'设备响应正常'}).waitFor();
  await page.locator('#probeClose').click()
 }
 await page.evaluate(value=>{
  if(value===null)delete document.body.dataset.compact;else document.body.dataset.compact=value
 },compact);
 await page.setViewportSize({width:390,height:780});
 await page.unroute('**/api/probe',handler)
}

async function checkSettings(browser){
 const origin='http://homehub-fixture.test',ctx=await browser.newContext({viewport:{width:390,height:780}});
 const page=await ctx.newPage();page.setDefaultTimeout(5000);
 const pageErrors=[];page.on('pageerror',e=>pageErrors.push(e.message));
 let policyHours=12,firstHub=true,ledger=[],trends=0;
 let supported=true,totp=true,reply='invalid_credentials',securityStatus=200,entryReads=0;
 const box={id:'nas',name:'NAS',mode:'adapt',url:'https://192.168.240.5'};
 let config=[box,{...box,id:'direct',name:'LAN',mode:'direct'}],accounts=[],blockedStatus=0;
 const configWrites=[],catalogWrites=[];
 let serviceVersion='a'.repeat(64),raceAccount=false,linkReads=0;
 let reads=0,conflict=false,dailyChecks=false,snapshot=null,deviceChanged=false;
 let catalog={revision:'fixture',groups:[],items:[]},site={title:'我的导航',hubTitle:'HomeHub'};
 let policy={clock:'08:00',frequency:'daily',keep:15};
 const deleted=new Set();
 let cleaned=false;
 const logTime='2026-12-30T01:00:00Z';
 const eventFixture=[
  ...Array.from({length:70},()=>({time:logTime,kind:'proxy_response',status:200})),
  {time:logTime,kind:'monitor_state',detail:'unreachable:connection_refused;stage=tcp_connect'},
  {time:logTime,kind:'origin_rejected',status:403,detail:'cross_site'},
  {time:logTime,kind:'auth_request_rejected',status:403,detail:'cross_site;scope=other;method=GET;site=cross-site;dest=image'},
  {time:logTime,kind:'browser_api_error',status:503,detail:'http;area=weather'}
 ];
 let runtime={monitor_enabled:true,monitor_seconds:60,verbose_proxy:false},writes=[];
 await ctx.route('**/*',async route=>{
  const request=route.request(),u=new URL(request.url()),method=request.method();
  assert.equal(u.origin,origin,'fixture must not contact any other origin');
  if(u.pathname==='/')return route.fulfill({contentType:'text/html; charset=utf-8',body:html});
  if(u.pathname==='/ddns/')return route.fulfill({contentType:'text/html',body:`<title>DDNS</title><style>.col-form-label{width:10px}</style>
   <style>.col-md-6{max-width:50%}.offset-md-3{margin-left:25%}</style>
   <main><div class="row"><div class="col-md-6 offset-md-3"><form id="formDnsConf"></form></div></div></main>
   <div class="row"><div><form id="login"><div class="portlet"><div class="portlet__body">
   <div class="row form-group"><label class="col-form-label" for="Username">用户名</label><div><input id="Username" class="form-control"></div></div>
   <button class="login_btn">Provider</button></div></div></form></div></div>`});
  if(u.pathname==='/login')return route.fulfill({contentType:'text/html; charset=utf-8',body:'<title>登录</title>登录'});
  if(u.pathname==='/api/security/password'){
   assert.equal(method,'POST');assert.equal(u.search,'');assert.match(request.headers()['content-type'],/application\/json/);
   writes.push(request.postDataJSON());
   if(reply==='ok')return route.fulfill({json:{}});
   const status=reply==='changed_storage_warning'?500:reply==='unsupported'?409:reply==='limited'?429:reply==='new_password_too_long'?400:401;
   const code=['changed_storage_warning','invalid_credentials','new_password_too_long'].includes(reply)?reply:'';
   return route.fulfill({status,headers:code?{'X-HomeHub-Password-Reason':code}:{},body:'fixture-only'});
  }
  if(u.pathname==='/api/security/session'){
   assert.equal(method,'POST');policyHours=request.postDataJSON().hours;
   return route.fulfill({json:{hours:policyHours}})
  }
  if(u.pathname==='/api/security')return route.fulfill({status:securityStatus,json:{web_password_supported:supported,totp_enabled:totp,active_sessions:2,session_lifetime_hours:policyHours,persistent_sessions:true}});
  if(u.pathname==='/api/runtime'){
   if(method==='POST')runtime=request.postDataJSON();
   return route.fulfill({json:runtime});
  }
  if(u.pathname==='/api/trends'){
   trends++;
   if(trends===1)return route.fulfill({json:{pending:true,updated:new Date().toISOString(),groups:[{source:'douyin',items:[{title:'新相机',url:'https://www.douyin.com/search/test'}]},{source:'weibo',pending:true,items:null}]}});
   if(trends===2)assert.equal(u.searchParams.get('wait'),'1');
   if(trends===3)assert.equal(u.searchParams.get('source'),'zhihu');
   return route.fulfill({json:{updated:new Date().toISOString(),groups:[{source:'douyin',items:[{title:'新相机',url:'https://www.douyin.com/search/test'}]},{source:'weibo',items:[{title:'摄影',url:'https://s.weibo.com/weibo?q=test'}]},{source:'zhihu',items:trends>2?[{title:'相机镜头',url:'https://www.zhihu.com/question/1'}]:null},
    {source:'hupu',items:[{title:'步行街新帖',url:'https://bbs.hupu.com/123.html'}]},
    {source:'ithome',items:[{title:'电脑新品',url:'https://www.ithome.com/1/011/111.htm'}]},
    {source:'smzdm',items:[{title:'硬盘行情',url:'https://post.smzdm.com/p/test/'}]}]}})
  }
  if(u.pathname==='/api/subscriptions'){
   if(method==='POST')ledger=request.postDataJSON().items;
   return route.fulfill({json:{items:ledger,revision:'test'}})
  }
  if(u.pathname==='/api/external-entry'){entryReads++;return route.fulfill({json:{settings:{origin:'',proxy_ip:''},totp_required:totp}})}
  if(u.pathname==='/api/device-login'){
   const data=request.postDataJSON();
   assert.ok(!('url' in data));
   if(request.headers()['x-homehub-services-revision']!==serviceVersion)return route.fulfill({status:412,body:''});
   if(raceAccount){
    raceAccount=false;
    config.push({id:'camera',name:'New camera',mode:'direct',url:'http://10.1.1.6/'});
    serviceVersion='f'.repeat(64);
    return route.fulfill({status:503,body:'fixture interrupted'})
   }
   accounts.push(data);return route.fulfill({json:{}})
  }
  if(u.pathname==='/api/config'&&method==='POST'){
   assert.equal(request.headers()['x-homehub-services-revision'],serviceVersion);
   const rows=request.postDataJSON();configWrites.push(rows);
   if(blockedStatus)return route.fulfill({status:blockedStatus,contentType:'text/html; charset=utf-8',body:'<!doctype html><title>网站防火墙</title><p>blocked fixture</p>'});
   config=rows.map(({keep_url,...s})=>keep_url?{...s,url:config.find(o=>o.id===s.id).url}:s);
   serviceVersion=String(configWrites.length).repeat(64);
   return route.fulfill({headers:{'X-HomeHub-Services-Revision':serviceVersion},json:{}})
  }
  if(u.pathname==='/api/history/settings'){
   assert.equal(method,'POST');
   assert.equal(request.headers()['if-match'],'policy1');
   policy=request.postDataJSON();
   return route.fulfill({json:{settings:policy,revision:'policy1'}})
  }
  if(u.pathname==='/api/history'){
   assert.equal(u.search,'');
   if(method==='GET'){
    const items=snapshot?[{reason:'manual',created:'2026-12-20T01:00:00Z',id:'one',size:13200,token:'item1'}]:[];
    const legacy=cleaned?[]:[{reason:'change',created:'2026-12-19T01:00:00Z',id:'old-two',size:3300,legacy:['services'],token:'old1'}];
    return route.fulfill({json:{policy:{settings:policy,revision:'policy1'},items,legacy,legacyRevision:'all1'}})
   }
   const {action,id}=request.postDataJSON();
   if(action==='backup'){
    assert.equal(id,'');snapshot=structuredClone(catalog);deleted.clear();
    return route.fulfill({json:{}})
   }
   if(action==='cleanup'){
    assert.equal(id,'old-all');assert.equal(request.headers()['if-match'],'all1');assert.ok(snapshot);
    cleaned=true;return route.fulfill({json:{removed:1}})
   }
   assert.equal(id,'one');
   if(action==='delete'){
    assert.equal(request.headers()['if-match'],'item1');
    deleted.add(id);snapshot=null;return route.fulfill({json:{}})
   }
   if(action==='preview'){
    const changes=deviceChanged?['设备 移除 1','日志期限变化']:JSON.stringify(snapshot)!==JSON.stringify(catalog)?['网站 修改 1']:[];
    return route.fulfill({json:{changes,revision:'review1'}})
   }
   assert.equal(action,'restore');assert.equal(request.headers()['if-match'],'review1');
   catalog=structuredClone(snapshot);
   return route.fulfill({json:{}})
  }
  if(u.pathname==='/api/bookmarks/checks'){
   if(method==='POST'){
    assert.equal(request.headers()['if-match'],catalog.revision);
    dailyChecks=request.postDataJSON().action==='enable'
   }
   return route.fulfill({json:{revision:catalog.revision,eligible:2,daily:dailyChecks,running:false,checked:12345,results:{1:{state:'missing',code:410},2:{state:'restricted',code:403}}}})
  }
  if(u.pathname==='/api/bookmarks'&&method==='GET')reads++;
  if(u.pathname==='/api/bookmarks/order'){
   assert.equal(method,'POST');
   assert.equal(request.headers()['if-match'],catalog.revision);
   const {kind,from,to}=request.postDataJSON();
   if(conflict)return route.fulfill({status:409,body:''});
   const list=kind==='bookmark'?catalog.items:catalog.groups;
   list.splice(to,0,...list.splice(from,1));
   catalog.revision+='1';
   return route.fulfill({json:{revision:catalog.revision}})
  }
  if(u.pathname==='/api/direct-links')linkReads++;
  if(u.pathname==='/api/bookmarks/changes'){
   assert.equal(request.headers()['if-match'],catalog.revision);
   const change=request.postDataJSON();catalogWrites.push(change);
   for(const key of ['items','groups']){
    const rows=catalog[key];
    for(const op of change[key]){
     if(op.remove)rows[op.index]=null;
     else rows[op.index]={...rows[op.index],...op.set}
    }
    catalog[key]=rows.filter(Boolean)
   }
   catalog.revision+='1';
   const json={revision:catalog.revision};
   if(change.links)json.direct_links=catalog.groups.filter(g=>g.hub).map(g=>({Name:g.name,Items:catalog.items.filter(b=>b.group===g.name).map((b,i)=>({...b,key:'key-'+i}))}));
   return route.fulfill({json})
  }
  if(u.pathname==='/api/layout'&&method==='POST'){
   const {page,width,card,columns}=request.postDataJSON();
   site[page]={width,card,columns};return route.fulfill({json:site[page]})
  }
  if(u.pathname==='/api/weather/cities')return route.fulfill({json:[{name:'济南',latitude:36.67,longitude:117,country:'中国'}]});
  if(u.pathname==='/api/weather')return route.fulfill({json:{city:'济南',updated:new Date().toISOString(),current:{temperature_2m:9,relative_humidity_2m:56,weather_code:0,is_day:1}}});
  if(u.pathname==='/api/site-settings'&&method==='POST'){
   site={...site,...request.postDataJSON()};return route.fulfill({json:site})
  }
  const responses={'/api/notify':{enabled:true,configured:true,sent:1,failed:0,queued:0},'/api/bookmarks':catalog,'/api/direct-links':catalog.items.length?[{Name:'私密书签',Items:[{title:'My bookmark',url:catalog.items[0].url,key:'opaque-key'}]}]:[],'/api/config':{site,version:'fixture',ddns_panel:true,services:config,device_prefill:{nas:true},adaptive_proxy_status:'unknown'},'/api/status':[
    {id:'nas',state:'reachable',probe:{status:200,duration_ms:8}},
    {id:'direct',state:'restricted',probe:{status:404,duration_ms:12}}
   ],
   '/api/diagnostics':{report:{notification:{enabled:true,sent:1,failed:0,queued:0},update:{}},events:eventFixture},
   '/api/resources':{process_rss_bytes:2097152},'/api/device-metrics':{},'/api/device-metrics/settings':{},'/favicon.ico':{}};
  if(firstHub&&u.pathname==='/api/config'){
   assert.equal(request.headers()['x-homehub-view'],'hub');
   Object.assign(responses[u.pathname],{device_metrics:{nas:{state:'ok',cpu_percent:7}},device_status:responses['/api/status'],direct_links:[{Name:'First',Items:[{title:'First link',url:'https://example.org:8443/path%2Ffile?key=1&tab=2#top',key:'first'}]}]})
  }
  if(Object.hasOwn(responses,u.pathname))return route.fulfill({headers:u.pathname==='/api/config'?{'X-HomeHub-Services-Revision':serviceVersion}:{},json:responses[u.pathname]});
  return route.fulfill({status:404,body:'unknown fixture path'});
 });
 const atSettings=async()=>{await page.getByRole('button',{name:'设置',exact:true}).click();await page.locator('#settingsMenu').waitFor()};
 const showPass=async()=>{if(!await page.locator('#securityPage').isVisible())await page.locator('#menuSecurity').click();await page.getByText('修改登录密码',{exact:true}).click()};
 const fill=async (repeat='fixture-new',otp='123456')=>{
  await page.getByLabel('当前密码',{exact:true}).fill('fixture-old');
  await page.getByLabel('新密码',{exact:true}).fill('fixture-new');
  await page.getByLabel('确认新密码',{exact:true}).fill(repeat);
  if(totp)await page.locator('#passwordOTP').fill(otp);
 };
 const save=()=>page.getByRole('button',{name:'保存新密码'}).click();
 try{
  await page.addInitScript(()=>{
   new MutationObserver((_,observer)=>{
    if(document.querySelector('.service-tile')&&!document.querySelector('#overview').hidden){
     window.firstHubView=[document.querySelector('#directLinks b')?.textContent,document.querySelector('[data-status-id=direct]')?.textContent];
     observer.disconnect()
    }
   }).observe(document,{subtree:true,childList:true,attributes:true})
  });
  await page.goto(origin);
  const hub=page.locator('#overview'),tiles=page.locator('.service-tile:visible');
  const restricted=page.locator('[data-status-id=direct]');
  await restricted.filter({hasText:'探测 404'}).waitFor();
  assert.deepEqual(await page.evaluate(()=>window.firstHubView),['First link','探测 404']);
  assert.match(await page.locator('[data-metrics-id=nas]').textContent(),/CPU 7.0%/);
  for(const width of [320,390,430]){
   await page.setViewportSize({width,height:780});
   for(const grid of ['#cards','#directLinks']){
    assert.equal(await page.locator(grid).evaluate(el=>getComputedStyle(el).gridTemplateColumns.split(' ').length===2&&el.scrollWidth<=el.clientWidth),true);
   }
  }
  await page.setViewportSize({width:390,height:780});
  firstHub=false;
  await checkConnectionReport(page);
  assert.match(await restricted.getAttribute('title'),/HTTP 404.*12 ms/);
  assert.equal(await page.locator('#countAll').textContent(),'2');
  await page.evaluate(()=>{
   const observer=new MutationObserver(()=>{});
   observer.observe(document.querySelector('#cards'),{subtree:true,attributes:true,childList:true,characterData:true});
   paintStatus();
   const changes=observer.takeRecords().length;
   observer.disconnect();
   if(changes)throw Error('Unchanged device status rewrote '+changes+' DOM nodes');
   const old=statusMap.get('direct');
   statusMap.set('direct',{state:'reachable'});paintStatus();
   if(document.querySelector('#statusFilters').getClientRects().length)throw Error('redundant filters');
   statusMap.set('direct',old);paintStatus()
  });
  assert.equal(await page.locator('#countUnknown').isVisible(),false);
  await page.locator('#countIssue').click();
  assert.equal(await tiles.count(),1);assert.match(await tiles.textContent(),/LAN/);
  await page.locator('#countOnline').click();
  assert.equal(await tiles.count(),1);assert.match(await tiles.textContent(),/NAS/);
  await page.locator('#countAll').click();assert.equal(await tiles.count(),2);
  assert.equal(await hub.locator('#quickLink,#hubLayout,#layoutToggle').count(),0);
  await atSettings();await page.locator('#menuSite').click();
  await page.locator('#sitePanel #hubLayout').waitFor();
  for(const field of ['#daySelect','#nightSelect','#wallBlur','#siteForm [name=keywords]','#siteForm [name=description]']){
   assert.equal(await page.locator(field).isVisible(),true,field+' hidden behind extra controls')
  }
  assert.equal(await page.locator('#sitePanel details').count(),0);
  await page.locator('#cardWidth').fill('380');
  assert.equal(await hub.evaluate(el=>el.scrollWidth<=el.clientWidth),true);
  await page.setViewportSize({width:1600,height:800});
  const bodyWidth=async()=> (await page.locator('.hub-body').boundingBox()).width;
  const full=await bodyWidth();
  await page.locator('#hubWidth').fill('70');
  assert.ok(Math.abs(await bodyWidth()-full*.7)<1);
  assert.equal((await hub.boundingBox()).width,1600);
  const savedLayout=()=>page.locator('#layoutHint').filter({hasText:'已保存'}).waitFor();
  await savedLayout();
  await page.locator('#layoutPage').selectOption('nav');
  await page.locator('#cardWidth').fill('192');await savedLayout();
  assert.deepEqual(site.nav,{width:100,card:192,columns:0});
  assert.deepEqual(site.hub,{width:70,card:380,columns:0});
  await page.locator('#layoutPage').selectOption('hub');
  await page.evaluate(()=>localStorage.clear());
  const large=(await tiles.first().boundingBox()).width;
  await page.reload();await restricted.waitFor();
  assert.equal(await page.locator('#hubWidth').inputValue(),'70');
  assert.equal(await page.locator('#cardWidth').inputValue(),'380');
  assert.ok(Math.abs(await bodyWidth()-full*.7)<1);
  await atSettings();await page.locator('#menuSite').click();
  const columns=page.locator('#layoutColumns');
  const countTracks=id=>page.locator(id).evaluate(el=>getComputedStyle(el).gridTemplateColumns.split(' ').length);
  assert.match(await columns.locator('option:checked').textContent(),/^自动：\d+ 列$/);
  await columns.selectOption('4');await savedLayout();
  assert.equal(site.hub.columns,4);
  assert.equal(await countTracks('#cards'),4);
  await page.setViewportSize({width:1250,height:800});
  assert.equal(await countTracks('#cards'),4);
  await page.setViewportSize({width:390,height:780});
  assert.equal(await countTracks('#cards'),2);
  assert.equal(await columns.inputValue(),'4');
  await page.setViewportSize({width:1600,height:800});
  await page.reload();await restricted.waitFor();
  assert.equal(await countTracks('#cards'),4);
  await atSettings();await page.locator('#menuSite').click();
  assert.equal(await columns.inputValue(),'4');
  await page.locator('#layoutReset').click();await savedLayout();
  assert.equal(await columns.inputValue(),'0');
  await page.locator('#closeSettings').click();
  assert.equal(await bodyWidth(),full);
  assert.ok((await tiles.first().boundingBox()).width<large);
  await page.setViewportSize({width:390,height:780});
  await atSettings();await page.locator('#catalogPage #quickLink').click();
  await page.locator('#closeBook').click();
  assert.equal(catalog.groups.length,0);
  await page.locator('#quickLink').click();await page.locator('#bookEditor').waitFor();
  assert.equal(await page.locator('#bookAudience').inputValue(),'signed');
  assert.equal(await page.locator('#bookAudience option[value=guest]').count(),0);
  await page.locator('#privateName').fill('自用');
  const savedBookmarkURL='https://personal.example.org:8443/saved%2Fpath?private=1&view=a%2Bb#photo';
  await page.locator('#bookURL').fill(savedBookmarkURL);
  await page.locator('#bookTitle').fill('My bookmark');await page.locator('#saveBook').click();
  await page.locator('#bookList .childRow').waitFor();
  await page.locator('#closeSettings').click();
  const privateCard=page.locator('#directLinks .direct-site');
  await privateCard.waitFor();
  assert.equal(await privateCard.getAttribute('href'),savedBookmarkURL);
  assert.equal(await privateCard.getAttribute('title'),savedBookmarkURL);
  assert.equal(await privateCard.locator('.link-copy span').first().textContent(),savedBookmarkURL);
  assert.equal(await privateCard.evaluate(a=>a.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true}))),true);
  assert.equal(await privateCard.getAttribute('target'),'_blank');
  assert.equal(await privateCard.getAttribute('rel'),'noopener noreferrer');
  assert.equal(catalog.groups[0].name,'自用');
  catalog.groups.push({name:'Public'});
  for(const title of ['Alpha','Beta'])catalog.items.push({title,url:'https://example.org/'+title,group:'Public'});
  await atSettings();
  await page.locator('#filterBook').fill('Public');
  const children=page.locator('#bookList .childRow');
  const prevReads=reads;
  const retained=await children.first().elementHandle();
  await children.first().locator('.grip').dragTo(children.nth(1));
  await children.first().filter({hasText:'Beta'}).waitFor();
  await page.locator('#undoSort:enabled').waitFor();
  assert.equal(await retained.evaluate(node=>node.isConnected),true);
  assert.equal(reads,prevReads);
  assert.deepEqual(catalog.items.map(x=>x.title),['My bookmark','Beta','Alpha']);
  await page.locator('#undoSort').click();
  await children.first().filter({hasText:'Alpha'}).waitFor();
  await page.locator('#bookList:not([aria-busy])').waitFor();
  assert.deepEqual(catalog.items.map(x=>x.title),['My bookmark','Alpha','Beta']);
  conflict=true;
  await children.first().locator('.grip').press('ArrowDown');
  await page.locator('#catalogMessage').filter({hasText:'其他页面'}).waitFor();
  assert.equal(await retained.evaluate(node=>node.isConnected),true);
  assert.equal(reads,prevReads);conflict=false;
  const prevLinks=linkReads;
  await children.first().locator('.rowName').click();await page.locator('#bookTitle').fill('Alpha renamed');
  await page.locator('#saveBook').click();await page.locator('#bookEditor').waitFor({state:'hidden'});
  assert.deepEqual(catalogWrites.at(-1),{items:[{index:1,set:{title:'Alpha renamed'}}],groups:[],links:false});
  assert.equal(reads,prevReads);assert.equal(linkReads,prevLinks);
  await page.locator('#filterBook').fill('');
  await page.locator('#diagnostics').click();
  const backupPage=page.locator('#adminPanels > section#diag > #backupPage');
  await backupPage.waitFor();
  assert.equal(await page.locator('#diagnostics').getAttribute('aria-current'),'page');
  assert.equal(await page.locator('#adminTitle').innerText(),'系统维护');
  assert.equal(await page.locator('dialog:modal').count(),1);
  assert.equal(await page.locator('#backupDialog,#backupClose,#showBackups').count(),0);
  await page.locator('#backupFields:enabled').waitFor();
  assert.equal(await page.locator('#backupOptions').count(),0);
  await page.locator('#cleanLegacy').click();
  await page.locator('.versionReview').filter({hasText:'立即备份'}).waitFor();
  assert.equal(await page.locator('#confirmDelete').count(),0);
  await page.keyboard.press('Escape');
  assert.equal(await page.locator('#settingsMenu').isVisible(),true);
  const frequency=page.locator('#backupFrequency');
  await frequency.selectOption('off');
  assert.equal(await page.locator('#backupTime').isDisabled(),true);
  await frequency.selectOption('weekly');
  await page.locator('#backupTime').fill('03:10');
  assert.equal(await page.locator('#backupFields input[type=number]').count(),1);
  const limit=page.locator('#backupForm [name=keep]');
  await limit.fill('61');assert.equal(await limit.evaluate(el=>el.checkValidity()),false);
  await limit.fill('10');
  assert.ok(await page.locator('#adminBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1));
  await page.locator('#saveBackupOptions').click();
  await page.locator('#backupMessage').filter({hasText:'备份设置已保存'}).waitFor();
  assert.equal(await page.locator('#policyActions').isVisible(),false);
  assert.deepEqual(policy,{frequency:'weekly',clock:'03:10',keep:10});
  await frequency.selectOption('daily');
  await page.locator('#cancelBackupOptions').click();
  assert.equal(await frequency.inputValue(),'weekly');
  await page.locator('#snapshotNow').click();
  await page.locator('#backupRows .versionRow').waitFor();
  assert.equal(await page.locator('#backupBytes').textContent(),'12.9 KiB');
  assert.equal(await page.locator('#nextBackup').textContent(),'03:10');
  assert.equal(await page.locator('#adminBody').evaluate(el=>el.scrollWidth<=el.clientWidth+1),true);
  await page.locator('#backupRows .versionRow .preview').click();
  await page.locator('.versionReview').filter({hasText:'与当前配置一致'}).waitFor();
  assert.equal(await page.locator('#confirmRestore').count(),0);
  await page.locator('.deleteVersion').click();
  await page.locator('.versionReview').getByText('取消').click();
  assert.equal(deleted.size,0);
  await page.locator('.deleteVersion').click();
  await page.locator('#confirmDelete').click();
  await page.locator('#backupMessage').filter({hasText:'已删除所选备份'}).waitFor();
  assert.equal(await page.locator('.versionRow').count(),0);
  assert.deepEqual([...deleted],['one']);
  await page.locator('#snapshotNow').click();await page.locator('.versionRow').waitFor();
  assert.equal(await page.locator('#backupRows .versionScope').innerText(),'全局备份');
  assert.equal(await page.locator('#historyKinds,#menuBackups,#versionFilter').count(),0);
  assert.equal(await page.locator('#legacyRows .versionRow').count(),0);
  await page.locator('#legacyToggle').click();
  await page.locator('#legacyRows .versionRow').waitFor();
  assert.equal(await page.locator('#legacyRows .versionScope').innerText(),'设备清单');
  await page.locator('#legacyRows .deleteVersion').click();
  assert.match(await page.locator('.versionReview').innerText(),/旧版备份/);
  await page.locator('.versionReview').getByText('取消').click();
  assert.equal(cleaned,false);
  await page.locator('#legacyToggle').click();
  await page.locator('#cleanLegacy').click();
  assert.match(await page.locator('.versionReview').innerText(),/1 个文件 · 3.2 KiB/);
  await page.locator('#confirmDelete').click();
  await page.locator('#backupMessage').filter({hasText:'已清理 1 个旧版备份文件'}).waitFor();
  assert.equal(cleaned,true);
  assert.equal(await page.locator('#legacyBackups').isVisible(),false);
  assert.equal(await page.locator('#backupRows .versionRow').count(),1);
  await page.locator('#logService').selectOption('');
  await page.locator('#logsData').filter({hasText:'天气'}).waitFor();
  assert.equal(await page.locator('#logsData tr').count(),50);
  await page.locator('#moreLogs').click();
  assert.equal(await page.locator('#logsData tr').count(),73);
  await page.locator('#logFilter').selectOption('error');
  assert.equal(await page.locator('#logsData tr').count(),2);
  assert.match(await page.locator('#logsData').innerText(),/端口拒绝连接/);
  await page.locator('#logFilter').selectOption('auth');
  assert.equal(await page.locator('#logsData tr').count(),1);
  assert.match(await page.locator('#logsData').innerText(),/跨站图片拦截/);
  await page.locator('#logFilter').selectOption('all');
  const previousViewport=page.viewportSize();
  await page.setViewportSize({width:375,height:740});
  for(const sel of ['#backupPage','#backupForm','.log-table-wrap','#adminBody']){
   assert.ok(await page.locator(sel).evaluate(el=>el.scrollWidth<=el.clientWidth+1),'maintenance overflow '+sel)
  }
  await page.setViewportSize(previousViewport);
  await page.locator('#menuCatalog').click();
  await page.locator('#showChecks').click();
  await page.locator('#checkMessage').filter({hasText:'疑似失效 1 个'}).waitFor();
  await page.locator('#dailyChecks').check();
  await page.locator('#dailyChecks:enabled:checked').waitFor();
  assert.equal(dailyChecks,true);
  await page.locator('#healthFilter').selectOption('missing');
  await page.locator('#bulkMode').click();await page.locator('#selectVisible').check();
  assert.equal(await children.count(),1);
  await page.locator('#filterBook').fill('Beta');
  assert.match(await page.locator('#bulkCount').textContent(),/筛选外 1/);
  await page.locator('#filterBook').fill('');
  assert.equal(await page.locator('#bulkTarget option').filter({hasText:'自用'}).count(),0);
  page.once('dialog',d=>d.accept());
  await page.locator('#hideSites').click();
  await page.locator('#bulkBar').waitFor({state:'hidden'});
  assert.equal(catalog.items[1].visibility,'hidden');
  assert.equal(catalog.items[2].visibility,undefined);
  await page.locator('#diagnostics').click();
  const previewButton=page.locator('#backupRows .versionRow .preview');
  await previewButton.click();await page.locator('.versionReview').filter({hasText:'网站 修改 1'}).waitFor();
  await page.locator('.reviewActions:visible').getByText('取消').click();
  assert.equal(catalog.items[1].visibility,'hidden');
  await previewButton.click();await page.locator('#confirmRestore').click();
  await page.locator('#backupMessage').filter({hasText:'已恢复'}).waitFor();
  assert.deepEqual(catalog,snapshot);await page.locator('#menuCatalog').click();
  await page.locator('#closeSettings').click();
  assert.equal(catalog.groups[0].hub,true);assert.equal(catalog.groups[0].visibility,'signed');
  await atSettings();await page.locator('#menuSite').click();
  assert.equal(await page.locator('#dayStrip').isVisible(),false);
  await page.locator('#showCalendar').check();await page.locator('#hideAddress').check();
  for(const id of ['showTrends','showCosts','showNetwork','minimalNav','minimalHub'])await page.locator('#'+id).check();
  await page.locator('#showWeather').check();await page.locator('#cityQuery').fill('济南');
  await page.locator('#weatherScene').check();
  const palettes=new Set();
  for(const effect of ['rain','storm','mist','cloud','snow','night','sun']){
   await page.locator('#sceneTest').selectOption(effect);
   const sample=page.locator('#sceneSample');
   assert.equal(await sample.getAttribute('data-weather'),effect);
   for(const tone of ['light','dark']){
    await page.locator('#sceneTone').selectOption(tone);
    const result=await sample.evaluate(el=>{
     const card=el.querySelector('.scene-card'),style=getComputedStyle(card);
     const ctx=document.createElement('canvas').getContext('2d');
     const luminance=color=>{
      ctx.fillStyle=color;ctx.fillRect(0,0,1,1);
      const [r,g,b]=Array.from(ctx.getImageData(0,0,1,1).data,v=>v/255)
       .map(v=>v<=.04045?v/12.92:((v+.055)/1.055)**2.4);
      return .2126*r+.7152*g+.0722*b+.05
     };
     const bg=luminance(style.backgroundColor);
     const ratios=[card,card.querySelector('.scene-caption'),card.querySelector('svg')].map(node=>{
      const fg=luminance(getComputedStyle(node).color);return Math.max(bg,fg)/Math.min(bg,fg)
     });
     return {background:style.backgroundColor,contrast:Math.min(...ratios),dark:bg<.3,
      gradient:getComputedStyle(el.querySelector('.weather-sky')).backgroundImage!=='none',
      fits:el.scrollWidth<=el.clientWidth+1}
    });
    assert.ok(result.gradient&&result.fits&&result.contrast>=4.5,effect+' '+tone+' '+JSON.stringify(result));
    assert.equal(result.dark,tone==='dark');palettes.add(result.background)
   }
  }
  assert.equal(palettes.size,14);
  assert.equal(await page.locator('body').getAttribute('data-weather'),null,'preview must stay local');
  await page.locator('#cityFind').click();await page.locator('#cityChoices').waitFor();
  await page.locator('#siteForm input[name=title]').fill('Bookmarks');
  await page.locator('#siteForm input[name=hubTitle]').fill('Devices');
  await page.locator('#siteSave').click();await page.locator('#siteMessage').filter({hasText:'已保存'}).waitFor();
  assert.equal(await page.locator('#hubBrand').textContent(),'Devices');
  await page.locator('#closeSettings').click();
  await page.locator('#weatherTemp').filter({hasText:'9°'}).waitFor();
  assert.equal(trends,0,'no feed on first paint');
  assert.equal(await page.locator('body').getAttribute('data-weather'),'sun');
  assert.equal(await page.locator('.day-line').evaluate(el=>getComputedStyle(el).backgroundColor),'rgb(255, 253, 249)');
  assert.equal(await page.locator('#weatherTile').getAttribute('href'),null);
  assert.equal((await page.locator('#weatherTile').textContent()).includes('Open-Meteo'),false);
  const previousURL=page.url();await page.locator('#weatherTile').click();assert.equal(page.url(),previousURL);
  assert.equal(await page.locator('body').getAttribute('data-compact'),'true');
  await page.locator('#trendsToggle').click();
  await page.locator('.headline').nth(1).waitFor();
  assert.equal(await page.locator('#trendTabs button').count(),8);
  assert.equal(await page.locator('.headline').count(),5);
  for(const [key,title,kind] of [['hupu','虎扑','步行街'],['ithome','IT之家','日榜'],['smzdm','什么值得买','今日热文']]){
   const tab=page.locator('#trendTabs [data-source="'+key+'"]');
   assert.equal(await tab.textContent(),title);await tab.click();
   assert.equal(await page.locator('.headline').count(),1);
   assert.equal(await page.locator('.headline small').last().textContent(),title);
   assert.ok((await page.locator('#toolInfo').textContent()).includes(kind));
   assert.ok(await page.locator('#trendPane').evaluate(el=>el.scrollWidth<=el.clientWidth+1),'trend overflow');
  }
  await page.locator('#trendTabs button').first().click();
  assert.equal(trends,2,'tab switches must reuse the existing lists');
  await page.locator('#trendFilter').fill('相机');assert.equal(await page.locator('.headline').count(),1);
  await page.locator('#trendTabs [data-source=zhihu]').click();
  await page.locator('#trendRetry').click();
  await page.locator('.headline').filter({hasText:'相机镜头'}).waitFor();
  assert.equal(await page.locator('#trendFilter').inputValue(),'相机');
  await page.locator('#costsToggle').click();await page.locator('#costAdd').click();
  assert.ok(await page.locator('#costForm').evaluate(el=>el.scrollWidth<=el.clientWidth+1),'subscription form overflow');
  await page.locator('#costName').fill('订阅测试');await page.locator('#costPrice').fill('19.99');
  await page.locator('#costForm button[type=submit]').click();
  await page.locator('#costTotals').filter({hasText:'239.88'}).waitFor();
  await page.locator('.cost-row button').first().click();await page.locator('#costPrice').fill('20');
  await page.locator('#costForm button[type=submit]').click();
  await page.locator('#costTotals').filter({hasText:'240.00'}).waitFor();
  assert.ok(await page.locator('#costPane').evaluate(el=>el.scrollWidth<=el.clientWidth+1),'subscription overflow');
  await page.locator('.cost-row button').first().click();await page.locator('#costDelete').click();
  await page.locator('#keepCost').click();assert.equal(ledger.length,1);
  await page.locator('#costDelete').click();await page.locator('#removeCost').click();
  await page.locator('.cost-row').waitFor({state:'detached'});assert.equal(ledger.length,0);
  assert.ok(await page.locator('#dayStrip').evaluate(el=>el.scrollWidth<=el.clientWidth+1),'mobile widget overflow');
  await page.locator('#toolClose').click();
  assert.equal(await page.locator('.tile-address:visible').count(),0);
  await page.locator('#calendarToggle').click();
  await page.locator('#monthGrid [aria-current=date]').waitFor();
  await page.locator('#monthNext').click();assert.equal(await page.locator('#monthGrid [aria-current=date]').count(),0);
  await page.locator('#monthToday').click();await page.locator('#monthGrid [aria-current=date]').waitFor();
  await page.locator('#calendarToggle').click();
  await atSettings();await page.locator('#menuSite').click();
  assert.equal(await page.locator('#showCalendar').isChecked(),true);
  for(const id of ['showTrends','showCosts','showNetwork','minimalNav','minimalHub'])await page.locator('#'+id).uncheck();
  await page.locator('#showWeather').uncheck();await page.locator('#showCalendar').uncheck();await page.locator('#hideAddress').uncheck();
  await page.locator('#siteSave').click();await page.locator('#siteMessage').filter({hasText:'已保存'}).waitFor();
  assert.equal(await page.locator('#dayStrip').isVisible(),false);
  assert.equal(await page.locator('#hubBrand').getAttribute('href'),'/hub');
  assert.equal(await page.locator('body > .weather-sky').count(),0);
  await showPass();await page.locator('#passwordForm').waitFor();
  assert.equal(entryReads,0,'opening Settings must not fetch external-entry configuration');
  assert.equal(await page.locator('#passwordOTP').isVisible(),true);
  assert.equal(await page.getByText('保存后，所有设备都需用新密码重新登录。').isVisible(),true);
  await fill('different');await save();
  await page.locator('#passwordMessage').filter({hasText:'不一致'}).waitFor();assert.equal(writes.length,0);
  await fill('fixture-new','12');await save();assert.equal(writes.length,0,'invalid OTP never sent');
  await fill();await save();
  await page.locator('#passwordMessage').filter({hasText:'当前密码或动态验证码不正确'}).waitFor();
  assert.deepEqual(writes[0],{current:'fixture-old',next:'fixture-new',otp:'123456'});
  assert.equal(await page.locator('#currentPassword').inputValue(),'');
  assert.equal(await page.locator('#passwordOTP').inputValue(),'');
  assert.equal(await page.locator('#passwordSignIn').isVisible(),false);
  reply='new_password_too_long';await fill();await save();await page.locator('#passwordMessage').filter({hasText:'新密码过长'}).waitFor();
  reply='limited';await fill();await save();await page.locator('#passwordMessage').filter({hasText:'过于频繁'}).waitFor();
  // Closing a disclosure or settings must not leave any passwords in the DOM.
  await showPass();await page.waitForFunction(()=>document.querySelector('#nextPassword').value==='');
  await showPass();await fill();await page.locator('#closeSettings').click();
  await page.waitForFunction(()=>['currentPassword','nextPassword','confirmPassword','passwordOTP'].every(id=>!document.getElementById(id).value));
  // A previous capable response must not allow sends on an unsupported deployment.
  supported=false;await atSettings();await showPass();
  await page.locator('#passwordAvailability').filter({hasText:'不支持网页改密'}).waitFor();
  assert.equal(await page.locator('#passwordForm').isVisible(),false);
  await page.locator('#closeSettings').click();supported=true;totp=false;
  await atSettings();await showPass();await page.locator('#passwordForm').waitFor();
  assert.equal(await page.locator('#passwordOTP').isEnabled(),false);
  reply='changed_storage_warning';await fill();await save();
  await page.locator('#passwordMessage').filter({hasText:'新密码已生效'}).waitFor();
  assert.equal(await page.locator('#passwordForm').isVisible(),false);assert.equal(await page.locator('#passwordSignIn').isVisible(),true);
  assert.equal(writes.at(-1).otp,'');
  await page.locator('#closeSettings').click();await atSettings();await showPass();await page.locator('#passwordForm').waitFor();
  reply='expired';await fill();await save();
  await page.locator('#passwordMessage').filter({hasText:'登录已失效'}).waitFor();
  assert.equal(await page.locator('#passwordSignIn').isVisible(),true);
  await page.locator('#closeSettings').click();securityStatus=503;await atSettings();await showPass();
  await page.locator('#passwordAvailability').filter({hasText:'服务暂不可用'}).waitFor();
  assert.equal(await page.locator('#passwordForm').isVisible(),false);
  await page.locator('#closeSettings').click();securityStatus=200;

  // Keep a single log-capture switch, retain advanced controls, and return to
  // the same settings page without discarding monitor changes when viewing metrics.
  await atSettings();await page.getByRole('button',{name:'运行与监控',exact:true}).click();
  await page.locator('#runtimeSave:not([disabled])').waitFor();
  await page.getByLabel('定时检测设备').uncheck();assert.equal(await page.locator('#monitorSeconds').isEnabled(),false);
  await page.getByLabel('定时检测设备').check();await page.locator('#monitorSeconds').fill('45');
  await page.getByRole('button',{name:'设备资源指标',exact:true}).click();await page.locator('#metricsDialog').waitFor();
  await page.locator('#resourceSummary').filter({hasText:'进程内存 2.0 MiB'}).waitFor({state:'attached'});
  await page.locator('#metricsClose').click();assert.equal(await page.locator('#runtimeDialog').isVisible(),true);
  // Resolve the first request after a second open and an edit in the new dialog.
  await page.evaluate(async()=>{
   const original=window.fetchJSON;
   let release;
   try{
    window.fetchJSON=(path,...args)=>path==='/api/device-metrics/settings'
     ?new Promise(resolve=>{release=resolve}):original(path,...args);
    const first=$('menuMetrics').onclick();
    $('metricsClose').click();
    window.fetchJSON=original;
    await $('menuMetrics').onclick();
    const selector='[data-metric-service=nas]';
    document.querySelector(selector).value='current';
    release({nas:'stale'});await first;
    if(document.querySelectorAll(selector).length!==1||document.querySelector(selector).value!=='current'||$('metricsSave').disabled)
     throw Error('late response overwrote the reopened dialog');
    $('metricsClose').click()
   }finally{window.fetchJSON=original}
  });
  await page.locator('#notifySummary').filter({hasText:'Webhook 已启用'}).waitFor();
  assert.equal(await page.locator('#notifySecret').isVisible(),false);
  await page.locator('#notifyDetails summary').click();await page.locator('#notifySecret').waitFor();
  runtime.verbose_proxy=true;await page.locator('#runtimeSave').click();await page.locator('#runtimeDialog').waitFor({state:'hidden'});
  assert.deepEqual(runtime,{monitor_enabled:true,monitor_seconds:45,verbose_proxy:true});
  assert.equal(await page.locator('#settingsMenu').isVisible(),true);
  await page.locator('#menuSecurity').click();assert.equal(await page.locator('#appLANManage').isVisible(),false);await page.locator('#securitySummary').filter({hasText:'保持登录'}).waitFor();
  const lifetime=page.locator('#sessionValue'),unit=page.locator('#sessionUnit'),saveLifetime=page.locator('#saveSession');
  assert.equal(await lifetime.inputValue(),'12');
  await unit.selectOption('24');await lifetime.fill('31');assert.equal(await saveLifetime.isEnabled(),false);
  await lifetime.fill('30');await saveLifetime.click();
  await page.locator('#sessionHint').filter({hasText:'已保存'}).waitFor();
  assert.equal(policyHours,720);
  await page.locator('#closeSettings').click();await atSettings();await page.locator('#menuSecurity').click();
  await page.locator('#securitySummary').filter({hasText:'保持登录'}).waitFor();
  assert.equal(await unit.inputValue(),'24');assert.equal(await lifetime.inputValue(),'30');
  assert.equal(await page.locator('#externalEntryDetails').count(),0);
  assert.equal(entryReads,0);
  await page.locator('#closeSettings').click();
  await atSettings();await page.getByRole('button',{name:'系统维护',exact:true}).click();
  await page.locator('#logCapture:not([disabled])').waitFor();
  assert.equal(await page.locator('#logCapture').isChecked(),true);
  assert.equal(await page.locator('#diag a[download]').count(),1);
  await page.getByRole('button',{name:'下载加速',exact:true}).waitFor();
  const days=page.locator('#logDays');
  assert.equal(await days.inputValue(),'7');
  await days.fill('31');assert.equal(await days.evaluate(el=>el.checkValidity()),false);
  await days.fill('14');await page.locator('#saveDays').click();
  await page.locator('#saveDays').waitFor({state:'hidden'});
  assert.deepEqual(runtime,{monitor_enabled:true,monitor_seconds:45,verbose_proxy:true,log_days:14});
  await page.locator('#closeSettings').click();
  assert.equal(await page.locator('input#verboseProxy').count(),0);
  await atSettings();await page.getByRole('button',{name:'动态域名',exact:true}).click();
  await page.frameLocator('#dnsView iframe').getByRole('button',{name:'Provider'}).waitFor();
  const dns=page.frameLocator('#dnsView iframe');
  await dns.locator('#Username[autocomplete=username]').waitFor();
  for(const width of [390,1440]){
   await page.setViewportSize({width,height:780});
   assert.ok(await dns.locator('#formDnsConf').evaluate(el=>el.clientWidth>innerWidth*.8&&document.documentElement.scrollWidth<=innerWidth),'DDNS should use the full content area');
   const label=await dns.locator('label').boundingBox(),input=await dns.locator('#Username').boundingBox();
   assert.ok(label.width>80&&input.width>150&&input.y>=label.y+label.height-1,'Chinese username label should occupy one row above the input');
   assert.equal(await dns.locator('label').evaluate(el=>getComputedStyle(el).whiteSpace),'nowrap');
  }
  await page.setViewportSize({width:390,height:780});
  assert.equal(ctx.pages().length,1);
  assert.equal(await page.locator('#settingsMenu').isVisible(),true);
  assert.equal(await page.locator('#catalogPage').isVisible(),false);
  await page.locator('#menuServices').click();await page.locator('#editor').waitFor();
  await page.locator('#dnsView iframe').waitFor({state:'detached'});
  assert.equal(await page.locator('#manageLogins,#loginEditor').count(),0);
  const list=page.locator('#serviceRows .service-edit'),search=page.locator('#filterDevices');
  assert.equal(await list.count(),2);
  assert.equal(await page.locator('.service-edit[open]').count(),0);
  assert.equal(await list.locator('input,select,button').count(),0,'collapsed editors are lazy');
  await page.locator('#toggleDevices').click();
  assert.equal(await page.locator('.service-edit[open]').count(),2);
  assert.equal(await page.locator('.account[open]').count(),0);
  await search.fill('nas');await page.locator('#toggleDevices').click();
  assert.equal(await page.locator('.service-edit[open]').count(),1);
  await search.fill('');await page.locator('#toggleDevices').click();await page.locator('#toggleDevices').click();
  assert.equal(await page.locator('.service-edit[open]').count(),0);
  await page.locator('#batchOpen').click();
  await page.locator('#batchServices').fill('NAS https://192.168.240.5/\nMedia http://10.0.0.8:8096');
  await page.locator('#batchServiceStatus').filter({hasText:'新增 1 台 · 跳过重复 1 台'}).waitFor();
  await page.locator('#appendServices').click();
  assert.equal(await list.count(),3);assert.equal(config.length,2);
  deviceChanged=true;
  for(const id of ['menuCatalog','menuSite','menuSecurity','menuRuntime','closeSettings','diagnostics']){
   await page.locator('#'+id).click();
   await page.locator('#keepDraft').click();assert.equal(await list.count(),3);
  }
  await page.keyboard.press('Escape');
  await page.locator('#keepDraft').click();assert.equal(await list.count(),3);
  await page.locator('#diagnostics').click();await page.locator('#leaveDraft').click();
  await backupPage.waitFor();
  await previewButton.click();await page.locator('.versionReview').filter({hasText:'设备 移除 1'}).waitFor();
  assert.match(await page.locator('.versionReview').innerText(),/日志期限变化/);
  assert.equal(await page.getByLabel('恢复范围').count(),0);
  assert.equal(await page.locator('#confirmRestore').innerText(),'确认恢复');
  await page.locator('.versionReview').getByText('取消').click();
  assert.equal(config.length,2);
  await page.locator('#menuCatalog').click();
  await page.locator('#catalogPage').waitFor();
  await page.locator('#menuServices').click();await page.locator('#editor').waitFor();
  assert.equal(await list.count(),2);
  await search.fill('nas');
  assert.equal(await page.locator('.service-edit:visible').count(),1);
  await search.fill('missing-device');
  assert.equal(await page.locator('#deviceEmpty').innerText(),'没有匹配的设备');
  await search.fill('');
  const editNAS=list.locator(':scope > summary').filter({hasText:'NAS'});
  await editNAS.click();
  const panel=page.locator('.service-edit[open] .account:not([hidden])');
  assert.equal(await panel.count(),1);
  await panel.locator('summary').click();
  assert.equal(await panel.locator('small').innerText(),'已保存');
  const autoFill=panel.getByLabel('打开时预填');
  assert.equal(await autoFill.isChecked(),true);await autoFill.uncheck();
  await panel.getByLabel('设备账号').fill('sample-user');
  await search.fill('LAN');
  await page.locator('#save').click();
  assert.equal(accounts.length,0);
  await panel.getByLabel('设备密码').fill('only-for-fixture');
  const retainedField=await panel.getByLabel('设备密码').elementHandle();
  await search.fill('NAS');
  await page.locator('#serviceRows').getByText('↓ 下移').first().click();
  assert.equal(await search.inputValue(),'NAS');
  assert.ok(await retainedField.evaluate(el=>el.isConnected),'move must keep the mounted controls');
  assert.equal(await panel.getByLabel('设备密码').inputValue(),'only-for-fixture');
  await search.fill('');
  await page.locator('#editor details').last().locator('summary').click();
  await page.locator('#exportJson').click();
  assert.doesNotMatch(await page.locator('#config').inputValue(),/only-for-fixture|sample-user/);
  for(const status of [403,200]){
   blockedStatus=status;
   await page.locator('#save').click();
   const error=page.locator('#editor #message');
   await error.filter({hasText:'网站防火墙'}).waitFor();
   assert.doesNotMatch(await error.innerText(),/doctype|blocked fixture|<title>/);
   assert.equal(await panel.getByLabel('设备密码').inputValue(),'only-for-fixture');
   assert.equal(accounts.length,0);
  }
  blockedStatus=0;
  await page.locator('#save').click();await page.locator('#editor').waitFor({state:'hidden'});
  assert.equal(configWrites.length,3);
  assert.ok(configWrites.every(rows=>rows.length===2&&rows.every(s=>s.keep_url===true&&!('url' in s))));
  assert.equal(config.find(s=>s.id===box.id).url,box.url);
  assert.doesNotMatch(JSON.stringify(config),/only-for-fixture|sample-user/);
  assert.deepEqual(accounts,[{id:box.id,mode:'adapt',user:'sample-user',password:'only-for-fixture',remove:false}]);
  await page.locator('#menuServices').click();await editNAS.click();await panel.locator('summary').click();
  assert.equal(await panel.getByLabel('设备密码').inputValue(),'');
  assert.equal(await autoFill.isChecked(),false);
  await autoFill.check();
  await panel.getByLabel('设备密码').fill('fixture-pass');
  await page.locator('#save').click();await page.locator('#editor').waitFor({state:'hidden'});
  assert.equal(accounts[1].user,'');assert.equal(accounts[1].password,'fixture-pass');
  await page.locator('#menuServices').click();await editNAS.click();await panel.locator('summary').click();
  await panel.getByRole('button',{name:'清除已保存的账号'}).click();
  await page.locator('#cancel').click();await page.locator('#leaveDraft').click();assert.equal(accounts.length,2);
  await page.locator('#catalogPage').waitFor();
  await page.locator('#editor').waitFor({state:'hidden'});
  await page.locator('#menuServices').click();await editNAS.click();await panel.locator('summary').click();
  await autoFill.uncheck();await panel.getByLabel('设备密码').fill('retry-fixture');
  const beforeRace=configWrites.length;
  raceAccount=true;
  await page.locator('#save').click();
  await page.locator('#message').filter({hasText:'密码预填未完成'}).waitFor();
  await page.locator('#save').click();
  await page.locator('#message').filter({hasText:'其他页面'}).waitFor();
  assert.equal(configWrites.length,beforeRace+1,'a failed login must not resubmit the device list');
  assert.ok(config.some(s=>s.id==='camera'));assert.equal(accounts.length,2);
  await page.locator('#menuCatalog').click();await page.locator('#leaveDraft').click();await page.locator('#catalogPage').waitFor();
  await page.locator('#closeSettings').click();
  // The exported markup is inert; nothing is saved or fetched on preview.
  await atSettings();
  await page.locator('#openImport').click();
  const exportHTML='<DL><p><DT><H3>Public</H3><DL><p><DT><A HREF="https://new.example">A &amp; B</A>'+
   '<DT><A HREF="https://new.example/">Duplicate</A><DT><A HREF="javascript:void(0)">Skip</A>'+
   '<DT><H3>LAN</H3><DL><p><DT><A HREF="http://192.168.1.2">Local</A></DL></DL></DL>';
  await page.locator('#importFile').setInputFiles({name:'favorites.html',mimeType:'text/html',buffer:Buffer.from(exportHTML)});
  const rows=page.locator('#importPreview label');
  await rows.nth(1).waitFor();
  assert.equal(await rows.count(),2);
  assert.ok((await rows.first().innerText()).includes('A & B'));
  assert.equal(catalog.items.some(b=>b.title==='Local'),false);
  assert.equal(await page.locator('#importArea').inputValue(),'private');
  await page.locator('#importArea').selectOption('public');
  assert.equal(await rows.count(),1);
  await page.locator('#importArea').selectOption('private');
  await page.locator('#applyImport').click();
  await page.locator('#catalogMessage').filter({hasText:'已导入 2 个网站'}).waitFor();
  const imported=catalog.items.slice(-2);
  assert.equal(imported[1].group,'Public / LAN');
  assert.notEqual(imported[0].group,'Public');
  assert.ok(imported.every(b=>b.visibility==='signed'&&catalog.groups.some(g=>g.name===b.group&&g.hub)));
  await page.locator('#closeSettings').click();
  // Success returns to a clean login URL, never to an upstream device.
  await atSettings();await showPass();await page.locator('#passwordForm').waitFor();reply='ok';await fill();
  await Promise.all([page.waitForURL(origin+'/login'),save()]);assert.deepEqual(writes.at(-1),{current:'fixture-old',next:'fixture-new',otp:''});
  const entry='https://hub-fill.fixture.test';
  await page.setViewportSize({width:1280,height:760});
  await page.route(entry+'/**',r=>r.fulfill({json:[]}));
  // Exercise the real shell, including the click, one-shot script and frame handoff.
  const device={id:'dpanel',name:'DPanel',mode:'auto',url:'http://192.168.240.3:8807/'};
  const tag='dpanel.'+'C'.repeat(22), launch='/?hh='+tag;
  const saved={User:'sample-user',Password:'fixture-only'};
  let launches=0,submits=0;
  const panelLogin='<form><input hidden><input placeholder="请输入用户名" id=username><input type=password id=password><input id=code><button>登录</button></form>';
  let form=panelLogin;
  await page.route(entry+'/hub',r=>r.fulfill({contentType:'text/html; charset=utf-8',body:html}));
  await page.route(entry+'/device-fill',r=>{
   launches++;
   assert.equal(r.request().method(),'POST');
   assert.equal(r.request().postData(),'id=dpanel');
   const script=read('device_fill.html').replace('{{.Device}}',JSON.stringify(device))
    .replace('{{.Path}}',JSON.stringify(launch)).replace('{{.Login}}',JSON.stringify(saved));
   return r.fulfill({contentType:'text/html',body:html.replace('<!--device-prefill-->',()=>script)})
  });
  await page.route(entry+'/api/config',r=>r.fulfill({json:{services:[device],device_prefill:{dpanel:true},device_routes:{dpanel:tag},adaptive_proxy_status:'ready'}}));
  await page.route(entry+launch,r=>{
   if(r.request().method()!=='GET')submits++;
   return r.fulfill({contentType:'text/html; charset=utf-8',body:
    `<script>history.replaceState(null,'','/dpanel/ui/user/login?hh=${tag}')</script>`+form})
  });
  const frame=page.frameLocator('#workspace iframe'),pass=frame.locator('input[type=password]');
  async function openDevice(selector='#tabs button'){
   await page.goto(entry+'/hub');
   if(selector.endsWith('.tile-address')){
    await page.locator(selector).waitFor();
    const rect=await page.locator(selector).boundingBox();
    await page.mouse.click(rect.x+rect.width/2,rect.y+rect.height/2)
   }else await page.locator(selector).click();
   await pass.waitFor();
   assert.equal(page.url(),entry+'/?device=dpanel');
   assert.equal(await page.getByRole('button',{name:'预填登录'}).count(),0)
  }
  await openDevice();
  assert.equal(await page.locator('header .bar :is(a,button)').count(),1);
  const standalone=page.locator('header .bar').getByRole('link',{name:'独立打开',exact:true});
  assert.equal(await standalone.locator('span').innerText(),'独立打开');
  assert.equal(await standalone.getAttribute('target'),'_blank');
  assert.equal(await standalone.getAttribute('href'),launch);
  assert.equal(await page.locator('#moreMenu,#reload,#fullscreen,#probe').count(),0);
  await page.locator('#fillStatus').filter({hasText:'已预填'}).waitFor();
  assert.equal(await pass.inputValue(),'fixture-only');
  assert.equal(await frame.locator('#username').inputValue(),'sample-user');
  assert.equal(await frame.locator('#code').inputValue(),'');
  assert.equal(await frame.locator('form').getAttribute('method'),'post');
  assert.equal(await frame.locator('form').evaluate(el=>el.dispatchEvent(new Event('submit',{bubbles:true,cancelable:true}))),false);
  assert.equal(launches,1);
  device.disable_prefill=true;
  await openDevice('.service-tile .card-target');
  assert.equal(launches,1);
  assert.equal(await pass.inputValue(),'');
  delete device.disable_prefill;
  saved.User='';
  form='<form method=post><input type=password><button>登录</button></form>';
  await openDevice('.service-tile .tile-address');
  await page.locator('#fillStatus').filter({hasText:'已预填'}).waitFor();
  assert.equal(await pass.inputValue(),'fixture-only');
  form='<input type=password><button>登 录</button>';
  await openDevice();
  await page.locator('#fillStatus').filter({hasText:'已预填'}).waitFor();
  assert.equal(await pass.inputValue(),'fixture-only');
  for(const [markup,value] of [
   ['<form method=get><input type=password><button>登录</button></form>',''],
   ['<form method=post><input type=password autocomplete=new-password><button>登录</button></form>',''],
   ['<form method=post><input type=password value=existing></form>','existing'],
   ['<form method=post><input type=password><button>重置密码</button></form>','']
  ]){
   form=markup;await openDevice();await page.waitForTimeout(690);assert.equal(await pass.inputValue(),value,markup)
  }
  assert.equal(submits,0);
  assert.deepEqual(pageErrors,[]);
 }finally{await ctx.close()}
}
async function checkBookmarkLoading(browser){
 const ctx=await browser.newContext({viewport:{width:390,height:640}});
 const page=await ctx.newPage(),origin='https://bookmarks.fixture.test',requests=[],errors=[];
 page.setDefaultTimeout(6000);
 page.on('pageerror',e=>errors.push(e.message));
 const items=Array.from({length:100},(_,n)=>({title:'Book '+n,url:'https://nas.example.test:5443/library/'+n+'?filter=a%2Bb&sort=desc#video',key:'item-'+n}));
 let linkStatus=503;
 const services=Array.from({length:24},(_,n)=>({id:'unit-'+n,name:'Device '+n,mode:'direct',url:'http://10.0.0.'+(n+1)+'/'}));
 await ctx.route('**/*',route=>{
  const req=route.request(),url=new URL(req.url()),path=url.pathname;
  if(url.origin==='https://nas.example.test:5443'){
   assert.equal(req.headers().referer,undefined);
   return route.fulfill({contentType:'text/html',body:'<title>Direct bookmark</title>'})
  }
  assert.equal(url.origin,origin);requests.push(path);
  if(path==='/hub')return route.fulfill({contentType:'text/html; charset=utf-8',body:html});
  if(path==='/api/config'){
   assert.equal(req.headers()['x-homehub-view'],'hub');
   return route.fulfill({json:{services,verbose_proxy:true,device_status:[],device_metrics:{},direct_links:[{Name:'Private',Items:items}]}})
  }
  if(path==='/api/direct-links')return linkStatus?route.fulfill({status:linkStatus,body:''}):route.fulfill({json:[{Name:'Private',Items:items}]});
  if(path==='/api/quick-sites'){
   assert.equal(url.search,'','search query stays on the device');
   return route.fulfill({json:[{title:'Example',url:'https://example.org/',group:'Favorites'}]})
  }
  if(path==='/link-icon/item-1')return route.fulfill({status:404,body:''});
  if(path.startsWith('/link-icon/')||path.startsWith('/device-icon/')){
   assert.equal(req.headers().referer,undefined);
   return route.fulfill({contentType:'image/svg+xml',body:'<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><circle cx="8" cy="8" r="8"/></svg>'})
  }
  return route.fulfill({json:{}})
 });
 try{
  await page.goto(origin+'/hub');
  const first=page.locator('#directLinks .direct-site').first(),last=page.locator('#directLinks .direct-site').last();
  await first.locator('img').waitFor();
  await page.locator('#directLinks .direct-site').nth(1).locator('.device-symbol').filter({hasText:'B'}).waitFor();
  assert.deepEqual(requests.filter(path=>path.startsWith('/api/')&&path!=='/api/diagnostics/browser'),['/api/config']);
  assert.equal(await page.locator('#logCapture').isChecked(),true);
  await page.keyboard.press('Control+k');
  const input=page.locator('#deviceQuery');
  await input.fill('Book 99');
  const match=page.locator('#deviceChoices a');
  assert.equal(await match.getAttribute('href'),items[99].url);
  await input.fill('nas.example.test:5443/library/99');
  assert.equal(await match.getAttribute('href'),items[99].url);
  await input.fill('favorites');
  await page.locator('#deviceChoices a').filter({hasText:'Example'}).waitFor();
  assert.equal(await page.locator('#deviceChoices a').getAttribute('href'),'https://example.org/');
  await input.fill('Device 23');
  assert.equal(await page.locator('#deviceChoices button').count(),1);
  assert.equal(requests.filter(path=>path==='/api/quick-sites').length,1);
  await page.locator('#closeDevices').click();
  const count=requests.filter(path=>path.startsWith('/link-icon/')).length;
  assert.ok(count>0&&count<40,'initial bookmark icon requests: '+count);
  assert.ok(!requests.includes('/link-icon/item-99')&&!requests.includes('/device-icon/unit-23'));
  await last.scrollIntoViewIfNeeded();await last.locator('img').waitFor();
  await first.scrollIntoViewIfNeeded();await first.locator('img').waitFor();
  const tile=page.locator('#cards .service-tile').last();
  await tile.scrollIntoViewIfNeeded();await tile.locator('.device-symbol img').waitFor();
  assert.equal(requests.filter(path=>path==='/link-icon/item-0').length,1);
  assert.ok(!requests.includes('/link-icon/item-50'),'skipped icons should stay unloaded');
  const [opened]=await Promise.all([ctx.waitForEvent('page',{timeout:6000}),first.click()]);
  await opened.waitForURL(items[0].url,{timeout:6000});
  assert.equal(await opened.evaluate(()=>window.opener===null),true);
  await opened.close();
  await page.evaluate(()=>loadDirectLinks([{Name:'New',Items:[{title:'Updated',url:'https://updated.example.org/',key:'replacement'}]}]));
  assert.equal(await first.getAttribute('href'),'https://updated.example.org/');
  await first.scrollIntoViewIfNeeded();await first.locator('img').waitFor();
  assert.equal(requests.filter(path=>path==='/link-icon/replacement').length,1);
  await page.evaluate(()=>loadDirectLinks());
  assert.equal(await first.getAttribute('href'),'https://updated.example.org/');
  linkStatus=0;await page.locator('.link-retry button').click();
  await page.locator('#directLinks .direct-site').filter({hasText:'Book 0'}).waitFor();
  assert.equal(await first.getAttribute('href'),items[0].url);
  linkStatus=403;await page.evaluate(()=>loadDirectLinks());
  assert.equal(await page.locator('#directLinks .direct-site').count(),0);
  assert.equal(await page.evaluate(()=>privateGroups.length),0);
  assert.deepEqual(errors,[]);
  console.log('Bookmark first view: one config request, '+count+' of '+items.length+' private icons requested before scrolling')
 }finally{await ctx.close()}
}
async function checkCalendar(browser){
 const ctx=await browser.newContext({viewport:{width:320,height:700},timezoneId:'Asia/Shanghai',colorScheme:'dark'});
 const page=await ctx.newPage(),errors=[];
 page.setDefaultTimeout(5000);
 page.on('pageerror',error=>errors.push(error.message));
 const origin='https://calendar.fixture.test';
 let forecasts=0;
 await ctx.route('**/*',route=>{
  const u=new URL(route.request().url());
  assert.equal(u.origin,origin);
  if(u.pathname==='/hub')return route.fulfill({contentType:'text/html; charset=utf-8',body:html});
  if(u.pathname==='/api/config')return route.fulfill({json:{site:{widgets:{calendar:true,weather:true,weatherScene:true,city:'济南'}},services:[],device_status:[],device_metrics:{},direct_links:[]}});
  if(u.pathname==='/api/weather'){
   forecasts++;
   return route.fulfill({json:{city:'济南',updated:'2026-12-31T15:58:00Z',current:{temperature_2m:7,relative_humidity_2m:61,weather_code:0,is_day:0}}})
  }
  return route.fulfill({json:{}})
 });
 const setDate=async iso=>{
  await page.clock.setFixedTime(new Date(iso));
  await page.evaluate(()=>widgets.refresh())
 };
 try{
  await page.clock.setFixedTime(new Date('2026-12-31T23:58:00+08:00'));
  await page.goto(origin+'/hub');
  await page.locator('#weatherTemp').filter({hasText:'7°'}).waitFor();
  assert.equal(await page.locator('body').getAttribute('data-weather'),'night');
  const cardColor=()=>page.locator('.day-line').evaluate(el=>getComputedStyle(el).backgroundColor);
  assert.equal(await cardColor(),'rgb(27, 41, 60)');
  await page.emulateMedia({colorScheme:'light'});
  assert.equal(await cardColor(),'rgb(246, 248, 253)');
  await page.emulateMedia({colorScheme:'dark',reducedMotion:'reduce'});
  assert.equal(await cardColor(),'rgb(27, 41, 60)');
  assert.equal(await page.locator('body > .weather-sky i').first().evaluate(el=>getComputedStyle(el).animationName),'none');
  const toggle=page.locator('#calendarToggle'),panel=page.locator('#monthPanel');
  await toggle.click();
  assert.match(await page.locator('#nextHoliday').textContent(),/元旦/);
  await page.locator('#nextHoliday').click();
  assert.match(await page.locator('#monthLabel').textContent(),/2027 年 1 月/);
  assert.equal(await page.locator('#monthGrid [data-duty=rest]').count(),3);
  assert.equal(await page.locator('#monthGrid [data-duty=work] .day-number').textContent(),'31班');
  assert.match(await page.locator('#monthNotes').textContent(),/春节1月31日/);
  assert.deepEqual(await page.locator('#monthGrid .solar-term').allTextContents(),['小寒','大寒']);
  assert.match(await page.locator('#monthGrid [data-duty=work]').getAttribute('aria-label'),/农历腊月廿四.*春节补班/);
  assert.equal(await page.locator('#monthGrid [aria-label^="1月8日"] small').textContent(),'腊月');
  await page.locator('#monthToday').click();
  await setDate('2027-01-01T00:01:00+08:00');
  assert.equal(await page.locator('#monthGrid [aria-current=date] .day-number').textContent(),'1休');
  assert.equal(await page.locator('#dayBadge').textContent(),'元旦 休');
  assert.equal(forecasts,1,'midnight update should not force a weather lookup');
  await page.locator('#monthNext').click();
  assert.equal(await page.locator('#monthGrid [data-duty=rest]').count(),9);
  assert.equal(await page.locator('#monthGrid [data-duty=work] .day-number').textContent(),'14班');
  assert.equal(await page.locator('#monthGrid [aria-label^="2月6日"] small').textContent(),'正月');
  assert.equal(await page.locator('#monthGrid [aria-label^="2月4日"] small').textContent(),'立春');
  await setDate('2027-01-02T00:01:00+08:00');
  assert.match(await page.locator('#monthLabel').textContent(),/2027 年 2 月/);
  await setDate('2027-01-31T00:01:00+08:00');
  assert.equal(await page.locator('#dayBadge').textContent(),'春节 班');
  for(const [width,height] of [[320,700],[568,320],[1280,800]]){
   await page.setViewportSize({width,height});
   assert.ok(await panel.evaluate(p=>p.scrollWidth<=p.clientWidth+1&&p.getBoundingClientRect().right<=innerWidth&&p.getBoundingClientRect().bottom<=innerHeight));
   assert.ok(await page.locator('.day-line').evaluate(el=>el.scrollWidth<=el.clientWidth+1))
  }
  await page.keyboard.press('Escape');
  assert.equal(await panel.isVisible(),false);
  assert.equal(await toggle.getAttribute('aria-expanded'),'false');
  await setDate('2026-04-05T10:00:00+08:00');
  assert.equal(await page.locator('#todayLunar').innerText(),'清明');
  await toggle.click();
  const current=page.locator('#monthGrid [aria-current=date]');
  assert.equal(await current.locator('b').textContent(),'休');
  assert.equal(await current.locator('small').textContent(),'清明');
  assert.match(await current.getAttribute('aria-label'),/农历二月十八.*清明.*放假/);
  await toggle.click();
  await setDate('2028-02-29T10:00:00+08:00');
  await toggle.click();
  assert.match(await page.locator('#monthNotes').textContent(),/暂未收录/);
  assert.equal(await page.locator('#monthGrid [data-duty]').count(),0);
  assert.equal(await page.locator('#monthGrid [aria-current=date] .day-number').textContent(),'29');
  assert.equal(await current.locator('small').textContent(),'初五');
  assert.deepEqual(errors,[])
 }finally{await ctx.close()}
}
async function checkIsolatedPanels(browser){
 const ctx=await browser.newContext({viewport:{width:1600,height:900}});
 const page=await ctx.newPage();page.setDefaultTimeout(6000);
 const errors=[];page.on('pageerror',e=>errors.push(e.message));
 const origin='https://hub.fixture.test',kinds=['q','j','openwrt','pbh','dsm'];
 const shell=html.replace('<!--native-panel-->',()=>read('native_workspace.html')).replace('/*native-panel*/',()=>read('native_workspace.js'));
 const services=kinds.map((id,i)=>({id,name:id,url:'https://10.0.1.'+(i+1),mode:'auto'}));
 await page.route('**/*',route=>{
  const request=route.request(),url=new URL(request.url());
  assert.equal(url.origin,origin);
  if(url.pathname==='/hub')return route.fulfill({body:shell,contentType:'text/html; charset=utf-8'});
  if(url.pathname==='/api/config')return route.fulfill({json:{services,shared_proxy_disabled:true,native_workspace_isolated:true,native_workspace:Object.fromEntries(kinds.map(k=>[k,k]))}});
  if(url.pathname==='/api/native-workspace'){
   const input=request.method()==='POST'?new URLSearchParams(request.postData()):url.searchParams;
   const id=input.get('device');assert(kinds.includes(id));
   if(request.method()==='POST'){assert.equal(input.get('op'),id+'.open');assert.equal(input.get('csrf'),'fixture-'+id)}
   return route.fulfill({json:{Device:id,Tab:id,CSRF:'fixture-'+id,State:'auth_required'}})
  }
  if(url.pathname==='/api/status')return route.fulfill({json:{services:[]}});
  if(url.pathname.startsWith('/device-icon/'))return route.fulfill({status:204,body:''});
  assert(!url.pathname.startsWith('/p/'));return route.fulfill({json:[]})
 });
 try{
  await page.goto(origin+'/hub');
  for(const id of kinds){
   await page.locator('#tabs [data-id="'+id+'"]').click();
   assert.equal(await page.locator('#nativeHeading').textContent(),id);
   const field={q:'#nativeQUser',j:'[data-native-op="j.pair"]',pbh:'#nativeDetailToken'}[id]||'#nativeDetailUser';
   await page.locator(field+':enabled').waitFor();
   assert.equal(await page.locator('iframe').count(),0);
   await page.locator('#hubHome').click();
   await page.locator('#overview').waitFor();
   assert.equal(await page.locator('#nativeWorkspace').isVisible(),false)
  }
  assert.deepEqual(errors,[]);
 }finally{await ctx.close()}
}
module.exports=async browser=>{await checkBookmarkLoading(browser);await checkCalendar(browser);await checkSettings(browser);await checkIsolatedPanels(browser)};
if(require.main===module)(async()=>{
 const browser=await require('playwright').chromium.launch({headless:true,...(process.env.HOMEHUB_TEST_CHROMIUM?{executablePath:process.env.HOMEHUB_TEST_CHROMIUM}:{})});
 try{await checkBookmarkLoading(browser);await checkCalendar(browser);await checkSettings(browser);console.log('Settings, password and monitor browser fixtures passed')}finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
