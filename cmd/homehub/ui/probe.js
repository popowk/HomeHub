function offerIKuai(s,d){
 if(s?.id!=='ikuai'||s.tls_pin||s.ikuai_tls_target||d?.error!=='tls_certificate'||d.tls_problem!=='address_mismatch'||d.tls_name_shape!=='dns_san_only')return false;
 try{
  const u=new URL(s.url);
  return u.protocol==='https:'&&!u.port&&localAddress(u.hostname)&&u.pathname==='/'&&!u.search&&!u.hash&&!u.username&&!u.password
 }catch{return false}
}
function probeActionAdvice(d,s){
 if(offerIKuai(s,d))return '爱快证书不含内网 IP。可改按爱快域名验证，仍连接原地址。';
 if(d.error==='tls_certificate'&&d.tls_problem==='pin_mismatch')return '已拒绝连接。请通过可信渠道核对设备是否换证，再确认新证书和指纹。';
 if(d.error==='tls_certificate'&&d.tls_problem==='address_mismatch'&&d.tls_name_shape==='dns_san_only')return '证书仅包含域名。请更换包含设备 IP 的证书，或在 HOMEHUB_DEVICE_TLS_NAMES 配置与证书匹配的域名。';
 if(d.error==='timeout'&&d.error_stage==='tcp_connect'&&d.route?.selection==='selected')return '主机已选到出口，未能建立连接。请对比宿主机与容器访问结果，再核对设备防火墙。仅凭超时不能确认拦截位置。';
 return '';
}
// Only fixed labels, HTTP codes and timings go into the shareable summary.
function probeVerdict(d,s){
 if(d.error){
  const action=probeActionAdvice(d,s);
  const check={
   address_mismatch:'核对设备地址是否与证书匹配，或更换包含当前设备地址的证书。',
   certificate_time:'核对 HomeHub 和设备的时间，再检查证书有效期。',
   untrusted_issuer:'核验证书来源与证书链。使用私有 CA 时，请配置经核实的设备 CA。'
  };
  let tip=action;
  if(!tip){
   if(d.error==='tls_certificate')tip=check[d.tls_problem]||'核对设备证书和签发机构，确认有效后再试。';
   else if(d.error==='invalid_target')tip='请在设备管理里核对入口地址。';
   else if(d.error==='dns')tip='请核对设备域名和 HomeHub 的 DNS 设置。';
   else if(d.error_stage==='tls_handshake')tip='核对端口是否提供 HTTPS 服务，再检查设备的 TLS 配置。';
   else if(d.error_stage==='http_response')tip='请求已发出。检查设备网页服务是否卡住，稍后重试。';
   else if(d.error_stage==='http_send')tip='连接已建立。请核对协议和端口，检查设备是否中途断开。';
   else if(d.tcp_result==='local_permission_denied')tip='检查 HomeHub 主机或容器的出站访问权限。';
   else if(d.error==='connection_refused')tip='确认设备的网页服务已启动，并核对管理端口。';
   else if(d.route?.selection==='unreachable'||d.error==='unreachable')tip='检查 HomeHub 所在网络到设备网段的路由。';
   else tip='检查设备是否在线，再核对管理端口和 HomeHub 所在网络的访问权限。'
  }
  if(portOnly(d))return ['good','TCP 已连通','',probeFailure(d)+'。'+tip];
  return ['bad',probeFailure(d),tip]
 }
 const status=d.status;
 if(status===401)return ['warn','已连通，需要登录','设备要求身份验证。请打开设备页面登录后确认。'];
 if(status===403)return ['warn','已连通，访问被拒绝','检查设备后台允许的来源和访问权限。'];
 if(status===404)return ['warn','已连通，未找到页面','请核对入口路径。有些设备未登录时也会返回 404。'];
 if(status===429)return ['warn','已连通，请求过于频繁','请稍后重试。若经常出现，可适当延长监控间隔。'];
 if(status>=500)return ['warn','已连通，网页服务异常','检查设备后台和上游服务是否正常，稍后重试。'];
 if(status>=400)return ['warn','已连通，设备未接受请求','请核对入口地址、请求方式和设备访问权限。'];
 if([301,302,303,307,308].includes(status)){
  const external=['other_host','invalid'].includes(d.redirect);
  return [external?'warn':'good','已连通，页面要求跳转',external?'跳转目标异常或指向其他主机，请先核对入口地址。':'本次检测停在首次响应，请打开设备确认最终页面。']
 }
 return ['good','设备响应正常','']
}

