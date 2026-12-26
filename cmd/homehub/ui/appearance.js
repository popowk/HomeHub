const backdrop=(()=>{
 const body=document.body;
 let timer,look=body.dataset;
 function refresh(){
  clearTimeout(timer);
  const now=new Date(),h=now.getHours();
  const dark=h<7||h>=19;
  const slot=look.night&&(!look.day||dark)?'night':'day',key=look[slot];
  const visible=!!key&&/^[a-f0-9]{32}$/.test(key)&&Number(look.opacity)>0;
  body.classList.toggle('pictured',visible);
  body.style.setProperty('--wall',visible?'url("/site-wallpaper?slot='+slot+'&v='+key+'")':'none');
  body.style.setProperty('--mist',Number(look.blur||0)+'px');
  body.style.setProperty('--strength',String(Number(look.opacity||0)/100));
  if(look.night&&look.day&&!document.hidden){
   const next=new Date(now);next.setHours(h<7?7:h<19?19:31,0,0,0);
   timer=setTimeout(refresh,Math.max(100,next-now+100))
  }
 }
 function apply(info){
  const v=info.look||{};
  body.dataset.compact=String(!!v.minimalHub);
  look={day:info.dayKey,night:info.nightKey,blur:v.blur,opacity:v.opacity};refresh()
 }
 document.addEventListener('visibilitychange',refresh);
 refresh();
 return {apply}
})();
