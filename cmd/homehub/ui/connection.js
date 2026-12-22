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
$('appLANManage').onclick=()=>openLANSetup(null,true);
$('appLANEnabled').onchange=()=>{const enabled=$('appLANEnabled').checked;$('appLANScope').hidden=!enabled;$('appLANSave').disabled=enabled&&lanSetupDisableOnly;clearLANSecrets()};
$('appLANClose').onclick=()=>$('lanHTTPSettings').close();
$('lanHTTPSettings').onclose=()=>{lanSetupSequence++;lanSetupTarget=null;clearLANSecrets()};
$('lanHTTPSettings').oncancel=e=>{if($('appLANClose').disabled)e.preventDefault()};
async function openLANSetup(target=null,manage=false){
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
  for(const field of $('serviceRows').querySelectorAll('[data-field="top_nav"]'))field.dispatchEvent(new Event('proxychange'));
  if(!$('connectionNotice').hidden||(enabled&&adaptiveProxyStatus!=='lan_http_ready')){
   message.textContent='设置已保存，当前入口尚未确认可用。请关闭后刷新页面。';return
  }
  $('lanHTTPSettings').close();
  if($('editor').open)$('message').textContent='页内代理已启用，设备修改请另行保存。';
  if(target&&enabled&&services.some(s=>s.id===target.id&&s.url===target.url&&navMode(s)&&actualRoute(s)==='proxy'))select(target.id);
 }catch(e){
  if(e.lanReason)showLANReason(e.lanReason,'',e.lanSocketPath);
  else message.textContent=e.status===401?'密码或动态验证码不正确，或登录已失效':e.status===400?'请检查入口和允许网段是否匹配当前连接':e.message;
 }
 finally{clearLANSecrets();$('appLANSave').disabled=lanSetupDisableOnly&&$('appLANEnabled').checked;$('appLANClose').disabled=false}
};
$('runtimeSave').onclick=async()=>{
 const n=Number($('monitorSeconds').value);if(!Number.isInteger(n)||n<30||n>3600){$('runtimeMessage').textContent='请输入30–3600秒';return}
 const enabled=$('monitorEnabled').checked;$('runtimeSave').disabled=true;
 try{
  // Preserve both diagnostic options when updating the monitor.
  const d=await fetchJSON('/api/runtime');
  await fetchJSON('/api/runtime',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({...d,monitor_enabled:enabled,monitor_seconds:n})});
  $('runtimeDialog').close();refreshStatus()
 }catch(e){$('runtimeMessage').textContent=e.message}finally{$('runtimeSave').disabled=false}
};
const updateLabels={queued:'等待更新',checking:'检查版本',verifying:'获取校验值',downloading:'下载新版',installing:'正在安装',updated:'更新成功',no_update:'已是最新',download_failed:'下载失败，可重试',metadata_failed:'版本查询失败',rolled_back:'启动失败，已回退',watchdog_rollback:'运行异常，已回退',watchdog_failed:'服务异常',rejected:'已跳过异常版本'};
let updatePending=false,checkingRelease=false;
function showDiagnostics(report){
 const u=report.update||{},state=u.last_state;
 const busy=['queued','checking','verifying','downloading','installing'].includes(state);
 const route={proxy:'代理',mirror:'镜像',official:'官方直连'};
 const stage=updateLabels[state]||'';
 $('updateStage').textContent=stage?[stage,u.last_version,state==='downloading'&&u.percent?u.percent+'%':'',route[u.network?.last_route]].filter(Boolean).join(' · '):'';
 if(updatePending&&!busy&&stage){
  updatePending=false;
  $('updateResult').textContent=state==='updated'?'新版已启动，刷新页面即可使用。':'';
 }
 if(report.version)$('version').textContent=report.version;
 $('applyUpdate').hidden=!u.manual_update_supported;
 $('applyUpdate').disabled=$('checkUpdate').disabled=checkingRelease||busy||updatePending;
 $('applyUpdate').textContent=busy||updatePending?'更新中…':'在线更新';
}
$('networkSettings').onclick=async()=>{$('networkDialog').showModal();$('networkSave').disabled=true;$('networkMessage').textContent='读取中…';try{const d=await fetchJSON('/api/update/network');$('updateProxy').value=d.proxy||'';$('updateMirror').value=d.mirror||'';$('networkMessage').textContent=d.invalid?'配置无效，请重新填写。':d.supervisor_supported?'':'未启用在线更新，可通过代理检查版本。';$('networkSave').disabled=false}catch(e){$('networkMessage').textContent=e.message}};
$('networkClose').onclick=()=>$('networkDialog').close();
$('networkSave').onclick=async()=>{const b=$('networkSave');b.disabled=true;try{const d=await fetchJSON('/api/update/network',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({proxy:$('updateProxy').value.trim(),mirror:$('updateMirror').value.trim()})});$('networkMessage').textContent=d.supervisor_supported?'已保存，下次检查生效。':'已保存，当前仅用于检查版本。';refreshLogs()}catch(e){$('networkMessage').textContent=e.message}finally{b.disabled=false}};
$('checkUpdate').onclick=async()=>{
 checkingRelease=true;$('checkUpdate').disabled=$('applyUpdate').disabled=true;
 const result=$('updateResult');result.textContent='正在检查…';
 try{
  const d=await fetchJSON('/api/update/check',{method:'POST'});
  result.textContent=d.error?'检查失败，请检查下载加速设置':(d.available?'发现新版 ':'已是最新版本 ')+d.latest+' · '+(d.route==='proxy'?'代理线路':'官方线路');
 }catch(e){result.textContent=e.message}
 finally{checkingRelease=false;$('checkUpdate').disabled=$('applyUpdate').disabled=false;refreshLogs()}
};
$('applyUpdate').onclick=async()=>{
 if(!confirm('检查并安装最新正式版？安装时会短暂重启 HomeHub。'))return;
 $('applyUpdate').disabled=$('checkUpdate').disabled=true;
 try{
  await fetchJSON('/api/update/request',{method:'POST'});
  updatePending=true;$('updateResult').textContent='';$('updateStage').textContent='等待更新';refreshLogs()
 }catch(e){$('updateResult').textContent=e.message;$('applyUpdate').disabled=$('checkUpdate').disabled=false}
};
let probeSequence=0;
async function testDevice(id){
 const s=services.find(x=>x.id===id);if(!s)return;
 const sequence=++probeSequence;
 $('probeDirect').hidden=true;$('probeAdvice').textContent='正在从 HomeHub 主机检测 '+s.name+'…';$('probeResult').textContent='';$('probeDetails').open=false;
 if(!$('probeDialog').open)$('probeDialog').showModal();
 try{
  const d=await fetchJSON('/api/probe',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id})});
  if(sequence!==probeSequence||!$('probeDialog').open||!services.includes(s))return;
  $('probeResult').textContent=JSON.stringify(d,null,2);showProbeAdvice(d,s)
 }catch(e){if(sequence===probeSequence&&$('probeDialog').open){$('probeAdvice').textContent=e.message;$('probeResult').textContent=e.message}}
}
function probeFailure(p){
 if(p.error==='tls_certificate')return {pin_mismatch:'设备证书指纹不匹配',untrusted_issuer:'设备证书颁发者不受信任',address_mismatch:'设备地址与证书不匹配',certificate_time:'设备证书已过期或尚未生效'}[p.tls_problem]||'设备证书校验失败';
 if(p.error==='timeout')return {tcp_connect:'TCP 连接超时',tls_handshake:'TLS 握手超时',http_send:'发送 HTTP 请求超时',http_response:'已连接，等待 HTTP 响应超时'}[p.error_stage]||'连接超时';
 return {tls:'TLS 握手失败',connection_refused:'设备端口拒绝连接',unreachable:'HomeHub 主机无法到达设备',connection_closed:'设备提前关闭连接',invalid_target:'设备地址不正确'}[p.error]||'连接失败';
}
function showProbeAdvice(d,s){
 directLink($('probeDirect'),nativePanel&&s&&!nativePanel.canLink(s)?null:s);
 const issues={frame_denied:'设备禁止 iframe 嵌入',frame_sameorigin:'设备仅允许同源嵌入',csp_frame_ancestors:'存在 CSP 嵌入限制，需人工核对',http_auth_challenge:'设备需要 HTTP 认证，路径代理可能不兼容',external_or_invalid_redirect:'登录跳转可能离开当前服务',absolute_resource_paths:['auto','adapt'].includes(s?.mode)?'检测到绝对资源路径，静态路径可适配，脚本生成的路径仍需实测':'页面存在绝对资源路径，可能导致代理白屏',http_error:'设备返回 HTTP 错误'};
 const lines=[];
 if(s)lines.push(s.name+' · '+modeName(s.mode)+(s.mode==='auto'?{direct:' → 局域网',proxy:' → 代理',blocked:' → 暂不可用'}[actualRoute(s)]:''));
 const blocked=!nativePanel&&adaptiveLaunchBlock(s);if(blocked)lines.push(blocked);
 if(d.error)lines.push('HomeHub 主机检测：'+probeFailure(d));
 else if(d.status===404)lines.push('主机未携带登录信息，探测返回 HTTP 404。请打开设备核对入口路径和登录状态。');
 else if(d.status)lines.push('HomeHub 主机收到 HTTP '+d.status+'（不代表浏览器可访问或已登录）');
 const actionAdvice=probeActionAdvice(d,s);
 if(actionAdvice)lines.push(actionAdvice);
 else if(d.error==='tls_certificate'){
  if(d.tls_problem==='address_mismatch')lines.push('请在设备上安装包含当前 IP 地址的有效证书；仅导入 CA 不能解决地址不匹配。');
  else if(d.tls_problem==='certificate_time')lines.push('核对两端时钟和设备证书有效期；必要时在设备上更新证书。');
  else lines.push('请核验设备证书来源。使用私有 CA 时，可为此设备配置已验证的 CA；不要关闭 TLS 校验。');
 }
 if(!actionAdvice&&(d.error==='timeout'||['connection_refused','unreachable'].includes(d.error))){
  if(d.error_stage==='http_response')lines.push('HomeHub 已连接到设备，但设备没有及时返回 HTTP 响应。先核对页面服务是否卡住。');
  else if(d.route?.selection==='unreachable')lines.push('HomeHub 容器没有找到可用出口。先核对容器网络和路由。');
  else if(d.route?.selection==='selected')lines.push('HomeHub 容器已选到出口，但 TCP 未成功。仅凭此结果不能判断是防火墙还是目标端口问题。');
  else if(d.error_stage==='tcp_connect'||d.error_stage==null)lines.push('请确认设备后台实际使用的协议和端口，以及 HomeHub 容器到设备的路由、防火墙。');
 }
 if(s&&actualRoute(s)==='direct')lines.push('连接测试来自 HomeHub 主机，浏览器直连不依赖此结果。');
 if(d.compatibility){for(const issue of d.compatibility.issues)if(issues[issue])lines.push(issues[issue]);if(d.compatibility.level==='no_known_header_issue'&&canFrame(s))lines.push('未发现明显嵌入限制。')}
 const root=$('probeAdvice');root.replaceChildren();for(const line of lines){const p=document.createElement('p');p.textContent=line;root.append(p)}
 if(offerIKuai(s,d))root.append(ikuaiButton(s))
}
$('probeClose').onclick=()=>$('probeDialog').close();
