// Native and prefill workspaces still use the complete embedded script.
async function openSettings(){
 const button=$('openSettings');
 if(button.disabled||$('settingsMenu').open)return;
 button.disabled=true;
 try{
  if(typeof showSettings!=='function'){
   const meta=$('hubUI').dataset;
   await new Promise((resolve,reject)=>{
    const script=document.createElement('script');
    script.src=meta.admin;script.integrity=meta.integrity;
    script.onload=resolve;script.onerror=()=>{script.remove();reject(Error('管理页面加载失败'))};
    document.head.append(script)
   })
  }
  await showSettings()
 }catch{showConnection('管理页面加载失败，请刷新后重试。',false)}
 finally{button.disabled=false}
}
$('openSettings').onclick=openSettings;
