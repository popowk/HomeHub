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
   // Browser form logout must also work with the homepage referrer policy.
   await Promise.all([page.waitForURL(url+'/login'),page.locator('form[action="/logout"] button').click()]);
   assert.equal((await context.request.get(url+'/api/config')).status(),401);
   console.log(name+': native HTTP form login, redirect and logout passed');
   await context.close();
  }finally{await browser.close()}
 }
})().catch(e=>{console.error(e);process.exitCode=1});
