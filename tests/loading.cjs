const assert=require('node:assert/strict');
const {gzipSync}=require('node:zlib');

// Same catalog and viewport. Stub only the icon bytes to avoid making any
// third-party requests. Compare the old native lazy threshold to the new one.
exports.navigation=async (context,origin,name)=>{
 const page=await context.newPage();
 const icons=new Set();
 try{
  await page.setViewportSize({width:390,height:780});
  await page.route('**/site-icon/*',route=>{
   icons.add(route.request().url());
   return route.fulfill({contentType:'image/svg+xml',body:'<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>'})
  });
  const response=await context.request.get(origin+'/');
  assert.equal(response.status(),200);
  const markup=await response.text();
  const normal=markup.replace(/fetchpriority="low" data-icon="\/site-icon\//g,'src="/site-icon/');
  assert.notEqual(normal,markup);
  await page.route(origin+'/baseline-icons',r=>r.fulfill({contentType:'text/html; charset=utf-8',body:normal}));
  await page.goto(origin+'/baseline-icons');
  await page.waitForTimeout(450);
  const native=icons.size;
  icons.clear();
  await page.goto(origin+'/');
  await page.locator('.site').first().locator('img.ready').waitFor({state:'attached',timeout:5000});
  await page.waitForTimeout(450);
  const count=icons.size;
  const cards=page.locator('a.site'),last=cards.last();
  console.log(name+' navigation, 390x780, '+await cards.count()+' bookmarks: native lazy='+native+', near viewport='+count+' distinct icon requests');
  assert.ok(count>0&&count<32);
  assert.equal(await last.locator('img').getAttribute('src'),null);
  const lastName=await last.locator('b').textContent();
  await page.locator('#search').fill(lastName);
  await last.locator('img.ready').waitFor({state:'attached',timeout:5000});
  await page.locator('#search').fill('');
  const next=cards.nth((await cards.count())-4);
  await next.scrollIntoViewIfNeeded();
  await next.locator('img.ready').waitFor({state:'attached',timeout:5000});
  assert.ok(icons.size>count)
 }finally{await page.close()}
};

exports.hub=async (page,name)=>{
 const shell=await page.content();
 assert.equal(await page.locator('#bookEditor,#cardEditor,#backupPage,#sitePanel,#bookList,#notifyDetails,#batchPanel,#networkDialog').count(),0);
 assert.ok(await page.locator('#toolStyle').evaluate(el=>el.sheet.cssRules.length>0));
 assert.equal(await page.locator('#adminStyle').textContent(),'');
 assert.ok(shell.includes('adminFragment0'));
 if(name!=='chromium')return;
 const response=await page.request.get(new URL('/hub',page.url()).href);
 assert.equal(response.status(),200);
 const html=await response.text();
 // The onerror attribute contains an arrow, so '>' is not a tag boundary.
 const start=html.indexOf('<script id="hubUI"');
 const end=html.indexOf('</script>',start);
 assert.ok(start>=0&&end>start,'expected the deferred UI script');
 const src=html.slice(start,end+'</script>'.length);
 // For a like-for-like comparison, leave all the current styles and editor
 // markup inline, as the pre-split page did. Use the same bundle tag.
 const full=require('./hub-page.cjs').replace(/<script id="hubUI">[\s\S]*?<\/script>/,()=>src);
 const path=await page.locator('#hubUI').getAttribute('src');
 const js=await page.request.get(new URL(path,page.url()).href);
 assert.equal(js.status(),200);
 const early=await js.body();
 for(const fn of ['refreshLogs','initLayouts','submitNotify','adminPage','addAccount','addTopNavSetting','showProbeReport'])assert.ok(!early.includes('function '+fn+'('),fn+' loaded early');
 console.log('Initial hub (HTML + script): '+(Buffer.byteLength(html)+early.length)+' B, '+(gzipSync(html).length+gzipSync(early).length)+' B gzipped');
 const measure=s=>Buffer.byteLength(s)+' B ('+gzipSync(s).length+' B gzipped)';
 console.log('Hub HTML, same UI inline vs split: '+measure(full)+' vs '+measure(html));
 assert.ok(Buffer.byteLength(html)<Buffer.byteLength(full)*.70);
 assert.ok(html.indexOf(src)<html.indexOf('<style>'))
};