function probeSteps(d,https){
 const times=d.timings||{},stage=d.error_stage;
 const stopped={tcp_connect:0,tls_handshake:1,http_send:2,http_response:2}[stage];
 const phases=[['TCP 连接',times.tcp_ms,'已建立'],['TLS 握手',times.tls_ms,'已完成'],['网页响应',times.http_ms,'HTTP '+d.status]];
 const steps=[];
 phases.forEach(([label,ms,ok],i)=>{
  if(i===1&&!https)return;
  let tone='good',value=ok;
  if(d.error&&stopped==null){
   tone='muted';value=d.error==='invalid_target'?'未执行':'未知'
  }else if(i>stopped){
   tone='muted';value='未执行'
  }else if(i===stopped&&portOnly(d)){
   tone='muted';value='未通过验证'
  }else if(i===stopped){
   tone='bad';value=d.error==='timeout'?'超时':d.error==='tls_certificate'?'证书异常':stage==='http_send'?'发送失败':'失败'
  }else if(i===2&&d.status>=400)tone='warn';
  steps.push({label,tone,value,ms:i<=stopped||!d.error?probeTime(ms):''})
 });
 return steps
}

function probeNotes(d,s){
 const notes=[],c=d.compatibility,route=actualRoute(s);
 const block=!nativePanel&&adaptiveLaunchBlock(s);
 if(block)notes.push('当前入口不可用。'+block);
 else if(route==='direct')notes.push('浏览器将直连设备，请在当前网络下单独确认。');
 const evidence=d.tcp_connect_evidence;
 if(d.error_stage==='tcp_connect'){
  const path={same_source_subnet:'与设备同网段',outside_source_subnet:'跨网段'}[d.route?.target_relation];
  const next={on_link:'本地直达',via_gateway:'经网关转发'}[evidence?.local_route_lookup];
  if(d.route?.selection==='selected'&&(path||next))notes.push('主机路由 · '+[path,next].filter(Boolean).join(' · '));
  if(evidence?.local_next_hop_neighbor==='failed')notes.push('下一跳地址解析失败，请检查本地网关或同网段设备。');
  if(evidence?.kernel_tcp_state==='syn_sent'&&evidence.tcp_segments_out>0&&evidence.tcp_segments_in===0)notes.push('采样时已发出连接请求，尚未收到回复。')
 }
 if(!d.error){
  const jump={relative:'相对路径',same_host:'同一主机',other_host:'其他主机',invalid:'无效地址'}[d.redirect];
  if(jump)notes.push('跳转目标 · '+jump+'，未跟随跳转。');
  if(d.auth_challenge&&d.status!==401)notes.push('设备要求 HTTP 认证，代理登录可能受限。');
  if(canFrame(s)){
   if(d.frame_options==='deny')notes.push('设备禁止嵌入页面，可单独打开设备验证。');
   else if(d.frame_options==='sameorigin')notes.push('设备仅允许同源嵌入，请核对页面来源。');
   else if(d.csp_frame_ancestors)notes.push('设备设置了页面嵌入策略，需在浏览器确认。')
  }
  if(route==='proxy'&&c?.issues?.includes('absolute_resource_paths'))notes.push('页面使用绝对路径。若代理出现白屏，请核对静态资源加载情况。');
  if(c?.sample_incomplete)notes.push('已收到响应头，网页采样未完成，无法判断资源路径。');
  else if(c?.sample_truncated)notes.push('仅检查了网页的前 128 KB。')
 }
 return notes
}

