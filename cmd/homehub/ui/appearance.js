const backdrop=(()=>{
 // Start the one visible image while the browser is still parsing the head.
 let timer,look=document.currentScript.dataset,active='',photo;
 // Keep just two small palettes for this tab. Match the image digest
 // before reuse and treat storage contents as untrusted numbers.
 function tint(body,r,g,b,light){
  body.style.setProperty('--wall-color','rgb('+[r,g,b].join(',')+')');
  body.style.setProperty('--wall-light',light.toFixed(3))
 }
 function restore(body,slot,key){
  try{
   const [id,r,g,b,light]=JSON.parse(sessionStorage.getItem('homehub.tint.'+slot))??[];
   if(id!==key||![r,g,b].every(v=>Number.isInteger(v)&&v>=0&&v<=255)||!Number.isFinite(light)||light<0||light>1)return false;
   tint(body,r,g,b,light);return true
  }catch{return false}
 }
 function refresh(){
  clearTimeout(timer);
  const now=new Date(),h=now.getHours();
  const dark=h<7||h>=19;
  const slot=look.night&&(!look.day||dark)?'night':'day',key=look[slot];
  const visible=!!key&&/^[a-f0-9]{32}$/.test(key)&&Number(look.opacity)>0;
  const url=visible?'/site-wallpaper?slot='+slot+'&v='+key:'';
  const body=document.body;
  if(!body){
   if(url){
    const hint=document.createElement('link');
    hint.rel='preload';hint.as='image';hint.fetchPriority='high';hint.href=url;
    document.head.append(hint)
   }
   return
  }
  body.classList.toggle('pictured',visible);
  body.style.setProperty('--mist',Number(look.blur||0)+'px');
  body.style.setProperty('--strength',String(Number(look.opacity||0)/100));
  if(url!==active){
   active=url;photo?.remove();photo=null;
   body.style.setProperty('--wall-color','');
   body.style.setProperty('--wall-light','');
   if(url){
    // One image consumes the preload, paints the wallpaper and supplies the palette.
    const img=photo=document.createElement('img');
    img.className='wallpaper';img.alt='';img.decoding='async';img.fetchPriority='high';
    if(!restore(body,slot,key))img.onload=()=>{if(img===photo)sample(body,img,slot,key)};
    img.onerror=()=>{
     if(img!==photo)return;
     img.remove();photo=null;active='';body.classList.remove('pictured');
     body.style.setProperty('--wall-color','');body.style.setProperty('--wall-light','')
    };
    img.src=url;body.prepend(img)
   }
  }
  if(look.night&&look.day&&!document.hidden){
   const next=new Date(now);next.setHours(h<7?7:h<19?19:31,0,0,0);
   timer=setTimeout(refresh,Math.max(100,next-now+100))
  }
 }
 function sample(body,image,slot,key){
  try{
   const canvas=document.createElement('canvas');
   canvas.width=canvas.height=24;
   const ctx=canvas.getContext('2d');
   ctx.drawImage(image,0,0,24,24);
   const pixels=ctx.getImageData(0,0,24,24).data;
   // Group close colours, favouring chroma over small exposure differences.
   const bins=[];
   let main,light=0;
   for(let i=0;i<pixels.length;i+=4){
    const r=pixels[i],g=pixels[i+1],b=pixels[i+2];
    light+=.2126*r+.7152*g+.0722*b;
    const id=(r>>6)*16+(g>>6)*4+(b>>6);
    const bin=bins[id]??={count:0,weight:0,r:0,g:0,b:0};
    bin.count++;bin.r+=r;bin.g+=g;bin.b+=b;
    bin.weight+=1+(Math.max(r,g,b)-Math.min(r,g,b))/100;
    if(!main||bin.weight>main.weight)main=bin
   }
   const rgb=[main.r,main.g,main.b].map(x=>Math.round(x/main.count));
   const tone=light/(pixels.length/4*255);
   tint(body,...rgb,tone);
   try{sessionStorage.setItem('homehub.tint.'+slot,JSON.stringify([key,...rgb,tone]))}catch{}
  }catch{/* Canvas readback may be restricted. Keep the neutral palette. */}
 }
 function apply(info){
  const v=info.look||{};
  document.body.dataset.compact=String(!!v.minimalHub);
  look={day:info.dayKey,night:info.nightKey,blur:v.blur,opacity:v.opacity};refresh()
 }
 document.addEventListener('visibilitychange',refresh);
 refresh();
 return {apply,refresh}
})();
