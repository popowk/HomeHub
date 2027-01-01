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
 for(const id of ['adminStyle','probeStyle','toolsStyle']){
  assert.equal(await page.locator('#'+id).textContent(),'')
 }
 assert.equal(await page.locator('#appLANPassword,#pinPassword,#passwordForm,#serviceRows,#costForm').count(),0);
 assert.ok(shell.includes('adminFragment0'));
 assert.equal(await page.locator('#calendarToggle,#monthPanel,#weatherTile,#toolTabs,#probeDetails,#probeCopy,#splitDialog,#remoteDialog,#manageCards').count(),0);
 assert.equal(await page.locator('#skyStyle').textContent(),'');
 await page.locator('#openSettings:not([disabled])').waitFor();
 // Exercise a real conditional GET. WebKit cannot synthesize a 304 via routing.
 const result=await page.evaluate(async()=>{
  invalidateStatus();
  await refreshStatus();
  let unchanged=false;
  // A real monitor round can finish between the two requests.
  for(let i=0;i<3&&!unchanged;i++){
   const before=statusMap,tag=statusTag;
   showConnection('offline');
   await refreshStatus();
   unchanged=!!tag&&tag===statusTag&&before===statusMap&&$('connectionNotice').hidden
  }
  const initial=statusMap;
  watchVisibility();pollOverview();
  const quiet=!polling;
  clearTimeout(statusTimer);statusTimer=undefined;statusDue=0;
  invalidateStatus();
  const stale=pollOverview();
  invalidateStatus();
  await stale;
  const skipped=initial===statusMap&&statusTimer!==undefined&&!statusTag;
  await refreshStatus();
  const reloaded=!!statusTag&&initial!==statusMap&&$('connectionNotice').hidden;
  return {unchanged,quiet,skipped,reloaded}
 });
 assert.deepEqual(result,{unchanged:true,quiet:true,skipped:true,reloaded:true});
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
 for(const fn of ['refreshLogs','initLayouts','submitNotify','adminPage','addAccount','addTopNavSetting','editorMode','modeName','showProbeReport','lanSetupAdvice','listDevices','arithmetic','expenseSummary','drawMonth'])assert.ok(!early.includes('function '+fn+'('),fn+' loaded early');
 console.log('Initial hub (HTML + script): '+(Buffer.byteLength(html)+early.length)+' B, '+(gzipSync(html).length+gzipSync(early).length)+' B gzipped');
 assert.ok(!html.includes('#deviceChoices :is('),'search result styles must be deferred');
 const total=Buffer.byteLength(html)+early.length,compressed=gzipSync(html).length+gzipSync(early).length;
 const inlineScripts=[...html.matchAll(/<script(?![^>]*src=)[^>]*>([\s\S]*?)<\/script>/g)].map(m=>m[1]);
 const inline=Buffer.byteLength(inlineScripts.join(''));
 console.log('Hub core asset '+early.length+' B, inline scripts '+inline+' B; enabled widget and card modules measured separately');
 assert.ok(early.length<=115088/2,'core script must fit half the v0.1.261 size');
 assert.ok(total<96284&&compressed<33047,'default first load must stay below v0.1.268, raw and gzip');
 const sizes=await Promise.all(['widget','cards'].map(async name=>{
  const asset=await page.request.get(new URL(await page.locator('#hubUI').getAttribute('data-'+name),page.url()).href);
  assert.equal(asset.status(),200);
  const bytes=await asset.body();
  return [bytes.length,gzipSync(bytes).length]
 }));
 const extended=total+sizes[0][0]+sizes[1][0],extendedGzip=compressed+sizes[0][1]+sizes[1][1];
 console.log('Hub plus widget and API card scripts: '+extended+' B, '+extendedGzip+' B gzipped');
 assert.ok(extended<119837&&extendedGzip<42140);
 const sky=full.match(/<style id="skyStyle">[\s\S]*?<\/style>/)[0];
 const weather=html.replace('<style id="skyStyle"></style>',()=>sky);
 assert.ok(weather.length>html.length);
 console.log('Hub with weather scene, widgets and API cards: '+(extended+Buffer.byteLength(weather)-Buffer.byteLength(html))+' B, '+(extendedGzip+gzipSync(weather).length-gzipSync(html).length)+' B gzipped');
 const measure=s=>Buffer.byteLength(s)+' B ('+gzipSync(s).length+' B gzipped)';
 console.log('Hub HTML, same UI inline vs split: '+measure(full)+' vs '+measure(html));
 assert.ok(Buffer.byteLength(html)<Buffer.byteLength(full)*.70);
 assert.ok(html.indexOf(src)<html.indexOf('<style>'))
};

exports.checkModules=async page=>{
 const trends=route=>route.fulfill({json:{groups:[{source:'ithome',items:[{title:'Test story',url:'https://example.com/fixture'}]}]}});
 let reads=0;
 const cards=route=>{reads++;return route.fulfill({json:{values:[{label:'Count',value:'46'}]}})};
 await page.route('**/api/trends',trends);
 await page.route('**/api/card-values',cards);
 await page.evaluate(()=>{
  applySite({...siteInfo,widgets:{calendar:true,trends:true,costs:true}});
  showCards([{id:'fixture',title:'Fixture',interval:300}])
 });
 await page.locator('#apiCards .api-row').filter({hasText:'46'}).waitFor();
 const kept=await page.evaluate(async()=>{
  const root=$('apiCards').firstElementChild;
  await loadDirectLinks();
  return root===$('apiCards').firstElementChild&&root.textContent.includes('46')
 });
 assert.ok(kept);
 assert.equal(reads,1);
 await page.locator('#calendarToggle').click();
 await page.locator('#monthGrid .day-number').first().waitFor();
 assert.equal(await page.locator('#costForm').count(),0);
 await page.locator('#trendsToggle').click();
 await page.locator('.headline').filter({hasText:'Test story'}).waitFor();
 assert.equal(await page.locator('#monthPanel').isVisible(),false);
 assert.ok(await page.locator('#toolsStyle').evaluate(e=>e.sheet.cssRules.length>0));
 assert.equal(await page.locator('#adminStyle').textContent(),'');
 await page.locator('#toolClose').click();
 await page.evaluate(async()=>{
  paintSky(document.body,'rain');
  await uiBundles.get('sky')
 });
 assert.match(await page.locator('#skyStyle').textContent(),/@keyframes sky-rain/);
 assert.notEqual(await page.locator('body > .weather-sky').evaluate(el=>getComputedStyle(el).backgroundImage),'none');
 await page.evaluate(()=>paintSky(document.body,''));
 await page.evaluate(()=>{applySite({...siteInfo,widgets:{}});showCards([])});
 await page.locator('#dayStrip').waitFor({state:'hidden'});
 await page.unroute('**/api/trends',trends);
 await page.unroute('**/api/card-values',cards)
};
