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
   // Browser form logout must also work with the homepage referrer policy.
   await Promise.all([page.waitForURL(url+'/login'),page.locator('form[action="/logout"] button').click()]);
   assert.equal((await context.request.get(url+'/api/config')).status(),401);
   console.log(name+': native HTTP form login, redirect and logout passed');
   await context.close();
  }finally{await browser.close()}
 }
})().catch(e=>{console.error(e);process.exitCode=1});
