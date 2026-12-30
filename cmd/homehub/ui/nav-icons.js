// Native lazy loading may fetch several screens ahead. Observe the links
// inside the scrolling main pane, including jumps, search and reflow.
(()=>{
 function activate(link){
  const img=link.querySelector('img[data-icon]');
  if(img){
   img.onload=()=>{if(img.naturalWidth)img.className='ready'};
   img.src=img.dataset.icon;delete img.dataset.icon
  }
  if(typeof bookNotes!=='undefined')bookNotes.prepare(link.parentElement)
 }
 const targets=content.querySelectorAll('a.site');
 if(!window.IntersectionObserver){targets.forEach(activate);return}
 const observer=new IntersectionObserver(entries=>{
  for(const e of entries){
   if(!e.isIntersecting)continue;
   observer.unobserve(e.target);
   activate(e.target)
  }
 },{root:content,rootMargin:'96px 0px'});
 targets.forEach(link=>observer.observe(link))
})();
