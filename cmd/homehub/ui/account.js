let settingsView=0,passwordSaving=false;
function clearPasswordFields(){for(const id of ['currentPassword','nextPassword','confirmPassword','passwordOTP'])$(id).value='';$('confirmPassword').setCustomValidity('')}
function settingsCurrent(view){return view===settingsView&&$('settingsMenu').open}
const sessionHint='最长 30 天，下次登录生效';
let savedHours=0;
function showLifetime(hours){
 const days=hours%24===0;
 savedHours=hours;
 $('sessionValue').value=days?hours/24:hours;
 $('sessionUnit').value=days?'24':'1';
 $('sessionPolicy').hidden=false;
 editLifetime()
}
function editLifetime(){
 const field=$('sessionValue'),unit=Number($('sessionUnit').value);
 field.max=String(720/unit);
 $('saveSession').disabled=!field.validity.valid||field.valueAsNumber*unit===savedHours;
 $('sessionHint').textContent=field.validity.valid?sessionHint:unit===24?'请输入 1 至 30 的整数天数':'请输入 1 至 720 的整数小时数'
}
$('sessionValue').oninput=$('sessionUnit').onchange=editLifetime;
$('sessionPolicy').onsubmit=async e=>{
 e.preventDefault();
 const view=settingsView,form=$('sessionPolicy'),input=$('sessionValue'),unit=$('sessionUnit'),save=$('saveSession');
 if(form.hidden||save.disabled||!form.reportValidity())return;
 const hours=input.valueAsNumber*Number(unit.value);
 save.disabled=input.disabled=unit.disabled=true;
 try{
  const d=await fetchJSON('/api/security/session',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({hours})});
  if(!settingsCurrent(view))return;
  if(d.hours!==hours)throw Error('请重新打开设置确认');
  savedHours=hours;$('sessionHint').textContent='已保存，下次登录生效'
 }catch(err){
  if(settingsCurrent(view)){$('sessionHint').textContent='保存失败，'+err.message;save.disabled=false}
 }finally{if(settingsCurrent(view))input.disabled=unit.disabled=false}
};
async function showSettings(){
 $('sessionPolicy').hidden=true;$('sessionValue').disabled=$('sessionUnit').disabled=false;
 const view=++settingsView;clearPasswordFields();$('passwordDetails').open=false;
 $('passwordForm').hidden=true;$('passwordSignIn').hidden=true;$('passwordMessage').textContent='';
 $('passwordAvailability').textContent='正在读取登录设置…';$('securitySummary').textContent='正在读取会话状态…';
 $('settingsMenu').showModal();$('filterBook').value='';readBooks();
 try{
  const d=await fetchJSON('/api/security');if(!settingsCurrent(view))return;
  if(typeof d.web_password_supported!=='boolean'||typeof d.totp_enabled!=='boolean')throw Error('登录设置不可用，请重新打开设置。');
  const summary=$('securitySummary');summary.replaceChildren();
  for(const [label,value] of [['双重认证',d.totp_enabled?'已启用':'未启用'],['有效会话',d.active_sessions],['重启后',d.persistent_sessions?'保持登录':'重新登录']]){
   const item=adminNode('div',label);item.append(adminNode('strong',value));summary.append(item)
  }
  if(Number.isInteger(d.session_lifetime_hours))showLifetime(d.session_lifetime_hours);
  $('passwordOTPRow').hidden=!d.totp_enabled;$('passwordOTP').disabled=!d.totp_enabled;$('passwordOTP').required=d.totp_enabled;
  $('passwordAvailability').textContent=d.web_password_supported?'':'当前部署不支持网页改密。';
  $('passwordForm').hidden=!d.web_password_supported;
 }catch(e){if(settingsCurrent(view)){$('passwordAvailability').textContent=e.message;$('securitySummary').textContent=e.message;$('passwordSignIn').hidden=e.status!==401}}
}
$('settingsMenu').addEventListener('close',()=>{adminPage();settingsView++;clearPasswordFields();clearCatalog();$('adminBody').scrollTop=0});
$('passwordDetails').ontoggle=()=>{if(!$('passwordDetails').open)clearPasswordFields()};

