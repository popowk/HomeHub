const lookForm=(()=>{
 const slots=['day','night'],blur=$('wallBlur'),opacity=$('wallOpacity');
 const files={},versions={},busy=new Set(),failed=new Set();
 function paint(){
  $('blurOut').textContent=blur.value+' px';$('opacityOut').textContent=opacity.value+'%';
  for(const slot of slots){
   const img=$(slot+'Preview');
   img.style.filter='blur('+blur.value/4+'px)';img.style.opacity=opacity.value/100
  }
 }
 blur.oninput=opacity.oninput=paint;
 function present(slot,url){
  const img=$(slot+'Preview');img.hidden=!url;
  if(!url)img.removeAttribute('src');else if(img.getAttribute('src')!==url)img.src=url;
  $(slot+'Clear').hidden=!url
 }
 const details=$('backgroundSettings');
 function previewSaved(){
  if(!details.open)return;
  for(const slot of slots){
   if(files[slot]!==undefined||busy.has(slot))continue;
   const key=siteInfo[slot+'Key'];
   if(key)present(slot,'/site-wallpaper?slot='+slot+'&v='+key)
  }
 }
 details.addEventListener('toggle',previewSaved);
 function reset(){
  const v=siteInfo.look||{};
  $('minimalNav').checked=!!v.minimalNav;$('minimalHub').checked=!!v.minimalHub;
  blur.value=v.blur??3;opacity.value=siteInfo.dayKey||siteInfo.nightKey?v.opacity??45:45;
  busy.clear();failed.clear();
  for(const slot of slots){
   versions[slot]=Symbol();files[slot]=undefined;$(slot+'File').value='';
   present(slot,'')
  }
  previewSaved();paint()
 }
 async function compress(file){
  if(file.size>16*1024*1024||!['image/jpeg','image/png','image/webp'].includes(file.type))throw Error();
  const image=new Image(),url=URL.createObjectURL(file);
  try{
   image.src=url;await image.decode();
   const w=image.naturalWidth,h=image.naturalHeight;
   if(!w||!h||w*h>64000000)throw Error();
   const canvas=document.createElement('canvas'),ctx=canvas.getContext('2d');
   // Re-encode locally to remove metadata and bound storage, including backups.
   for(const max of [1920,1440,1024,768]){
    const scale=Math.min(1,max/Math.max(w,h));
    canvas.width=Math.max(1,Math.floor(w*scale));canvas.height=Math.max(1,Math.floor(h*scale));
    ctx.drawImage(image,0,0,canvas.width,canvas.height);
    const data=canvas.toDataURL('image/jpeg',.82).split(',')[1];
    if(data&&data.length<=512*1024)return data
   }
   throw Error()
  }finally{URL.revokeObjectURL(url)}
 }
 for(const slot of slots){
  const input=$(slot+'File');
  $(slot+'Select').onclick=()=>input.click();
  $(slot+'Clear').onclick=()=>{
   versions[slot]=Symbol();busy.delete(slot);failed.delete(slot);files[slot]='';input.value='';present(slot,'');
   $('siteMessage').textContent=''
  };
  input.onchange=async()=>{
   const file=input.files[0];if(!file)return;
   const token=versions[slot]=Symbol();busy.add(slot);
   const msg=$('siteMessage');msg.textContent='正在处理图片…';
   try{
    const data=await compress(file);if(token!==versions[slot])return;
    failed.delete(slot);files[slot]=data;
    const blob=new Blob([Uint8Array.from(atob(data),c=>c.charCodeAt(0))],{type:'image/jpeg'});
    const url=URL.createObjectURL(blob),img=$(slot+'Preview');
    img.addEventListener('load',()=>URL.revokeObjectURL(url),{once:true});
    present(slot,url);paint();msg.textContent=''
   }catch{
    if(token!==versions[slot])return;
    failed.add(slot);$(slot+'Clear').hidden=false;msg.textContent='请选择 16 MB 以内的 JPG、PNG 或 WebP 壁纸'
   }finally{if(token===versions[slot])busy.delete(slot)}
  }
 }
 function read(body){
  if(busy.size||failed.size){$('siteMessage').textContent=busy.size?'图片处理中，请稍后保存':'请重新选择或移除无效壁纸';return false}
  body.look={minimalNav:$('minimalNav').checked,minimalHub:$('minimalHub').checked,blur:+blur.value,opacity:+opacity.value};
  for(const slot of slots)if(files[slot]!==undefined)body[slot]=files[slot];
  return true
 }
 return {reset,read}
})();
