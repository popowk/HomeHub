// Each list has its own scrolling pane. Retire its old targets on redraw.
const iconObservers=new WeakMap();
function watchIcons(list,selector,activate,root=null,margin=0){
 iconObservers.get(list)?.disconnect();
 const targets=list.querySelectorAll(selector);
 if(!targets.length)return;
 if(!window.IntersectionObserver){targets.forEach(activate);return}
 const observer=new IntersectionObserver(entries=>{
  for(const {target,isIntersecting} of entries){
   if(!isIntersecting)continue;
   observer.unobserve(target);
   if(target.isConnected)activate(target)
  }
 },{root,rootMargin:margin+'px 0px'});
 iconObservers.set(list,observer);
 targets.forEach(target=>observer.observe(target))
}