function probeTime(ms){
 return Number.isFinite(ms)&&ms>=0?(ms===0?'<1 ms':ms+' ms'):''
}

function resetProbeReport(){
 $('probeDetails').open=false;$('probeDetails').hidden=true;$('probeResult').textContent='';$('probeCertificate').replaceChildren();
 $('probeCopy').hidden=true;$('probeCopy').onclick=null;$('probeCopyText').hidden=true;$('probeCopyText').value='';
 setText('probeCopyStatus','');
}
function enableProbeCopy(summary){
 const button=$('probeCopy'),status=$('probeCopyStatus'),area=$('probeCopyText');
 button.hidden=false;
 button.onclick=async function copy(){
  try{
   await navigator.clipboard.writeText(summary);
   if(button.onclick!==copy)return;
   area.hidden=true;status.textContent='已复制摘要，不含设备名称和地址。'
  }catch{
   if(button.onclick!==copy)return;
   status.textContent='已选中摘要，请手动复制。';
   area.value=summary;area.hidden=false;area.focus();area.select()
  }
 }
}

function showProbeReport(d,s){
 const [tone,title,tip,certificate]=probeVerdict(d,s);
 const locationLabel={direct:'浏览器直连',proxy:'网页代理',blocked:'入口不可用'}[actualRoute(s)];
 const device=adminNode('div','', 'probe-device');
 device.append(adminNode('strong',s.name),adminNode('span',locationLabel));
 const verdict=adminNode('div','','probe-verdict');
 verdict.dataset.tone=tone;
 const headline=adminNode('div','','probe-headline');
 headline.append(adminNode('strong',title));
 const elapsed=probeTime(d.duration_ms);
 if(elapsed&&d.error!=='invalid_target')headline.append(adminNode('span',elapsed));
 verdict.append(headline);
 if(tip)verdict.append(adminNode('p',tip));
 const stages=probeSteps(d,/^https:/i.test(s.url));
 const list=adminNode('ol','','probe-steps');
 list.setAttribute('aria-label','检测详情');
 const lines=['HomeHub 连接测试 · '+title];
 for(const step of stages){
  const row=adminNode('li','');row.dataset.tone=step.tone;
  row.append(adminNode('span',step.label),adminNode('b',step.value),adminNode('span',step.ms));
  list.append(row);lines.push([step.label,step.value,step.ms].filter(Boolean).join(' · '))
 }
 const root=$('probeAdvice');
 root.replaceChildren(device,verdict,list);
 const notes=probeNotes(d,s);
 if(notes.length){
  const ul=adminNode('ul','','probe-notes');
  for(const note of notes)ul.append(adminNode('li',note));
  root.append(ul)
 }
 const scope=certificate?'HomeHub 已连接设备端口，尚未验证网页。':d.error?'从 HomeHub 主机发起，耗时计至失败。':'从 HomeHub 主机发起，耗时计至收到响应头。未验证登录。';
 root.append(adminNode('p',scope,'probe-caption'));
 if(elapsed&&d.error!=='invalid_target')lines.push('主机检测 · '+elapsed);
 if(tip)lines.push(tip);
 lines.push(...notes,scope);
 directLink($('probeDirect'),nativePanel&&!nativePanel.canLink(s)?null:s);
 const details=$('probeDetails'),note=$('probeCertificate');
 details.querySelector('summary').textContent=certificate?'证书详情与原始 JSON':'原始 JSON';
 note.hidden=!certificate;note.textContent=certificate||'';
 if(certificate&&offerIKuai(s,d))note.append(adminAction('使用爱快证书',()=>openCertificate(s,null,true)));
 $('probeResult').textContent=JSON.stringify(d,null,2);details.hidden=false;
 enableProbeCopy(lines.join('\n'))
}
