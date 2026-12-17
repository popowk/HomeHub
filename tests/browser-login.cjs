const { chromium, firefox, webkit }=require('playwright');
const assert=require('node:assert/strict');
const url=process.env.HOMEHUB_TEST_URL||'http://127.0.0.1:18098';
(async()=>{
 for(const [name,engine] of Object.entries({chromium,firefox,webkit})){
  const browser=await engine.launch({headless:true});
  try{
   const context=await browser.newContext();
   const page=await context.newPage();
   let formOrigin;
   page.on('request',r=>{if(r.url()===url+'/login'&&r.method()==='POST')formOrigin=r.headers().origin});
   const response=await page.goto(url+'/login');
   assert.equal(response.headers()['referrer-policy'],'same-origin');
   await page.locator('input[name=password]').fill('wrong');
   await Promise.all([page.waitForResponse(r=>r.url()===url+'/login'&&r.request().method()==='POST'&&r.status()===401),page.locator('form button').click()]);
   await page.locator('[role=alert]').filter({hasText:'管理密码错误'}).waitFor();
   await page.locator('input[name=password]').fill('1');
   await Promise.all([page.waitForURL(url+'/'),page.locator('form button').click()]);
   assert.notEqual(formOrigin,'null','Native login form sent opaque Origin');
   const cookies=await context.cookies();
   assert(cookies.some(c=>c.name==='homehub_session'&&c.httpOnly&&!c.secure));
   await page.goto(url+'/login');
   await page.waitForURL(url+'/');
   // Simulate a restart/503 during initial configuration load. A temporary
   // server failure is not a revoked login session.
   const unavailable=async route=>route.fulfill({status:503,contentType:'text/plain',body:'unavailable'});
   await page.route('**/api/config',unavailable);
   await page.reload();
   await page.locator('#connectionNotice').waitFor({state:'visible'});
   assert.equal(new URL(page.url()).pathname,'/');
   await page.unroute('**/api/config',unavailable);
   await page.locator('#retryConnection').click();
   await page.locator('#connectionNotice').waitFor({state:'hidden'});
   await page.locator('#openSettings:not([disabled])').waitFor();
   await page.locator('#countAll').waitFor();
   await page.locator('#overviewManage:not([disabled])').waitFor();
   assert.equal(await page.locator('.bar').isVisible(),false,'Overview should hide inactive service toolbar');
   await page.locator('#openSettings').click();
   await page.locator('#settingsMenu').waitFor();
   assert.equal(await page.locator('#settingsMenu small').count(),0,'Redundant menu descriptions removed');
   await page.locator('#closeSettings').click();
   await page.locator('#openLogs').click();
   await page.locator('#logCapture:not([disabled])').waitFor();
   await page.locator('#logCapture').check();
   await page.locator('#logsState').filter({hasText:'已开启'}).waitFor();
   await page.locator('#reportIssueButton').click();
   await page.locator('#logsData').filter({hasText:'browser_user_report'}).waitFor();
   await page.locator('#logSearch').fill('nonexistent-debug-event');
   await page.locator('#logsData').filter({hasText:'暂无匹配日志'}).waitFor();
   await page.locator('#logSearch').fill('browser_user_report');
   await page.locator('#logsData').filter({hasText:'browser_user_report'}).waitFor();
   await page.locator('#logSearch').fill('');
   await page.locator('#logCapture').uncheck();
   await page.locator('#logsState').filter({hasText:'已关闭'}).waitFor();
   page.once('dialog',d=>d.accept());
   await page.locator('#logsClear:not([disabled])').click();
   await page.locator('#logsState').filter({hasText:'日志已清理'}).waitFor();
   assert.equal((await context.request.get(url+'/api/config')).status(),200);
   await page.locator('#logsClose').click();
   // A disabled adaptive proxy must still give the operator an explicit direct link.
   const deviceURL='http://192.168.240.2/';
   let proxyStatus='secure_cookie_disabled',lanEntry=true;
   let deviceMode='adapt';
   const mockDeviceConfig=route=>route.fulfill({json:{version:'test',adaptive_proxy_status:proxyStatus,lan_entry:lanEntry,
    services:[{id:'openwrt',name:'OpenWrt',mode:deviceMode,url:deviceURL}]}});
   await page.route('**/api/config',mockDeviceConfig);
   // Navigation is a device setting, not a grant of HTTP proxy access.
   await page.reload();
   await page.locator('#overviewManage:not([disabled])').click();
   const navigation=page.locator('#serviceRows [data-field="top_nav"]').first();
   const access=page.locator('#serviceRows [data-field="mode"]').first();
   assert.equal(await navigation.inputValue(),'');
   await navigation.selectOption('on');
   await page.locator('#serviceRows .nav-status').filter({hasText:'网页代理未就绪'}).waitFor();
   await page.locator('#editor details').last().locator('summary').click();
   await page.locator('#exportJson').click();
   assert.equal(JSON.parse(await page.locator('#config').inputValue())[0].top_nav,'on');
   await navigation.selectOption('off');
   await page.locator('#importJson').click();
   assert.equal(await navigation.inputValue(),'on');
   await access.selectOption('direct');
   assert.equal(await navigation.isVisible(),false);
   await access.selectOption('adapt');
   assert.equal(await navigation.inputValue(),'');
   await page.locator('#cancel').click();
   let sentReferrer, sentCookie;
   const serveDevice=route=>{
    const headers=route.request().headers();
    sentReferrer=headers.referer;sentCookie=headers.cookie;
    return route.fulfill({body:'Original device page'});
   };
   await context.route(deviceURL,serveDevice);
   await page.reload();
   const tile=page.locator('.service-tile').filter({hasText:'OpenWrt'});
   const direct=tile.getByRole('link',{name:'局域网直连'});
   await direct.waitFor();
   await page.locator('#adaptiveSummary').filter({hasText:'未配置局域网 HTTP 代理'}).click();
   await page.locator('#adaptiveAdvice').filter({hasText:'HOMEHUB_LAN_HTTP_ADAPT_SUBNET'}).waitFor();
   assert.equal(await direct.getAttribute('href'),deviceURL);
   assert.equal(await direct.getAttribute('rel'),'noopener noreferrer');
   assert.equal(await tile.getByRole('button',{name:'进入设备'}).count(),0);
   assert.equal(await tile.getByRole('button',{name:'测试连接'}).isEnabled(),true);
   const [devicePage]=await Promise.all([context.waitForEvent('page'),direct.click()]);
   await devicePage.getByText('Original device page').waitFor();
   assert.equal(devicePage.url(),deviceURL);
   assert.equal(sentReferrer,undefined);
   assert.equal(sentCookie,undefined);
   assert.equal(await page.getByRole('link',{name:'局域网直连'}).count(),1);
   await devicePage.close();
   proxyStatus='lan_http_ready';
   await page.reload();
   await tile.getByRole('button',{name:'进入设备'}).waitFor();
   assert.equal(await direct.count(),0);
   await page.locator('#adaptiveSummary').filter({hasText:'已启用局域网 HTTP 代理'}).waitFor();
   assert.equal(await tile.getByRole('link',{name:'独立打开'}).getAttribute('href'),'/p/openwrt/');
   // The Auto setting does not send a public browser to its own private IPs.
   deviceMode='auto';
   await page.reload();
   await direct.waitFor();
   assert.equal(await tile.getByRole('link',{name:'改用代理'}).getAttribute('href'),'/p/openwrt/');
   lanEntry=false;
   await page.reload();
   await tile.locator('.tile-pilot-hint').waitFor();
   assert.equal(await tile.locator('a[href]').count(),0);
   assert.equal(await tile.getByRole('button',{name:'进入设备'}).count(),0);
   await page.locator('#tabs button[data-id="openwrt"]').click();
   assert.equal(page.url(),url+'/');
   assert.equal(await page.locator('iframe').count(),0);

   // Editing unrelated fields must not silently convert legacy services.
   await page.locator('#overviewManage').click();
   const editor=page.locator('#editor');
   const modes=['strip','prefix','browser','adapt','auto','direct'];
   const old=modes.map((mode,i)=>({id:'service-'+i,name:'Service '+i,mode,url:deviceURL}));
   await editor.locator('#config').evaluate(node=>{node.parentElement.open=true});
   await editor.locator('#config').fill(JSON.stringify(old));
   await editor.locator('#importJson').click();
   const selects=editor.locator('#serviceRows [data-field=mode]');
   assert.deepEqual(await selects.first().locator('option').allTextContents(),['自动','局域网','代理']);
   assert.deepEqual(await selects.evaluateAll(ns=>ns.map(n=>n.value)),['adapt','adapt','adapt','adapt','auto','direct']);
   await editor.locator('#serviceRows input').nth(1).fill('Renamed');
   await editor.locator('#exportJson').click();
   assert.deepEqual(JSON.parse(await editor.locator('#config').inputValue()).map(s=>s.mode),modes);
   await selects.first().selectOption('auto');
   await editor.locator('#addService').click();
   assert.equal(await selects.last().inputValue(),'auto');
   await editor.locator('#exportJson').click();
   assert.equal(JSON.parse(await editor.locator('#config').inputValue())[0].mode,'auto');
   await editor.locator('#cancel').click();
   await context.unroute(deviceURL,serveDevice);
   await page.unroute('**/api/config',mockDeviceConfig);

   // Browser form logout must also work with the homepage referrer policy.
   await Promise.all([page.waitForURL(url+'/login'),page.locator('form[action="/logout"] button').click()]);
   assert.equal((await context.request.get(url+'/api/config')).status(),401);
   console.log(name+': native HTTP form login, redirect and logout passed');
   await context.close();
  }finally{await browser.close()}
 }
})().catch(e=>{console.error(e);process.exitCode=1});
