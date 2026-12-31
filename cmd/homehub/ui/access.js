let lanSetupSequence=0,lanSetupTarget=null,lanSetupDisableOnly=false;
const lanSetupMessages={
 shared_proxy_disabled:'管理员已停用网页代理。',
 https_entry:'此入口使用 HTTPS 模式，不需要开启局域网 HTTP 代理。请通过配置的 HTTPS 地址访问。',
 invalid_container_lan_policy:'容器中的局域网代理配置无效，应用不能覆盖它。',
 forwarding_headers_present:'当前请求经过了转发。请直接打开 HomeHub 的内网 IP 和端口；经反代请使用 HTTPS。',
 loopback_entry:'本机地址只用于登录。要启用局域网代理，请打开 HomeHub 的内网地址。',
 entry_not_private_ipv4:'请用 HomeHub 的内网 IPv4 地址和原端口打开，不要用域名或公网地址。',
 invalid_entry_port:'内网入口端口格式不正确，请使用 HomeHub 实际端口。',
 configured_origin_mismatch:'当前地址和已配置的 HomeHub 入口不一致。请从配置的内网地址和端口重新打开。',
 request_host_mismatch:'当前地址和已保存的局域网入口不一致。',
 invalid_socket_peer:'HomeHub 无法识别此连接的来源，不能开通 HTTP 代理。',
 peer_is_loopback:'容器收到的连接来自回环地址，看不到浏览器的内网来源。请从同一局域网的另一台设备直连。',
 peer_not_private_ipv4:'HomeHub 收到的连接来源不是内网 IPv4，不能开通 HTTP 代理。跨网访问请使用 HTTPS。',
 peer_is_listener:'HomeHub 看到的连接来源就是入口地址，无法确认浏览器的地址。请从同一局域网的另一台设备直连。',
 peer_outside_auto_scope:'HomeHub 看到的连接来源和入口不在同一候选网段。可能是跨网段访问或容器改写了来源地址；请勿放宽网段或用转发头代替。',
 peer_outside_configured_subnet:'当前连接不在已允许的网段。',
 invalid_lan_scope:'入口和网段不匹配。请选择包含当前入口和直连客户端的内网网段，范围不能宽于 /24。',
 lan_only_confirmation_required:'请确认此入口没有公网端口转发或反代。',
 origin_mismatch:'当前网页和登录来源不一致。请从已配置的 HomeHub 地址重新打开后再试。',
 referer_mismatch:'当前网页和登录来源不一致。请从已配置的 HomeHub 地址重新打开后再试。',
 origin_missing:'当前请求缺少可验证的登录来源。请直接在浏览器打开 HomeHub 后重试。',
 origin_null:'当前请求的登录来源无效。请不要在其他网页的嵌入框中操作。'
};
function lanSetupAdvice(reason,path){
 if(path&&['peer_outside_auto_scope','peer_outside_configured_subnet','peer_is_listener','peer_is_loopback'].includes(reason)){
  if(['local_socket_address','namespace_local_address'].includes(path.peer_vs_interface))return '容器看到的连接来自自身的地址，不是可确认的浏览器地址。请从同一局域网的另一台设备打开 HomeHub。';
  if(path.peer_vs_default_gateway==='matches_socket_interface_gateway')return '连接来源与容器接收接口的默认网关一致，无法确认浏览器的实际地址。经转发访问时，请使用 HTTPS 入口。';
  if(path.peer_vs_default_gateway==='matches_other_interface_gateway')return '连接来源与容器另一接口的默认网关一致，无法确认浏览器的实际地址。经转发访问时，请使用 HTTPS 入口。';
  if(path.peer_vs_interface==='same_socket_prefix'&&path.entry_vs_socket_local==='different_address'&&reason==='peer_outside_auto_scope')return '连接来源落在容器接收接口的网段内，但与浏览器入口不在同一候选网段。不要用容器网段替代；经转发时请使用 HTTPS。';
  if(path.peer_vs_interface==='outside_known_prefixes'&&reason==='peer_outside_auto_scope')return '连接来源既不在入口候选网段内，也不在容器已知的接口网段内。可能经过其他网段或地址转换；跨网段请用 HTTPS。';
 }
 return Object.hasOwn(lanSetupMessages,reason)?lanSetupMessages[reason]:'无法核对当前入口。请重新打开 HomeHub 后重试。';
}
function showLANReason(reason,suffix='',path){
 const code=$('appLANCode'),known=Object.hasOwn(lanSetupMessages,reason);
 $('appLANMessage').textContent=lanSetupAdvice(reason,path)+suffix;code.hidden=!known;
 code.textContent=known?'诊断代码：'+reason:'';
}
function setLANEntryLink(entry){
 const link=$('appLANEntry');link.hidden=true;link.removeAttribute('href');
 try{
  const u=new URL(entry);
  if(u.protocol==='http:'&&u.origin===entry&&localIPv4(u.hostname)){
   link.href=u.origin;link.hidden=false
  }
 }catch{}
}
function clearLANSecrets(){
 $('appLANPassword').value='';$('appLANOTP').value='';$('appLANAck').checked=false;
}
$('appLANEnabled').onchange=()=>{const enabled=$('appLANEnabled').checked;$('appLANScope').hidden=!enabled;$('appLANSave').disabled=enabled&&lanSetupDisableOnly;clearLANSecrets()};
$('appLANClose').onclick=()=>$('lanHTTPSettings').close();
$('lanHTTPSettings').onclose=()=>{lanSetupSequence++;lanSetupTarget=null;clearLANSecrets()};
$('lanHTTPSettings').oncancel=e=>{if($('appLANClose').disabled)e.preventDefault()};
async function showLANSetup(target=null,manage=false){
 const dialog=$('lanHTTPSettings'),message=$('appLANMessage'),sequence=++lanSetupSequence;
 lanSetupTarget=target;lanSetupDisableOnly=false;clearLANSecrets();setLANEntryLink(null);
 $('appLANCode').hidden=true;$('appLANFields').hidden=true;$('appLANSave').hidden=true;$('appLANSave').disabled=false;
 message.textContent='正在检查当前入口…';dialog.showModal();
 try{
  const d=await fetchJSON('/api/lan-http');
  if(sequence!==lanSetupSequence||!dialog.open)return;
  const reason=d.setup?.reason||'';
  if(d.managed_by_env){lanManaged=true;$('lanAccessRow').hidden=true;dialog.close();return}
  if(!d.available){showLANReason(reason||'https_entry');return}
  const saved=!!d.settings.origin,suggested=d.suggestion?.origin===location.origin;
  const blocked=!!reason&&reason!=='ready';
  setLANEntryLink(d.lan_entry_url);
  if(!suggested&&(!saved||(blocked&&!manage))){
   showLANReason(reason,'',d.setup?.socket_path);return
  }
  lanSetupDisableOnly=saved&&blocked&&!suggested;
  const scope=suggested?d.suggestion:d.settings;
  $('appLANEnabled').checked=saved||!manage;$('appLANEnableRow').hidden=!manage;$('appLANScope').hidden=!$('appLANEnabled').checked;
  $('appLANOrigin').value=scope.origin;$('appLANOrigin').readOnly=!manage;
  $('appLANSubnet').value=scope.subnet;$('appLANOTPRow').hidden=!d.totp_required;
  $('appLANHint').textContent=(suggested?'已按当前入口和直连客户端建议范围，请核对。':'')+'适用于所有代理设备。仅限可信局域网，HTTP 不加密。';
  $('appLANSave').textContent=manage?'保存':target?'启用并打开':'确认启用';
  $('appLANFields').hidden=false;$('appLANSave').hidden=false;$('appLANSave').disabled=lanSetupDisableOnly;
  if(blocked)showLANReason(reason,suggested?'核对下方建议范围后可重新启用。':'这里可以关闭原设置。',d.setup?.socket_path);else message.textContent='';
 }catch(e){if(sequence===lanSetupSequence){if(e.lanReason)showLANReason(e.lanReason,'',e.lanSocketPath);else message.textContent=e.message}}
}
$('appLANSave').onclick=async()=>{
 const enabled=$('appLANEnabled').checked,password=$('appLANPassword').value,otp=$('appLANOTP').value;
 const message=$('appLANMessage'),target=lanSetupTarget;
 $('appLANCode').hidden=true;
 if(enabled&&(!$('appLANAck').checked||!$('appLANSubnet').value.trim())){message.textContent='请核对允许网段并确认没有公网入口';return}
 if(!password){message.textContent='请输入登录密码';return}
 if(!$('appLANOTPRow').hidden&&!otp){message.textContent='请输入动态验证码';return}
 const settings=enabled?{origin:$('appLANOrigin').value.trim(),subnet:$('appLANSubnet').value.trim()}:{origin:'',subnet:''};
 $('appLANSave').disabled=true;$('appLANClose').disabled=true;message.textContent='正在保存…';
 try{
  await fetchJSON('/api/lan-http',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({settings,password,otp,lan_only:$('appLANAck').checked})});
  await load();
  for(const field of document.querySelectorAll('#serviceRows [data-field="top_nav"]'))field.dispatchEvent(new Event('proxychange'));
  if(!$('connectionNotice').hidden||(enabled&&adaptiveProxyStatus!=='lan_http_ready')){
   message.textContent='设置已保存，当前入口尚未确认可用。请关闭后刷新页面。';return
  }
  $('lanHTTPSettings').close();
  if($('editor')?.open)$('message').textContent='页内代理已启用，设备修改请另行保存。';
  if(target&&enabled&&services.some(s=>s.id===target.id&&s.url===target.url&&navMode(s)&&actualRoute(s)==='proxy'))select(target.id);
 }catch(e){
  if(e.lanReason)showLANReason(e.lanReason,'',e.lanSocketPath);
  else message.textContent=e.status===401?'密码或动态验证码不正确，或登录已失效':e.status===400?'请检查入口和允许网段是否匹配当前连接':e.message;
 }
 finally{clearLANSecrets();$('appLANSave').disabled=lanSetupDisableOnly&&$('appLANEnabled').checked;$('appLANClose').disabled=false}
};
let pinSelection=null;
function showCertificate(saved,draftRow,enable){
 pinSelection={saved,draftRow,enable};
 $('pinHeading').textContent=enable?'使用爱快证书':'恢复默认验证';
 $('pinHelp').textContent=enable?'请确认这是你的爱快网关。仅验证 ikuai.work 的有效证书，仍连接上面的内网地址，不会访问公网。此名称可能由多台爱快设备共用。':'仅移除此设备的证书设置，恢复原有验证。';
 $('pinRemove').textContent=enable?'验证并使用':'恢复默认验证';
 $('pinDevice').textContent=saved.name+' · '+saved.url;
 $('pinOTPRow').hidden=!pinOTPRequired;
 $('pinMessage').textContent='';
 $('devicePinDialog').showModal()
}
$('pinCancel').onclick=()=>$('devicePinDialog').close();
$('devicePinDialog').onclose=()=>{pinSelection=null;$('pinPassword').value='';$('pinOTP').value=''};
$('devicePinDialog').oncancel=e=>{if($('pinRemove').disabled)e.preventDefault()};
async function changeDeviceCertificate(){
 if(!pinSelection||$('pinRemove').disabled)return;
 const {saved,draftRow,enable}=pinSelection;
 const password=$('pinPassword').value,otp=$('pinOTP').value.trim();
 if(!password||(pinOTPRequired&&!otp)){$('pinMessage').textContent='请填写管理密码和所需的验证码';return}
 if(!enable&&!confirm('恢复此设备的默认验证？'))return;
 const change=enable||saved.ikuai_tls_target?{use_ikuai:enable}:{previous:saved.tls_pin||'',remove:true};
 $('pinMessage').textContent=enable?'正在验证设备证书…':'正在保存…';
 const buttons=[$('pinRemove'),$('pinCancel')];buttons.forEach(b=>b.disabled=true);
 try{
  const response=await fetch('/api/device-pin',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:saved.id,url:saved.url,...change,password,otp})});
  if(!response.ok)throw Error((await response.text()).slice(0,160));
  const data=await response.json();
  for(const row of [saved,draftRow].filter(Boolean)){
   if(data.ikuai_tls_target)row.ikuai_tls_target=data.ikuai_tls_target;else delete row.ikuai_tls_target;
   if(data.tls_pin){row.tls_pin=data.tls_pin;row.tls_pin_target=data.tls_pin_target}
   else {delete row.tls_pin;delete row.tls_pin_target}
  }
  $('devicePinDialog').close();
  statusMap.delete(saved.id);paintStatus();
  if(draftRow){editRows(draftRow);$('message').textContent='已恢复默认验证'}
  else testDevice(saved.id)
 }catch(e){$('pinMessage').textContent=e.message}
 finally{$('pinPassword').value='';$('pinOTP').value='';buttons.forEach(b=>b.disabled=false)}
}
$('pinRemove').onclick=changeDeviceCertificate;
