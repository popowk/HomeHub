const { chromium, firefox, webkit }=require('playwright');
const assert=require('node:assert/strict');
const url=process.env.HOMEHUB_TEST_URL||'http://127.0.0.1:18098';
async function checkHubEntry(context,signed){
 const page=await context.newPage();
 try{
  await page.setViewportSize({width:320,height:640});
  const source='http://localhost:18097/links';
  const target=url+'/hub?device=external-test';
  await page.route(source,r=>r.fulfill({contentType:'text/html',body:'<a href="'+target+'">Open</a>'}));
  // Some engines omit Fetch Metadata on HTTP loopback. Reproduce the
  // HTTPS navigation headers only on that first request, never on continue.
  await page.route(target,async route=>{
   const h=route.request().headers();
   if(h['sec-fetch-site']==='cross-site'&&h['sec-fetch-mode']==='navigate'&&h['sec-fetch-dest']==='document')return route.continue();
   const response=await route.fetch({maxRedirects:0,headers:{'sec-fetch-site':'cross-site','sec-fetch-mode':'navigate','sec-fetch-dest':'document'}});
   await route.fulfill({response})
  });
  await page.goto(source);
  await page.locator('a').click();
  const enter=page.getByRole('link',{name:'继续打开书签'});
  await enter.waitFor({timeout:8000});
  assert.equal(await enter.getAttribute('href'),'/hub');
  assert.equal(await page.locator('form,script').count(),0);
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await Promise.all([page.waitForURL(url+(signed?'/hub':'/login'),{timeout:10000}),enter.click()]);
  if(signed)await page.locator('#openSettings:enabled').waitFor({timeout:8000});
  else await page.locator('input[name=password]').waitFor({timeout:8000})
 }finally{await page.close()}
}
async function cancelDeviceEditor(page){
 await page.locator('#cancel').click();
 if(await page.locator('#deviceGuard').isVisible())await page.locator('#leaveDraft').click();
 await page.locator('#editor').waitFor({state:'hidden'})
}
async function checkWallpaper(page){
 const tile=page.locator('.site').first();
 const background=()=>tile.evaluate(el=>getComputedStyle(el).backgroundColor);
 const original=await background();
 const image=await page.evaluate(()=>{
  const canvas=document.createElement('canvas'),ctx=canvas.getContext('2d');
  canvas.width=canvas.height=24;ctx.fillStyle='#2060a0';ctx.fillRect(0,0,24,24);
  return canvas.toDataURL('image/jpeg').split(',')[1]
 });
 const requests=[];
 await page.route('**/site-wallpaper?*',route=>{
  requests.push(route.request().url());
  return route.fulfill({contentType:'image/jpeg',body:Buffer.from(image,'base64')})
 });
 await page.evaluate(()=>backdrop.apply({dayKey:'a'.repeat(32),look:{opacity:55}}));
 await page.locator('body[style*="--wall-color"]').waitFor({state:'attached',timeout:5000});
 assert.equal(requests.length,1);
 assert.ok(requests[0].endsWith('/site-wallpaper?slot=day&v='+'a'.repeat(32)));
 assert.equal(await page.locator('body > img.wallpaper').count(),1);
 assert.notEqual(await background(),original);
 assert.notEqual(await background(),'rgba(0, 0, 0, 0)');
 assert.equal(await page.locator('body > .weather-sky').count(),0);
 await page.evaluate(()=>backdrop.apply({look:{opacity:0}}));
 assert.equal(await page.locator('body > img.wallpaper').count(),0);
 assert.equal(await background(),original)
}
(async()=>{
 for(const [name,engine] of Object.entries({chromium,firefox,webkit})){
  let browser,phase;
  const step=value=>{phase=value;console.log(name+': '+phase)};
  const timeout=setTimeout(()=>{
   console.error(name+' stalled during '+phase+' (5 minute browser limit)');
   process.exit(1)
  },300000);
  try{
   step('launch');
   browser=await engine.launch({headless:true});
   step('settings and device status');
   await require('./settings-ui.cjs')(browser);
   step('device tabs');
   await require('./root-tabs.cjs')(browser);
   step('navigation and login');
   const context=await browser.newContext();
   await require('./loading.cjs').navigation(context,url,name);
   await checkHubEntry(context,false);
   const page=await context.newPage();
   await page.route('**/site-icon/*',route=>route.abort());
   await page.goto(url+'/');
   assert.equal(await page.locator('.site').count(),82);
   assert.equal(await page.locator('section').count(),12);
   assert.equal(await page.locator('a[href="/hub"]').count(),0);
   await checkWallpaper(page);
   await require('./book-tools.cjs').search(page);
   await page.locator('#search').fill('dy');
   assert.ok(await page.locator('.site:visible').filter({hasText:'抖音'}).count()>0);
   await page.locator('#search').fill('300000×0.5%');
   assert.equal(await page.locator('#instant').textContent(),'= 1500');
   await page.locator('#search').fill('creator.douyin.com');
   assert.equal(await page.locator('.site:visible').count(),1);
   assert.equal(await page.locator('.site:visible').getAttribute('href'),'https://creator.douyin.com/creator-micro/home');
   await page.locator('#engine').selectOption('bing');
   await page.setViewportSize({width:1280,height:520});
   await page.evaluate(()=>{const main=document.querySelector('main');main.scrollTop=main.scrollHeight});
   await page.locator('nav a:last-child[aria-current]').waitFor({state:'attached'});
   const scroll=await page.locator('main').evaluate(m=>m.scrollTop);
   assert.ok(scroll>0);
   await page.locator('#search').fill('homehub');
   assert.equal(await page.locator('main').evaluate(m=>m.scrollTop),scroll);

   assert.equal(await page.locator('.site:visible').count(),82);
   await page.reload();
   assert.equal(await page.locator('#engine').inputValue(),'bing');
   await page.locator('#engine').selectOption('local');
   let formOrigin;
   page.on('request',r=>{if(r.url()===url+'/login'&&r.method()==='POST')formOrigin=r.headers().origin});
   const response=await page.goto(url+'/login');
   assert.equal(response.headers()['referrer-policy'],'same-origin');
   const username=page.locator('input[name=username]');
   assert.equal(await username.isVisible(),true);
   assert.equal(await username.inputValue(),'');
   assert.equal(await username.getAttribute('autocomplete'),'username');
   assert.equal(await page.locator('input[name=password]').getAttribute('autocomplete'),'current-password');
   for(const width of [320,390,1280]){
    await page.setViewportSize({width,height:660});
    assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
   }
   await username.fill('other');
   await page.locator('input[name=password]').fill('1');
   await Promise.all([page.waitForResponse(r=>r.url()===url+'/login'&&r.status()===401),page.locator('form button').click()]);
   await page.locator('[role=alert]').waitFor();
   await username.fill('admin');
   await page.locator('input[name=password]').fill('wrong');
   await Promise.all([page.waitForResponse(r=>r.url()===url+'/login'&&r.request().method()==='POST'&&r.status()===401),page.locator('form button').click()]);
   await page.locator('[role=alert]').filter({hasText:'管理密码错误'}).waitFor();
   assert.equal(await username.inputValue(),'');
   await username.fill('admin');
   await page.locator('input[name=password]').fill('1');
   await Promise.all([page.waitForURL(url+'/'),page.locator('form button').click()]);
   assert.notEqual(formOrigin,'null','Native login form sent opaque Origin');
   const cookies=await context.cookies();
   assert(cookies.some(c=>c.name==='homehub_session'&&c.httpOnly&&!c.secure));
   await checkHubEntry(context,true);
   step('mobile cross-site entry, guest and signed session passed');
   await page.goto(url+'/login');
   await page.waitForURL(url+'/');
   const positions=new Map();
   const checkSwitch=async current=>{
    const pages=page.locator('header .page-switch');
    assert.equal(await pages.locator('[aria-current=page]').innerText(),current);
    assert.deepEqual(await pages.locator(':scope > *').allTextContents(),['导航','书签']);
    for(const width of [390,640,768,1280]){
     await page.setViewportSize({width,height:780});
     const rect=await pages.boundingBox();
     const boxes=[rect,await page.locator('header #openSettings').boundingBox(),await page.locator('header').boundingBox()];
     if(current==='导航')positions.set(width,boxes);
     else assert.deepEqual(boxes,positions.get(width),'switch and gear positions must match at '+width);
     assert.ok(rect.x+rect.width<=width&&rect.x+rect.width>width-75&&rect.y<16);
     assert.ok(await page.locator('header').evaluate(el=>el.scrollWidth<=el.clientWidth));
     if(current==='导航')assert.ok((await page.locator('#search').boundingBox()).width>50)
    }
   };
   await checkSwitch('导航');
   await require('./book-tools.cjs').notes(page);
   await page.locator('aside #menu').click();assert.equal(await page.locator('#menu').getAttribute('aria-expanded'),'false');
   await page.locator('#menu').click();
   await page.locator('a[href="/hub"]').click();
   await page.waitForURL(url+'/hub');
   await checkSwitch('书签');
   step('hub and deferred settings');
   await require('./loading.cjs').hub(page,name);
   // Simulate a restart/503 during initial configuration load. A temporary
   // server failure is not a revoked login session.
   const unavailable=async route=>route.fulfill({status:503,contentType:'text/plain',body:'unavailable'});
   await page.route('**/api/config',unavailable);
   await page.reload();
   await page.locator('#connectionNotice').waitFor({state:'visible'});
   assert.equal(new URL(page.url()).pathname,'/hub');
   await page.unroute('**/api/config',unavailable);
   await page.locator('#retryConnection').click();
   await page.locator('#connectionNotice').waitFor({state:'hidden'});
   await page.locator('#openSettings:not([disabled])').waitFor();
   await page.locator('#countAll').waitFor();
   assert.ok((await page.locator('header').boundingBox()).height<=48);
   assert.equal(await page.locator('.bar').isVisible(),false,'Overview should hide inactive service toolbar');
   await page.locator('#openSettings').click();
   await page.locator('#settingsMenu').waitFor();
   assert.equal(await page.locator('#bookEditor,#cardEditor,#backupPage').count(),3);
   assert.ok(await page.locator('#adminStyle').evaluate(el=>el.sheet.cssRules.length>0));
   assert.equal(await page.locator('#settingsMenu small').count(),0,'Redundant menu descriptions removed');
   await require('./book-tools.cjs').cards(page);
   await page.locator('#manageBookmarks').click();
   await page.locator('#bookList button').first().waitFor();
   await page.route('**/api/bookmarks/title',r=>r.fulfill({json:{title:'识别的标题'}}));
   await page.locator('#bookURL').fill('https://example.com/demo');
   await page.locator('#bookStatus').filter({hasText:'已识别'}).waitFor();
   assert.equal(await page.locator('#bookTitle').inputValue(),'识别的标题');
   await page.locator('#closeBook').click();
   await page.locator('#newGroup').click();await page.locator('#groupArea').selectOption('hub');
   assert.equal(await page.locator('#groupAudience').inputValue(),'signed');
   await page.locator('#closeGroup').click();
   await page.locator('#bookList .rowName').first().click();
   await page.locator('#bookList .childRow .rowName').first().click();
   assert.equal(await page.locator('#bookURL').inputValue(),'https://creator.douyin.com/creator-micro/home');
   await page.locator('#closeBook').click();
   await page.locator('#diagnostics').click();
   await page.locator('#logCapture:not([disabled])').waitFor();
   await page.locator('#logCapture').check();
   await page.locator('#logsState').filter({hasText:'已开启'}).waitFor();
   assert.equal(await page.locator('#reportIssue,#reportIssueButton,#diagData').count(),0);
   await page.locator('#logsData').filter({hasText:'browser_capture'}).waitFor();
   await page.locator('#logSearch').fill('nonexistent-debug-event');
   await page.locator('#logsData').filter({hasText:'暂无匹配日志'}).waitFor();
   await page.locator('#logSearch').fill('browser_capture');
   await page.locator('#logsData').filter({hasText:'browser_capture'}).waitFor();
   await page.locator('#logSearch').fill('');
   await page.locator('#logCapture').uncheck();
   await page.locator('#logsState').filter({hasText:'已关闭'}).waitFor();
   page.once('dialog',d=>d.accept());
   await page.locator('#logsClear:not([disabled])').click();
   await page.locator('#logsState').filter({hasText:'日志已清理'}).waitFor();
   assert.equal((await context.request.get(url+'/api/config')).status(),200);
   await page.locator('#closeSettings').click();
   // A disabled adaptive proxy must still give the operator an explicit direct link.
   const deviceURL='http://192.168.240.2/';
   let proxyStatus='secure_cookie_disabled',lanEntry=true,loopbackSetup=false;
   let deviceMode='adapt';
   const mockDeviceConfig=route=>route.fulfill({json:{version:'test',adaptive_proxy_status:proxyStatus,lan_entry:lanEntry,loopback_lan_setup:loopbackSetup,device_top_nav:{origin_ready:proxyStatus==='lan_http_ready'},
    services:[{id:'openwrt',name:'OpenWrt',mode:deviceMode,url:deviceURL}]}});
   await page.route('**/api/config',mockDeviceConfig);
   await page.reload();
   step('on-demand connection report');
   const answerProbe=route=>route.fulfill({json:{service:'openwrt',status:401,duration_ms:12,timings:{tcp_ms:2,http_ms:10}}});
   await page.route('**/api/probe',answerProbe);
   const state=page.locator('[data-status-id=openwrt]');
   await state.waitFor({state:'attached'});
   assert.equal(await page.locator('#probeStyle').textContent(),'');
   await state.click();
   await page.locator('#probeAdvice').filter({hasText:'已连通，需要登录'}).waitFor();
   assert.equal(await page.locator('.probe-steps li').count(),2);
   assert.ok(await page.locator('#probeStyle').evaluate(el=>el.sheet.cssRules.length>0));
   assert.equal(await page.locator('#adminStyle').textContent(),'');
   await page.locator('#probeClose').click();
   await page.unroute('**/api/probe',answerProbe);
   step('deferred calendar, cards and tools');
   await require('./loading.cjs').checkModules(page);
   // Navigation is a device setting, not a grant of HTTP proxy access.
   await page.locator('#openSettings').click();await page.locator('#menuServices').click();
   const navigation=page.locator('#serviceRows [data-field="top_nav"]').first();
   const access=page.locator('#serviceRows [data-field="mode"]').first();
   assert.equal(await navigation.isVisible(),false);
   await page.locator('#serviceRows details summary').first().click();
   assert.equal(await navigation.inputValue(),'');
   await navigation.selectOption('on');
   await page.locator('#serviceRows .nav-status').filter({hasText:'网页代理未就绪'}).waitFor();
   await page.locator('#editor details').last().locator('summary').click();
   await page.locator('#exportJson').click();
   assert.equal(JSON.parse(await page.locator('#config').inputValue())[0].top_nav,'on');
   await navigation.selectOption('off');
   await page.locator('#importJson').click();
   await page.locator('#serviceRows details summary').first().click();
   assert.equal(await navigation.inputValue(),'on');
   await access.selectOption('direct');
   assert.equal(await navigation.isVisible(),false);
   await access.selectOption('adapt');
   assert.equal(await navigation.inputValue(),'');
   await cancelDeviceEditor(page);
   let sentReferrer, sentCookie;
   const serveDevice=route=>{
    const headers=route.request().headers();
    sentReferrer=headers.referer;sentCookie=headers.cookie;
    return route.fulfill({body:'Original device page'});
   };
   await context.route(deviceURL,serveDevice);
   await page.reload();
   const tile=page.locator('.service-tile').filter({hasText:'OpenWrt'});
   const direct=tile.getByRole('link',{name:'新标签页直连'});
   await direct.waitFor();
   assert.equal(await page.locator('#adaptiveNotice').isVisible(),false);
   assert.equal(await direct.getAttribute('href'),deviceURL);
   assert.equal(await direct.getAttribute('rel'),'noopener noreferrer');
   assert.equal(await tile.getByRole('button',{name:'打开设备'}).count(),0);
   assert.equal(await tile.getByRole('button',{name:'测试连接'}).isEnabled(),true);
   const [devicePage]=await Promise.all([context.waitForEvent('page'),direct.click()]);
   await devicePage.getByText('Original device page').waitFor();
   assert.equal(devicePage.url(),deviceURL);
   assert.equal(sentReferrer,undefined);
   assert.equal(sentCookie,undefined);
   assert.equal(await page.getByRole('link',{name:'新标签页直连'}).count(),1);
   await devicePage.close();
   proxyStatus='lan_http_ready';
   await page.reload();
   await tile.getByRole('button',{name:'打开设备'}).waitFor();
   assert.equal(await direct.count(),0);
   assert.equal(await page.locator('#adaptiveNotice').isVisible(),false);
   // The Auto setting does not send a public browser to its own private IPs.
   deviceMode='auto';
   await page.reload();
   await tile.getByRole('button',{name:'打开设备'}).waitFor();
   assert.equal(await direct.count(),0);
   proxyStatus='secure_cookie_disabled';
   lanEntry=false;
   await page.reload();
   await tile.locator('.tile-pilot-hint').waitFor();
   assert.equal(await tile.locator('a[href]').count(),0);
   assert.equal(await tile.getByRole('button',{name:'打开设备'}).count(),1);
   await page.locator('#tabs button[data-id="openwrt"]').click();
   assert.equal(page.url(),url+'/hub');
   assert.equal(await page.locator('iframe').count(),0);
   assert.equal(await page.locator('#lanHTTPSettings').isVisible(),false,'An unverified loopback entry must not offer LAN setup');

   // A verified local alias offers a link to the configured LAN portal,
   // not an enable form, direct device access, or automatic navigation.
   if(new URL(url).hostname==='127.0.0.1'){
    const trustedLAN='http://192.168.240.1:8098';
    let aliasPosts=0;
    const aliasSettings=route=>{
     if(route.request().method()!=='GET')aliasPosts++;
     return route.fulfill({json:{settings:{},available:true,setup:{reason:'loopback_entry'},lan_entry_url:trustedLAN}});
    };
    await page.route(url+'/api/lan-http',aliasSettings);
    loopbackSetup=true;await page.reload();
    await tile.getByRole('button',{name:'检查页内代理'}).click();
    await page.locator('#appLANCode').filter({hasText:'loopback_entry'}).waitFor();
    assert.equal(await tile.locator('a[href]').count(),0);
    assert.equal(await page.locator('iframe').count(),0);
    assert.equal(page.url(),url+'/hub');
    assert.equal(await page.locator('#appLANEntry').getAttribute('href'),trustedLAN);
    assert.equal(await page.locator('#appLANSave').isVisible(),false);
    assert.equal(await page.locator('#appLANPassword').isVisible(),false);
    assert.equal(aliasPosts,0);
    await page.locator('#appLANClose').click();
    await page.unroute(url+'/api/lan-http',aliasSettings);
    loopbackSetup=false;await page.reload();
   }

   // Editing unrelated fields must not silently convert legacy services.
   await page.locator('#openSettings').click();await page.locator('#menuServices').click();
   const editor=page.locator('#editor');
   const modes=['strip','prefix','browser','adapt','auto','direct'];
   const old=modes.map((mode,i)=>({id:'service-'+i,name:'Service '+i,mode,url:deviceURL}));
   await editor.locator('#config').evaluate(node=>{node.parentElement.open=true});
   await editor.locator('#config').fill(JSON.stringify(old));
   await editor.locator('#importJson').click();
   const selects=editor.locator('#serviceRows [data-field=mode]');
   assert.equal(await selects.count(),0);
   await editor.locator('#toggleDevices').click();
   assert.deepEqual(await selects.first().locator('option').allTextContents(),['自动','局域网','代理']);
   assert.deepEqual(await selects.evaluateAll(ns=>ns.map(n=>n.value)),['adapt','adapt','adapt','adapt','auto','direct']);
   await editor.locator('#serviceRows input[data-field=name]').first().fill('Renamed');
   await editor.locator('#exportJson').click();
   assert.deepEqual(JSON.parse(await editor.locator('#config').inputValue()).map(s=>s.mode),modes);
   await selects.first().selectOption('auto');
   await editor.locator('#addService').click();
   assert.equal(await selects.last().inputValue(),'auto');
   await editor.locator('#exportJson').click();
   assert.equal(JSON.parse(await editor.locator('#config').inputValue())[0].mode,'auto');
   await cancelDeviceEditor(page);
   const localHub='http://192.168.240.1:8098/';
   proxyStatus='secure_cookie_disabled';deviceMode='adapt';lanEntry=false;
   const portalHTML=await (await context.request.get(url+'/hub')).text();
   // Keep the fake LAN origin entirely offline. In particular, when config
   // resolves before DOMContentLoaded the device images delay window.load.
   const scriptPath=portalHTML.match(/src="(\/api\/ui\/[a-f0-9]{64}\.js)"/)[1];
   const asset=await context.request.get(url+scriptPath);
   assert.equal(asset.status(),200);
   const scriptBody=await asset.body();
   step('LAN setup and logout');
   const adminPath=portalHTML.match(/data-admin="(\/api\/ui\/[a-f0-9]{64}\.js)"/)[1];
   const adminAsset=await context.request.get(url+adminPath);
   assert.equal(adminAsset.status(),200);
   const adminBody=await adminAsset.body();
   let adminReads=0;
   await page.route(localHub+'**',route=>route.abort());
   await page.route(localHub,route=>route.fulfill({contentType:'text/html',body:portalHTML}));
   await page.route(localHub+'device-icon/*',route=>route.fulfill({status:204}));
   await page.route(localHub+'api/**',route=>route.fulfill({json:{}}));
   await page.route(localHub+scriptPath.slice(1),route=>route.fulfill({contentType:'text/javascript',body:scriptBody}));
   await page.route(localHub+adminPath.slice(1),route=>{adminReads++;return route.fulfill({contentType:'text/javascript',body:adminBody})});
   for(const name of ['access','search']){
    const path=await page.locator('#hubUI').getAttribute('data-'+name);
    assert.ok(path&&portalHTML.includes(path));
    const asset=await context.request.get(url+path);
    assert.equal(asset.status(),200);
    const body=await asset.body();
    await page.route(localHub+path.slice(1),route=>route.fulfill({contentType:'text/javascript',body}))
   }
   await page.route(localHub+'api/config',mockDeviceConfig);
   await page.goto(localHub);
   await direct.waitFor();
   assert.equal(adminReads,0);
   await page.evaluate(()=>document.querySelector('#devicePicker').click());
   await page.locator('#deviceChoices button').first().waitFor();
   await page.locator('#closeDevices').click();
   assert.equal(adminReads,0,'device picker works before opening administration');
   assert.equal(await direct.getAttribute('href'),deviceURL);
   const [fallbackPage]=await Promise.all([context.waitForEvent('page'),direct.click()]);
   await fallbackPage.getByText('Original device page').waitFor();
   await fallbackPage.close();

   // The suggested private range is not an authorization. No POST on setup,
   // cancel, missing confirmation or when the direct peer cannot be verified.
   const suggestion={origin:new URL(localHub).origin,subnet:'192.168.240.0/27'};
   const posts=[];
   let socketPath;
   await page.route(localHub+'api/lan-http',route=>{
    if(route.request().method()==='GET')return route.fulfill({json:{settings:{origin:'',subnet:''},available:true,
     setup:{reason:lanEntry?'ready':'peer_outside_auto_scope',socket_path:socketPath},suggestion:lanEntry?suggestion:null}});
    posts.push(route.request().postDataJSON());proxyStatus='lan_http_ready';
    return route.fulfill({json:suggestion});
   });
   const setup=tile.getByRole('button',{name:'启用页内代理'});
   await setup.click();
   await page.locator('#appLANCode').filter({hasText:'peer_outside_auto_scope'}).waitFor();
   assert.match(await page.locator('#appLANMessage').textContent(),/可能是跨网段访问或容器改写/);
   assert.equal(await page.locator('#appLANSave').isVisible(),false);
   assert.equal(await page.locator('#appLANPassword').isVisible(),false);
   assert.equal(page.url(),localHub);
   assert.equal(posts.length,0);
   await page.locator('#appLANClose').click();
   socketPath={peer_vs_default_gateway:'matches_socket_interface_gateway',peer_vs_interface:'same_socket_prefix',entry_vs_socket_local:'different_address'};
   await setup.click();
   await page.locator('#appLANMessage').filter({hasText:'容器接收接口的默认网关一致'}).waitFor();
   assert.equal(await page.locator('#appLANSave').isVisible(),false);
   assert.equal(await page.locator('#appLANPassword').isVisible(),false);
   assert.equal(page.url(),localHub);
   assert.equal(posts.length,0);
   await page.locator('#appLANClose').click();
   socketPath=undefined;
   lanEntry=true;
   await page.reload();
   await page.locator('#openSettings').click();await page.locator('#menuServices').click();
   await page.locator('#serviceRows details summary').first().click();
   await navigation.selectOption('on');
   await page.locator('#serviceRows [data-field=setup-proxy]').click();
   await page.locator('#appLANFields').waitFor();
   assert.equal(await page.locator('#appLANOrigin').inputValue(),suggestion.origin);
   assert.equal(await page.locator('#appLANSubnet').inputValue(),suggestion.subnet);
   assert.equal(await page.locator('#appLANAck').isChecked(),false);
   await page.locator('#appLANPassword').fill('fixture');
   await page.locator('#appLANSave').click();
   await page.locator('#appLANMessage').filter({hasText:'确认没有公网入口'}).waitFor();
   assert.equal(posts.length,0);
   await page.locator('#appLANAck').check();
   await page.locator('#appLANSave').click();
   await page.locator('#lanHTTPSettings').waitFor({state:'hidden'});
   assert.equal(await navigation.inputValue(),'on','LAN save must preserve draft');
   assert.equal(await page.locator('#serviceRows .nav-status').isVisible(),false);
   assert.deepEqual(posts,[{settings:suggestion,password:'fixture',otp:'',lan_only:true}]);
   await cancelDeviceEditor(page);
   await tile.getByRole('button',{name:'打开设备'}).waitFor();
   proxyStatus='secure_cookie_disabled';
   await page.reload();
   await page.route(localHub+'p/openwrt/',route=>route.fulfill({body:'Proxied device'}));
   await setup.click();
   await page.locator('#appLANFields').waitFor();
   assert.equal(await page.locator('#appLANPassword').inputValue(),'');
   assert.equal(await page.locator('#appLANAck').isChecked(),false);
   await page.locator('#appLANAck').check();
   await page.locator('#appLANPassword').fill('fixture');
   await page.locator('#appLANSave').click();
   await page.waitForURL(localHub+'p/openwrt/');
   assert.equal(context.pages().length,1);
   assert.equal(posts.length,2);
   await page.goto(url+'/hub');
   await context.unroute(deviceURL,serveDevice);
   await page.unroute('**/api/config',mockDeviceConfig);

   // Browser form logout must also work with the homepage referrer policy.
   await page.locator('#openSettings').click();
   await Promise.all([page.waitForURL(url+'/'),page.getByRole('button',{name:'退出登录',exact:true}).click()]);
   assert.equal(await page.locator('a[href="/hub"]').count(),0);
   assert.equal((await context.request.get(url+'/api/config')).status(),401);
   console.log(name+': native HTTP form login, redirect and logout passed');
   await context.close();
  }finally{
   try{await browser?.close()}finally{clearTimeout(timeout)}
  }
 }
})().catch(e=>{console.error(e);process.exitCode=1});
