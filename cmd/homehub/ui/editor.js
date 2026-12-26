let draft=[],navSettings={},servicesRevision="",draftRevision="",draftBase=new Map();
const labels={id:'设备 ID',name:'名称',url:'地址',mode:'访问模式',group:'分组'};
function navMode(s){return ['adapt','auto'].includes(s.mode)}
function addTopNavSetting(card,s){
 const label=document.createElement('label'),field=document.createElement('select'),note=document.createElement('small');
 label.textContent='顶部导航';field.dataset.field='top_nav';note.className='nav-status';note.setAttribute('role','status');
 field.add(new Option('默认',''));field.add(new Option('开启','on'));field.add(new Option('关闭','off'));
 field.value=s.top_nav||'';label.append(field,note);card.append(label);
 const setup=document.createElement('button');setup.type='button';setup.dataset.field='setup-proxy';setup.textContent='启用页内代理';
 setup.onclick=()=>openLANSetup();card.append(setup);
 const update=()=>{
  setup.hidden=!canSetupLAN(s);setup.textContent=lanSetupButtonLabel();
  label.hidden=!navMode(s);
  if(label.hidden){delete s.top_nav;field.value=''}
  const inherited=navSettings.defaults?.includes(s.id.trim());
  field.options[0].textContent=inherited?'默认（开启）':'默认（关闭）';
  const enabled=field.value==='on'||(!field.value&&inherited);
  const blocked=proxyBlock({...s,mode:'adapt'})?'网页代理未就绪':!navSettings.origin_ready?'未配置可信入口地址':'';
  note.textContent=enabled&&blocked?blocked+'，导航暂不显示':enabled&&s.mode==='auto'?'仅通过网页代理访问时显示':'';
  note.hidden=!note.textContent;
 };
 field.addEventListener('proxychange',update);
 field.onchange=()=>{if(field.value)s.top_nav=field.value;else delete s.top_nav;update()};
 card.querySelector('[data-field="mode"]').addEventListener('input',update);
 card.querySelector('[data-field="id"]').addEventListener('input',update);
 update();
}
let pinOTPRequired=false,pinSelection=null;
function ikuaiButton(s){
 const b=document.createElement('button');b.type='button';b.textContent='使用爱快证书';
 b.onclick=()=>openCertificate(s,null,true);
 return b
}
function openCertificate(saved,draftRow,enable){
 pinSelection={saved,draftRow,enable};
 $('pinHeading').textContent=enable?'使用爱快证书':'恢复默认验证';
 $('pinHelp').textContent=enable?'请确认这是你的爱快网关。仅验证 ikuai.work 的有效证书，仍连接上面的内网地址，不会访问公网。此名称可能由多台爱快设备共用。':'仅移除此设备的证书设置，恢复原有验证。';
 $('pinRemove').textContent=enable?'验证并使用':'恢复默认验证';
 $('pinDevice').textContent=saved.name+' · '+saved.url;
 $('pinOTPRow').hidden=!pinOTPRequired;
 $('pinMessage').textContent='';
 $('devicePinDialog').showModal()
}
function addPinControl(card,actions,s){
 const button=document.createElement('button');
 button.type='button';button.dataset.field='device-pin';actions.append(button);
 const idField=card.querySelector('[data-field="id"]'),urlField=card.querySelector('[data-field="url"]');
 function update(){
  const saved=services.find(old=>old.id===s.id.trim()&&old.url===s.url.trim());
  button.hidden=!saved?.tls_pin&&!saved?.ikuai_tls_target;
  button.disabled=!saved;
  button.textContent='恢复默认验证';
  idField.readOnly=urlField.readOnly=!button.hidden;
  button.onclick=()=>{if(!button.hidden)openCertificate(saved,s,false)}
 }
 idField.addEventListener('input',update);urlField.addEventListener('input',update);update()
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
