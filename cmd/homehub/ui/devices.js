let navSettings={},servicesRevision='',pinOTPRequired=false;
function navMode(s){return ['adapt','auto'].includes(s.mode)}
function shouldFill(s){
 return !nativePanel&&s.prefill&&!s.disable_prefill&&s.mode!=='browser'&&actualRoute(s)==='proxy'&&!canSetupLAN(s)
}
function openDevice(s,event,newTab=false){
 if(!newTab&&event.isTrusted&&deviceTabs.reuse(s,event))return;
 if(!event.isTrusted||!shouldFill(s)){if(!newTab)select(s.id);return}
 event.preventDefault();
 // As with select(), make the selected device the source for this navigation.
 if(location.pathname!=='/hub'&&!newTab)history.replaceState(null,'','/?device='+encodeURIComponent(s.id));
 const form=document.createElement('form'),id=document.createElement('input');
 form.method='post';form.action='/device-fill';
 if(newTab||event.metaKey||event.ctrlKey){form.target='_blank';form.rel='noopener'}
 id.type='hidden';id.name='id';id.value=s.id;form.append(id);
 document.body.append(form);form.requestSubmit();form.remove()
}
let metricsLimit=16;
function select(id){
 const s=services.find(x=>x.id===id);
 if(nativePanel){nativePanel.select(s);if(s)return}
 if(s){
  if(localAssistant(s)||preferDirect(s)){location.assign(s.url);return}
  if(canSetupLAN(s)){openLANSetup(s);return}
  const block=adaptiveLaunchBlock(s);
  if(block){showConnection(block+(directAvailable(s)?' 可在设备卡片点「新标签页直连」。':''));return}
  const route=actualRoute(s);
  recordBrowser('select',s.id,route);
  if(route==='direct'){
   showConnection('当前无法在此标签页代理设备。可在设备卡片选择「新标签页直连」。');return
  }
  if(!canFrame(s)){
   const docked=navSettings?.workspaces?.includes(s.id);
   location.assign(docked?'/.homehub/device-view/'+encodeURIComponent(s.id):address(s));return
  }
 }
 if(s?.route||location.search.startsWith('?device=')){
  history.replaceState(null,'',s?.route?'/?device='+encodeURIComponent(s.id):'/hub');
  document.title=(s?.route?s.name+' · ':'')+(siteInfo.hubTitle||'我的书签')
 }
 const returning=!!active&&!s;
 active=id;document.querySelector('.bar').classList.toggle('is-overview',!s);if(!s||secondary===id)secondary='';$('overview').hidden=!!s;if(typeof widgets!=='undefined')widgets.refresh();
 if(returning&&configLoaded)pollOverview();
 const dedicated=!!s?.route||navSettings.inline_workspace===true&&(inlineWorkspace(s)||[...frames.keys()].some(key=>inlineWorkspace(services.find(device=>device.id===key))));
 if(dedicated){secondary='';discardExcept(id)}
 ensureFrame(s);ensureFrame(services.find(x=>x.id===secondary));
 for(const [k,f] of frames){if(releaseBackground&&k!==id&&k!==secondary){f.remove();frames.delete(k);continue}f.hidden=k!==id&&k!==secondary;f.style.order=k===id?'0':'1'}
 deviceTabs.changed();$('workspace').classList.toggle('split-view',!!secondary);$('closeBackground').hidden=![...frames.keys()].some(k=>k!==active&&k!==secondary);$('split').hidden=!s||inlineWorkspace(s)||services.filter(x=>legacyFrame(x)&&canFrame(x)).length<2;$('split').textContent=secondary?'退出分屏':'分屏';
 $('external').hidden=!s;if(s)$('external').href=address(s);
 $('remote').hidden=!s||s.mode==='browser'||!services.some(x=>x.mode==='browser'&&canFrame(x));
 fitTabs();for(const b of $('tabs').children){const selected=b.dataset.id===id;b.classList.toggle('active',selected);if(selected)b.setAttribute('aria-current','page');else b.removeAttribute('aria-current')}}