$('closeSettings').onclick=()=>$('settingsMenu').close();
$('settingsMenu').oncancel=e=>{
 if(passwordSaving||savingSnapshot){e.preventDefault();return}
 const review=$('backupPage').querySelector('.versionActions [aria-expanded=true],#cleanLegacy[aria-expanded=true]');
 if(review){e.preventDefault();closeReview();review.focus()}
};
for(const id of ['nextPassword','confirmPassword'])$(id).oninput=()=>{$('confirmPassword').setCustomValidity('');$('passwordMessage').textContent=''};
$('passwordForm').onsubmit=async e=>{
 e.preventDefault();const form=$('passwordForm'),button=$('changePassword'),msg=$('passwordMessage');
 if(form.hidden||passwordSaving||!form.reportValidity())return;
 if($('nextPassword').value!==$('confirmPassword').value){$('confirmPassword').setCustomValidity('两次输入的新密码不一致。');$('confirmPassword').reportValidity();msg.textContent='两次输入的新密码不一致。';return}
 const view=settingsView;passwordSaving=true;button.disabled=true;$('closeSettings').disabled=true;form.setAttribute('aria-busy','true');msg.textContent='正在保存…';
 try{
  await fetchJSON('/api/security/password',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({current:$('currentPassword').value,next:$('nextPassword').value,otp:$('passwordOTP').disabled?'':$('passwordOTP').value})});
  clearPasswordFields();location.replace('/login');
 }catch(err){
  if(!settingsCurrent(view))return;
  $('currentPassword').value='';$('passwordOTP').value='';
  if(err.passwordReason==='changed_storage_warning'){
   clearPasswordFields();form.hidden=true;$('passwordSignIn').hidden=false;msg.textContent='新密码已生效，但会话状态未能写入磁盘。请用新密码重新登录并检查数据目录。'
  }else if(err.passwordReason==='invalid_credentials'){msg.textContent=$('passwordOTP').disabled?'当前密码不正确。':'当前密码或动态验证码不正确。';$('currentPassword').focus()}
  else if(err.status===401){clearPasswordFields();form.hidden=true;$('passwordSignIn').hidden=false;msg.textContent='登录已失效，请重新登录。'}
  else if(err.status===409){clearPasswordFields();form.hidden=true;msg.textContent='当前部署尚不支持网页改密。'}
  else if(err.passwordReason==='new_password_too_long'){msg.textContent='新密码过长，请缩短后重试。';$('nextPassword').focus()}
  else if(err.status===429){msg.textContent='尝试过于频繁，请稍后重试。'}
  else{msg.textContent='未能确认改密结果：'+err.message+'。'}
 }finally{passwordSaving=false;button.disabled=false;$('closeSettings').disabled=false;form.removeAttribute('aria-busy')}
};
$('logoutAll').onclick=async()=>{if(!confirm('注销所有设备上的 HomeHub 登录？'))return;try{await fetchJSON('/api/security/logout-all',{method:'POST'});location.href='/login'}catch(e){$('securitySummary').textContent=e.message}};

$('remote').onclick=()=>{const s=services.find(x=>x.id===active);if(!s)return;$('remoteTarget').value=s.url;const g=$('remoteGateway');g.replaceChildren();for(const b of services.filter(x=>x.mode==='browser'&&canFrame(x))){const o=document.createElement('option');o.value=b.id;o.textContent=b.name;g.append(o)}$('remoteNotice').textContent='';$('remoteDialog').showModal()};
$('copyTarget').onclick=async()=>{try{await navigator.clipboard.writeText($('remoteTarget').value);$('remoteNotice').textContent='已复制，请在远程浏览器中粘贴。'}catch(e){$('remoteTarget').select();$('remoteNotice').textContent='请手动复制所选地址。'}};
$('openBrowser').onclick=async()=>{const b=services.find(s=>s.mode==='browser'&&s.id===$('remoteGateway').value);if(!b)return;try{await navigator.clipboard.writeText($('remoteTarget').value)}catch(e){$('remoteNotice').textContent='自动复制失败，请先手动复制地址，再打开浏览器。';return}$('remoteDialog').close();$('settingsMenu').close();select(b.id)};
$('openBrowserOnly').onclick=()=>{const b=services.find(s=>s.mode==='browser'&&s.id===$('remoteGateway').value);$('remoteDialog').close();if(b){$('settingsMenu').close();select(b.id)}};
$('closeRemote').onclick=()=>$('remoteDialog').close();

$('menuMetrics').onclick=async()=>{$('metricsDialog').showModal();$('metricsRows').replaceChildren();$('metricsMessage').textContent='读取中…';$('metricsSave').disabled=true;try{const d=await fetchJSON('/api/device-metrics/settings');for(const s of services){const row=document.createElement('div');row.className='service-edit';const label=document.createElement('label');label.className='wide';label.textContent=s.name;const input=document.createElement('input');input.dataset.metricService=s.id;input.placeholder='http://设备内网IP:9100/metrics';input.value=d[s.id]||'';label.append(input);row.append(label);$('metricsRows').append(row)}$('metricsMessage').textContent=services.length?'':'请先添加服务';$('metricsSave').disabled=false}catch(e){$('metricsMessage').textContent=e.message}};
$('metricsClose').onclick=()=>$('metricsDialog').close();
$('metricsSave').onclick=async()=>{const targets=Object.create(null);for(const input of $('metricsRows').querySelectorAll('[data-metric-service]')){const value=input.value.trim();if(value)targets[input.dataset.metricService]=value}if(Object.keys(targets).length>metricsLimit){$('metricsMessage').textContent='最多 '+metricsLimit+' 台设备';return}$('metricsSave').disabled=true;try{await fetchJSON('/api/device-metrics/settings',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(targets)});$('metricsDialog').close();refreshDeviceMetrics()}catch(e){$('metricsMessage').textContent='保存失败：'+e.message}finally{$('metricsSave').disabled=false}};
