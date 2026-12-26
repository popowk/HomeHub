// One cached forecast after first paint, no requests for background tabs.
(()=>{
 let refreshAt=0,loading=false,timer;
 async function sync(){
  clearTimeout(timer);
  if(document.hidden||loading)return;
  if(Date.now()>=refreshAt){
   loading=true;
   const controller=new AbortController(),stop=setTimeout(()=>controller.abort(),8500);
   try{
    const r=await fetch('/api/weather',{cache:'no-store',credentials:'same-origin',signal:controller.signal});
    if(!r.ok)throw Error();
    const v=await r.json();
    paintSky(document.body,weatherScene(v.current));
    refreshAt=Date.now()+(v.stale?120000:900000)
   }catch{
    paintSky(document.body,'');refreshAt=Date.now()+120000
   }finally{clearTimeout(stop);loading=false}
  }
  if(!document.hidden)timer=setTimeout(sync,Math.max(250,refreshAt-Date.now()))
 }
 document.addEventListener('visibilitychange',sync);
 requestAnimationFrame(()=>setTimeout(sync,0))
})();