function serviceIcon(s){const x=(s.id+' '+s.name).toLowerCase();return /ikuai|openwrt|passwall|router|路由/.test(x)?'🌐':/nas|dsm|群晖|存储/.test(x)?'💾':/docker|dpanel|portainer/.test(x)?'📦':/dns|adguard/.test(x)?'🛡️':/home assistant|haos|家居/.test(x)?'🏠':/browser|浏览器/.test(x)?'🖥️':/jellyfin|媒体/.test(x)?'▶️':'◈'}
function deviceSymbol(src,fallback){
 const symbol=adminNode('span','','device-symbol');
 symbol.setAttribute('aria-hidden','true');
 symbol.dataset.icon=src;symbol.dataset.fallback=fallback;
 return symbol
}
function loadSymbol(symbol){
 if(!symbol.dataset.icon)return;
 const img=document.createElement('img');
 img.alt='';img.referrerPolicy='no-referrer';img.decoding='async';img.fetchPriority='low';
 const tile=symbol.closest('.book-tile');
 if(tile)bookNotes.prepare(tile);
 img.onload=()=>symbol.replaceChildren(img);
 img.onerror=()=>{symbol.textContent=symbol.dataset.fallback};
 img.src=symbol.dataset.icon;delete symbol.dataset.icon
}
function watchSymbols(list,root=null){
 watchIcons(list,'.device-symbol[data-icon]',loadSymbol,root,root?144:0)
}
function deviceLogo(s){return deviceSymbol('/device-icon/'+encodeURIComponent(s.id),serviceIcon(s))}
function button(s){const b=document.createElement('button');b.append(deviceLogo(s),adminNode('span',s.name,'device-label'));b.dataset.id=s.id;b.dataset.launch=s.id;const block=!nativePanel&&adaptiveLaunchBlock(s);if(block)b.title=block;if(!nativePanel&&localAssistant(s))b.title='Home Assistant · 本页直连';b.onclick=e=>openDevice(s,e);return b}
// A label, group or order change must not reset an unrelated live device.
function frameBinding(s){
 return JSON.stringify([s.id,s.url,s.mode,s.route,s.tls_pin,s.tls_pin_target,s.ikuai_tls_target,actualRoute(s),
  canFrame(s),localAssistant(s),inlineWorkspace(s),navSettings.workspaces?.includes(s.id)])
}
function render(keepNative,links,previous=new Map()){
 const adaptive=!nativePanel&&services.find(s=>['adapt','auto'].includes(s.mode)&&actualRoute(s)!=='direct');
 const block=adaptiveLaunchBlock(adaptive);
 $('adaptiveNotice').hidden=!adaptive||sharedProxyDisabled||!block;
 $('adaptiveSummary').textContent=block?'网页代理暂不可用：'+block:'已启用局域网 HTTP 代理';
 $('adaptiveAdvice').textContent=adaptiveSetupAdvice(adaptiveProxyStatus);
 for(const [id,frame] of frames){
  const service=services.find(s=>s.id===id);
  if(!service||previous.get(id)!==frameBinding(service))discardFrame(id,frame);
  else frame.title=service.name
 }
 if(!frames.has(secondary))secondary='';
 const retained=frames.has(active)?active:'';
 const cards=document.createDocumentFragment(),groups=new Map();
 $('tabs').replaceChildren(...services.map(button));
 for(const s of services){const group=s.group||'未分组';if(!groups.has(group))groups.set(group,[]);groups.get(group).push(s)}
 loadDirectLinks(links);
 for(const [group,items] of groups){
  const h=adminNode('h3',group,'group-title');h.append(adminNode('small',items.length));cards.append(h);
  for(const s of items){
   const tile=document.createElement('article');tile.className='service-tile';tile.dataset.cardRef='d:'+s.id;
   const head=document.createElement('div');head.className='tile-head';
   const icon=document.createElement('span');icon.className='tile-icon';icon.append(deviceLogo(s));icon.setAttribute('aria-hidden','true');
   const name=document.createElement('span');name.className='tile-name';name.textContent=name.title=s.name;head.append(icon,name);
   const addr=document.createElement('div');addr.className='tile-address';addr.textContent=addr.title=s.url;
   const state=adminAction('未检测',()=>testDevice(s.id),'tile-state');
   state.dataset.statusId=s.id;state.setAttribute('aria-label','测试连接');head.append(state);
   const metric=document.createElement('div');metric.className='tile-metrics';metric.dataset.metricsId=s.id;
   const actions=document.createElement('div');actions.className='tile-actions';
   const route=actualRoute(s);
   const external=document.createElement('a');external.className='action';external.target='_blank';external.rel='noopener noreferrer';
   const open=document.createElement('button');open.type='button';open.className='open-device';open.textContent='打开设备';open.onclick=e=>openDevice(s,e);
   if(nativePanel)nativePanel.actions(s,actions,open,external);else{
   const setup=canSetupLAN(s);
   if(setup){
    open.classList.add('setup-proxy');open.textContent=lanSetupButtonLabel();actions.append(open)
   }
   if(localAssistant(s)||preferDirect(s)){
    open.textContent='本页直连';open.title='内网直连 · '+s.name;actions.append(open)
   }else if(route==='direct'){
    if(!setup)external.classList.add('open-device');external.textContent='新标签页直连';directLink(external,s);actions.append(external)
   }else if(!setup)actions.append(open);
   if(route==='blocked'&&!setup){
    const hint=document.createElement('p');hint.className='tile-pilot-hint';hint.textContent='当前入口暂不能打开该设备。';actions.append(hint)
   }
   if(s.route&&route==='proxy'){
    external.href='/?device='+encodeURIComponent(s.id);
    if(shouldFill(s))external.onclick=e=>openDevice(s,e,true);external.textContent='↗';external.title='新标签页';external.setAttribute('aria-label','新标签页');actions.append(external);
    if(directAvailable(s)&&/^home[ _-]?assistant$/i.test(s.name.trim())){
     const direct=document.createElement('a');direct.className='action';direct.textContent='本页直连';directLink(direct,s);actions.append(direct)
    }
   }
   if(s.id==='ikuai'){
    const fix=ikuaiButton(s);fix.dataset.ikuaiId=s.id;fix.className='setup-proxy';fix.hidden=true;actions.append(fix)
   }
   }
   // Stretch the original control, preserving trusted clicks, keyboard use and prefill.
   const primary=actions.querySelector('.open-device:not(.setup-proxy)')||
    (nativePanel?actions.querySelector('a:not([hidden])'):null);
   if(primary&&(nativePanel||route!=='blocked')){
    primary.setAttribute('aria-label',primary.textContent);
    primary.title=primary.title||primary.textContent+' · '+s.name;
    primary.setAttribute('aria-description',s.name);
    primary.classList.add('card-target');if(primary===open)primary.dataset.launch=s.id;
    name.replaceWith(primary);primary.replaceChildren(name);
    if(!nativePanel&&external!==primary&&external.parentNode===actions)head.append(external)
   }
   tile.append(head,addr,metric);
   if(actions.childElementCount)tile.append(actions);
   cards.append(tile)
  }
 }
 if(!services.length)cards.append(adminNode('div','暂无设备','empty-state'));
 $('cards').replaceChildren(cards);
 const requested=new URLSearchParams(location.search).get('device');
 const launch=document.body.dataset.openDevice;delete document.body.dataset.openDevice;
 select(keepNative||retained||services.find(s=>launch?s.id===launch:s.route&&s.id===requested)?.id||'');paintStatus();
 watchSymbols($('tabs'));watchSymbols($('cards'),$('overview'))
}
let configLoaded=false,loadingConfig=false;
function showConnection(message,login=false){$('connectionMessage').textContent=message;$('connectionNotice').hidden=false;$('loginAgain').hidden=!login}
function clearConnection(){statusFailures=0;statusRetryAt=0;$('connectionNotice').hidden=true;$('loginAgain').hidden=true}
async function load(){
 if(loadingConfig)return;
 loadingConfig=true;
 let hasStatus=false,metrics;
 try{
  const pending=initialHubConfig;
  initialHubConfig=null;
  const {data:d,token,error}=await (pending||readHubConfig());
  if(error)throw error;
  if(!Array.isArray(d.services))throw Error('配置响应异常');
  const previous=new Map(services.filter(s=>frames.has(s.id)).map(s=>[s.id,frameBinding(s)]));
  servicesRevision=/^[0-9a-f]{64}$/.test(token)?token:"";
  pinOTPRequired=!!d.device_pin_totp_required;
  navSettings=d.device_top_nav||{};
  lanManaged=d.lan_managed===true;
  $('lanAccessRow').hidden=lanManaged||!!d.shared_proxy_disabled||location.protocol!=='http:'||!(localIPv4(location.hostname)||d.loopback_lan_setup);
  $('ddnsPanel').hidden=!d.ddns_panel;$('ddnsPanel').dataset.managed=String(!!d.ddns_managed);
  setCapture(d.verbose_proxy===true);
  services=d.services;applySite(d.site);for(const s of services){Object.defineProperty(s,"route",{value:d.device_routes?.[s.id]});Object.defineProperty(s,"prefill",{value:!!d.device_prefill?.[s.id],writable:true})}loopbackLANSetup=d.loopback_lan_setup===true;lanEntry=d.lan_entry===true&&(localAddress(location.hostname)||location.hostname==='127.0.0.1');sharedProxyDisabled=!!d.shared_proxy_disabled;adaptiveProxyStatus=d.adaptive_proxy_status||'unknown';$('version').textContent=d.version;$('proxyPolicy').hidden=!sharedProxyDisabled;
  metrics=d.device_metrics;metricsLimit=d.metrics_limit||16;
  hasStatus=Array.isArray(d.device_status);
  statusMap=new Map(hasStatus?d.device_status.map(x=>[x.id,x]):[]);
  render(nativePanel?.configure(d),d.direct_links,previous);
  showCards(d.api_cards||[]);
  configLoaded=true;$('openSettings').disabled=false;clearConnection();
 }catch(e){
  if(e.status===401&&!configLoaded){location.replace('/login?reason=session');return}
  statusFailed();showConnection(e.status===401?'登录已失效，请重新登录。当前页面未自动刷新。':'HomeHub 暂时无法读取配置，可能正在更新或网络中断。'+e.message,e.status===401);
 }finally{loadingConfig=false}
 if(configLoaded&&$('connectionNotice').hidden){if(!hasStatus)refreshStatus();else if(!document.hidden)refreshDeviceMetrics(metrics)}
}
