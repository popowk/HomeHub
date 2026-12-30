function mib(n){return typeof n==='number'?(n/1048576).toFixed(1)+' MiB':'—'}
async function refreshResources(){
 try{
  const d=await fetchJSON('/api/resources'),parts=[];
  if(typeof d.process_rss_bytes==='number')parts.push('进程内存 '+mib(d.process_rss_bytes));
  if(d.container_memory_bytes>0)parts.push('容器内存 '+mib(d.container_memory_bytes));
  if(typeof d.data_filesystem_free_bytes==='number')parts.push('数据盘剩余 '+(d.data_filesystem_free_bytes/1073741824).toFixed(1)+' GiB');
  $('resourceSummary').textContent=parts.join(' · ')
 }catch{$('resourceSummary').textContent='资源状态暂不可用'}
}
$('menuRuntime').onclick=async()=>{
 const dialog=$('runtimeDialog');if(currentPane===dialog)return;adminPage('menuRuntime');refreshResources();$('notifyDetails').open=false;readNotify();
 $('runtimeMessage').textContent='读取中…';$('runtimeSave').disabled=true;
 try{const d=await fetchJSON('/api/runtime');if(!dialog.open)return;$('monitorEnabled').checked=d.monitor_enabled;$('monitorSeconds').value=d.monitor_seconds;$('monitorSeconds').disabled=!d.monitor_enabled;$('runtimeMessage').textContent='';$('runtimeSave').disabled=false}catch(e){$('runtimeMessage').textContent=e.message}
};
$('monitorEnabled').onchange=()=>{$('monitorSeconds').disabled=!$('monitorEnabled').checked};
let notifyTicket=0;
function renderNotify(n){
 const form=$('notifyForm');
 form.reset();form.hidden=!!n.managed;
 $('notifySummary').textContent=(n.enabled?'Webhook 已启用 · 成功 '+n.sent+' · 失败 '+n.failed+' · 待发送 '+n.queued:n.configured?'通知已暂停':'未配置')+(n.managed?' · 环境变量管理':'');
 $('notifyThreshold').value=String(n.threshold||(n.configured?1:2));
 $('notifyEnabled').checked=!!n.enabled;$('notifyRestricted').checked=!!n.restricted;
 $('notifyEndpoint').placeholder=n.configured?'已保存，留空保留原地址':'https://open.feishu.cn/open-apis/bot/v2/hook/…';
 $('notifySecret').placeholder=n.signed?'已保存，更换地址时请重新输入':'机器人启用签名校验时填写';
 $('clearSignRow').hidden=!n.signed;$('removeNotify').hidden=!n.configured;
 $('testNotify').hidden=!n.enabled
}
function closeNotify(){
 notifyTicket++;$('notifyForm').reset();$('notifyForm').hidden=true;$('testNotify').hidden=true;$('notifyResult').textContent=''
}
$('runtimeDialog').addEventListener('close',()=>{if(!$('runtimeDialog').open)closeNotify()});
async function readNotify(){
 closeNotify();
 const id=notifyTicket;$('notifySummary').textContent='读取中…';
 try{const n=await fetchJSON('/api/notify');if(id===notifyTicket&&$('runtimeDialog').open)renderNotify(n)}
 catch{if(id===notifyTicket)$('notifySummary').textContent='读取失败，请重新打开'}
}
async function submitNotify(remove=false){
 const status=$('notifyResult'),panel=$('notifyDetails'),id=notifyTicket;
 const data={threshold:Number($('notifyThreshold').value),enabled:$('notifyEnabled').checked,endpoint:$('notifyEndpoint').value.trim(),secret:$('notifySecret').value.trim(),restricted:$('notifyRestricted').checked,clearSecret:$('clearSign').checked,remove};
 if(!remove&&data.enabled&&!$('monitorEnabled').checked){status.textContent='请先启用并保存定时检测。';return}
 panel.inert=true;status.textContent='保存中…';
 try{
  const n=await fetchJSON('/api/notify',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)});
  if(id===notifyTicket){renderNotify(n);status.textContent=remove?'已清除通知配置':'已保存'}
 }catch(e){if(id===notifyTicket)status.textContent=e.status===400?'请检查飞书机器人地址和签名密钥。':e.message}
 finally{panel.inert=false}
}
$('notifyForm').onsubmit=e=>{e.preventDefault();submitNotify()};
$('removeNotify').onclick=()=>{if(confirm('清除飞书地址和签名，并停用通知？'))submitNotify(true)};
$('testNotify').onclick=async()=>{
 const id=notifyTicket,status=$('notifyResult');
 if($('notifyEndpoint').value||$('notifySecret').value||$('clearSign').checked){status.textContent='请先保存通知配置。';return}
 $('testNotify').disabled=true;status.textContent='正在发送…';
 try{
  const result=await fetchJSON('/api/notify/test',{method:'POST'});
  if(id===notifyTicket){
   status.textContent=result.delivered?'测试通知已送达':result.temporary?'暂未送达，请检查网络或稍后重试。':'发送失败，请检查机器人地址、签名和关键词。';
   const current=await fetchJSON('/api/notify').catch(()=>null);
   if(current&&id===notifyTicket)$('notifySummary').textContent='Webhook 已启用 · 成功 '+current.sent+' · 失败 '+current.failed+' · 待发送 '+current.queued
  }
 }catch(e){if(id===notifyTicket)status.textContent=e.message}
 finally{$('testNotify').disabled=false}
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
