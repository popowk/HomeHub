// Synthetic, single HTTPS ingress. No DNS, real devices or credentials.
const assert=require('node:assert/strict');
const fs=require('node:fs'),path=require('node:path');
const read=name=>fs.readFileSync(path.join(__dirname,'../cmd/homehub',name),'utf8');
const html=require('./hub-page.cjs'),bridge=read('query_workspace.js');
module.exports=async function rootTabs(browser){
 const ctx=await browser.newContext(),origin='https://single.test';
 const services=[{id:'ha',name:'Home Assistant',url:'http://192.168.2.4/',mode:'auto'},
  {id:'nas',name:'NAS',url:'http://192.168.2.5/',mode:'auto'}];
 const device_routes={ha:'ha.'+'A'.repeat(22),nas:'nas.'+'B'.repeat(22)};
 const sockets=[],errors=[];
 try{
  await ctx.routeWebSocket('**/api/websocket*',ws=>{
   const u=new URL(ws.url()),tag=u.searchParams.get('hh');
   sockets.push([u.protocol,u.host,tag]);
   ws.onMessage(()=>ws.send(tag||'missing'))
  });
  await ctx.route('**/*',async route=>{
   const req=route.request(),u=new URL(req.url()),tag=u.searchParams.get('hh');
   if(u.origin!==origin){errors.push('external request');return route.abort()}
   if(tag){
    const device=services.find(d=>device_routes[d.id]===tag);
    if(!device){errors.push('unknown device');return route.abort()}
    if(u.searchParams.has('__hh_bridge'))return route.fulfill({contentType:'application/javascript',body:bridge});
    if(device.id==='peerbanhelper'&&u.pathname==='/style/github-markdown-css.css')return route.fulfill({contentType:'text/css',body:'.markdown-body{color:blue}'});
    if(u.pathname==='/webapi/entry.cgi')return route.fulfill({json:{tag,body:req.postData()}});
    if(u.pathname==='/synoscgi.sock/socket.io/')return route.fulfill({json:{tag,transport:u.searchParams.get('transport')}});
    if(u.pathname==='/api/config')return route.fulfill({json:{tag,method:req.method(),auth:req.headers()['x-homehub-application-auth']}});
    if(u.pathname==='/')return route.fulfill({contentType:'text/html',body:
     '<head><script src="/?__hh_bridge=1&amp;hh='+tag+'" data-device="'+tag+'" data-cookie="hhp_'+tag+'__" data-origin="'+new URL(device.url).origin+'"></script></head><body><strong>'+device.id+'</strong></body>'});
    errors.push('unexpected path '+u.pathname);return route.abort()
   }
   if(u.pathname==='/'||u.pathname==='/hub')return route.fulfill({contentType:'text/html',body:html});
   if(u.pathname==='/api/config')return route.fulfill({json:{version:'fixture',services,device_routes,adaptive_proxy_status:'ready'}});
   return route.fulfill({json:['/api/status','/api/direct-links'].includes(u.pathname)?[]:{}})
  });
  const tabs=await Promise.all(services.map(async d=>{
   const p=await ctx.newPage();p.setDefaultTimeout(6500);
   p.on('pageerror',err=>errors.push(err.message));
   await p.goto(origin+'/?device='+d.id);
   return p
  }));
  for(let round=0;round<2;round++){
   await Promise.all(tabs.map(async(p,i)=>{
    if(round)await p.reload();
    const device=services[i],tag=device_routes[device.id];
    assert.equal(p.url(),origin+'/?device='+device.id);
    const strong=p.frameLocator('#workspace iframe').locator('strong');
    await strong.waitFor();
    assert.equal(await strong.textContent(),device.id);
    const result=await strong.evaluate(async(el,{id,round})=>{
     if(!round){localStorage.setItem('shared',id);sessionStorage.shared=id;document.cookie='shared='+id+'; Path=/'}
     history.replaceState({},'', '/lovelace?x=1');
     const resp=await fetch('/api/config',{method:'POST',headers:{Authorization:'Bearer fake'}});
     const wsTag=await new Promise((resolve,reject)=>{
      const ws=new WebSocket('wss://'+location.host+'/api/websocket');
      ws.onopen=()=>ws.send('fixture');
      ws.onmessage=e=>{ws.close();resolve(e.data)};
      ws.onerror=()=>reject(Error('socket error'))
     });
     return [location.pathname,new URL(location.href).searchParams.get('hh'),localStorage.shared,sessionStorage.shared,document.cookie,await resp.json(),wsTag]
    },{id:device.id,round});
    if(device.id==='nas'){
     const probe=await strong.evaluate(async el=>{
      const r=await fetch(location.origin+'//synoscgi.sock/socket.io/?transport=polling');
      return r.json()
     });
     assert.deepEqual(probe,{tag,transport:'polling'});
     if(!round){
      const rows=await strong.evaluate(async()=>{
       const url='/webapi/entry.cgi',read='api=SYNO.Core.Package&method=list';
       const send=body=>new Promise((resolve,reject)=>{
        const x=new XMLHttpRequest();x.open('POST',url);x.onload=()=>resolve(JSON.parse(x.responseText));x.onerror=reject;x.send(body)
       });
       return Promise.all([send(read),send(read),send(read),send(read),send('api=SYNO.Core.Package&method=install')])
      });
      assert.equal(rows.length,5);
      for(const [i,row] of rows.entries())assert.deepEqual(row,{tag,body:'api=SYNO.Core.Package&method='+(i===4?'install':'list')})
     }
    }
    assert.deepEqual(result,['/lovelace',tag,device.id,device.id,'shared='+device.id,{tag,method:'POST',auth:tag+' Bearer fake'},tag]);
   }))
  }
  // A second normal launch must not create a new NAS frame or repeat login.
  const hub=await ctx.newPage();hub.setDefaultTimeout(6500);
  await hub.goto(origin+'/hub');
  const duplicate=hub.locator('.card-target[data-launch=nas].live-elsewhere');
  await duplicate.waitFor();await duplicate.click();
  await hub.locator('#tabNotice').waitFor();
  assert.equal(await hub.locator('#workspace iframe').count(),0);
  await hub.close();
  // Exercise desktop and preview assumptions within actual nested frames.
  for(const id of ['qbit','peerbanhelper']){
   const tag=id+'.'+'C'.repeat(22);
   device_routes[id]=tag;
   services.push({id,name:id,url:'http://192.168.2.5/',mode:'auto'});
   const p=await ctx.newPage();p.setDefaultTimeout(6500);
   await p.goto(origin+'/?device='+id);
   const strong=p.frameLocator('#workspace iframe').locator('strong');
   const outcome=await strong.evaluate(async(el,id)=>{
    if(id==='qbit')return parent===window&&top!==window;
    const f=document.createElement('iframe');
    f.setAttribute('sandbox','');
    const ready=new Promise(resolve=>{
     new MutationObserver((_,obs)=>{
      if(f.srcdoc.includes('data:text/css;base64,')){obs.disconnect();resolve(true)}
     }).observe(f,{attributes:true});
     setTimeout(()=>resolve(false),3000)
    });
    f.srcdoc='<link rel="stylesheet" href="/style/github-markdown-css.css">';
    return await ready&&f.hasAttribute('sandbox')&&!f.sandbox.length&&!f.srcdoc.includes('hh=')
   },id);
   assert.equal(outcome,true,id)
  }
  await tabs[0].locator('#hubBrand').click();await tabs[0].waitForURL(origin+'/hub');
  await tabs[0].locator('#cards .service-tile').first().waitFor();
  assert.equal(await tabs[0].locator('#workspace iframe').count(),0);
  assert.equal(tabs[1].url(),origin+'/?device=nas');
  assert.deepEqual(errors,[]);
  assert.equal(sockets.length,4);
  assert.ok(sockets.every(([protocol,host])=>protocol==='wss:'&&host==='single.test'));
 }finally{await ctx.close()}
};
