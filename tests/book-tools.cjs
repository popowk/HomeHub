const assert=require('node:assert/strict');

exports.search=async page=>{
 assert.equal(await page.locator('.note-open').count(),0);
 await page.locator('#search').fill('硬盘 & NAS');
 await page.evaluate(()=>{
  window.searchTabs=[];window.realOpen=window.open;
  window.open=()=>({location:{replace:url=>window.searchTabs.push(url)}})
 });
 await page.locator('#search').press('Control+Enter');
 const term=encodeURIComponent('硬盘 & NAS');
 assert.deepEqual(await page.evaluate(()=>window.searchTabs),['https://www.baidu.com/s?wd='+term,'https://www.bing.com/search?q='+term]);
 assert.equal(await page.locator('#engine').inputValue(),'local');
 await page.locator('#engine').selectOption('multi');
 await page.locator('#multiOptions').click();
 await page.locator('#multiSheet input[value="google"]').check();
 await page.locator('#multiSheet button[value="save"]').click();
 assert.equal(await page.locator('#multiSheet').isVisible(),false);
 assert.equal(await page.locator('#engine').inputValue(),'multi');
 assert.equal(await page.locator('#search').inputValue(),'硬盘 & NAS');
 assert.equal(await page.locator('#search').getAttribute('placeholder'),'百度 + 必应 + Google');
 await page.evaluate(()=>{window.open=()=>null});
 await page.locator('#search').press('Enter');
 assert.equal(await page.locator('#multiSheet').isVisible(),true);
 await page.locator('#multiSheet .retry a').last().waitFor({timeout:3000});
 assert.equal(await page.locator('#multiSheet .retry a').count(),3);
 assert.equal(await page.locator('#multiSheet .retry a').last().getAttribute('href'),'https://www.google.com/search?q='+term);
 await page.locator('#multiSheet button[value="close"]').click();
 await page.evaluate(()=>{window.open=window.realOpen});
 await page.locator('#engine').selectOption('local');
 await page.locator('#search').fill('')
};

exports.notes=async page=>{
 const first=page.locator('.book-tile').first();
 await first.locator('a.site').dispatchEvent('contextmenu');
 const editor=page.locator('.note-sheet textarea:enabled');
 await editor.fill('一行\n<备注>');
 await page.locator('.note-sheet button[type=submit]').click();
 await first.locator('.noted').waitFor({state:'attached'});
 await page.reload();
 await first.locator('.noted').click();
 await editor.waitFor();
 assert.equal(await editor.inputValue(),'一行\n<备注>');
 await editor.fill('');
 await page.locator('.note-sheet button[type=submit]').click();
 await page.locator('.note-sheet').waitFor({state:'hidden'});
 assert.equal(await first.locator('.noted').count(),0)
};

exports.cards=async page=>{
 const dialog=page.locator('#cardEditor');
 const select=dialog.locator('#cardSelect');
 const response={values:[{label:'空闲',value:'0',unit:'GB'}]};
 const mock=async route=>{
  const body=route.request().method()==='POST'?route.request().postDataJSON():null;
  if(body?.action==='test')return route.fulfill({json:response});
  return route.fallback()
 };
 await page.route('**/api/cards',mock);
 await page.route('**/api/card-values',route=>route.fulfill({json:response}));
 await page.locator('#manageCards').click();
 await dialog.locator('#cardControls:enabled').waitFor();
 await page.setViewportSize({width:360,height:750});
 await dialog.locator('#cardName').fill('剩余空间');
 await dialog.locator('#cardURL').fill('https://api.example.org/status');
 await dialog.locator('#cardAuth').selectOption('bearer');
 await dialog.locator('#cardToken').fill('test-api-value');
 await dialog.locator('#addField').click();
 await dialog.locator('#cardFields button').last().click();
 await dialog.locator('[data-key=label]').fill('空闲');
 await dialog.locator('[data-key=path]').fill('data.free');
 await dialog.locator('[data-key=unit]').fill('GB');
 assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1));
 await dialog.locator('#testCard').click();
 await dialog.locator('#cardStatus').filter({hasText:'0GB'}).waitFor();
 await dialog.locator('button[type=submit]').click();
 await dialog.locator('#cardStatus').filter({hasText:'已保存'}).waitFor();
 assert.equal(await dialog.locator('#cardToken').inputValue(),'');
 assert.equal(await select.locator('option').count(),2);
 await dialog.locator('#closeCards').click();
 await page.locator('#apiCards .api-row b').filter({hasText:'0 GB'}).waitFor({state:'attached'});
 await page.locator('#manageCards').click();
 await dialog.locator('#cardControls:enabled').waitFor();
 assert.equal(await dialog.locator('#cardName').inputValue(),'剩余空间');
 page.once('dialog',d=>d.accept());
 await dialog.locator('#deleteCard').click();
 await dialog.locator('#cardStatus').filter({hasText:'已删除'}).waitFor();
 assert.equal(await page.locator('#apiCards .api-strip').count(),0);
 await dialog.locator('#closeCards').click();
 await page.unroute('**/api/cards',mock);
 await page.unroute('**/api/card-values');
 await page.setViewportSize({width:1280,height:780})
};
