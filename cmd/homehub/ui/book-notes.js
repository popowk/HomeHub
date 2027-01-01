// Also used by the signed-in navigation page. Keep notes out of card markup.
const bookNotes=(()=>{
 let dialog,editor,message,save,trigger,original,busy=false,serial=0;
 function setup(){
  dialog=document.createElement('dialog');dialog.className='note-sheet';
  dialog.setAttribute('aria-labelledby','noteTitle');
  dialog.innerHTML='<form><strong id="noteTitle"></strong><label>私密备注<textarea rows="6" maxlength="2000" placeholder="用途、注意事项等，请勿填写密码"></textarea></label><p role="status"></p><div><button type="button">取消</button><button type="submit">保存</button></div></form>';
  document.body.append(dialog);
  editor=dialog.querySelector('textarea');message=dialog.querySelector('p');
  save=dialog.querySelector('button[type=submit]');
  dialog.querySelector('button[type=button]').onclick=()=>{if(!busy)dialog.close()};
  dialog.oncancel=e=>{if(busy)e.preventDefault()};
  dialog.onclose=()=>{if(dialog.open)return;serial++;editor.value=original='';trigger=null};
  dialog.querySelector('form').onsubmit=async e=>{
   e.preventDefault();
   if(busy||save.disabled)return;
   busy=save.disabled=editor.readOnly=true;message.textContent='正在保存…';
   try{
    const result=await request({ref:trigger.dataset.ref,previous:original,note:editor.value});
    trigger.classList.toggle('noted',!!result.note);
    dialog.close()
   }catch(err){
    message.textContent=err.status===409?'备注已在其他页面修改。请先复制当前内容，再重新打开。':err.status===401?'登录已失效，请重新登录。':'保存失败，请检查书签和网络。';
    save.disabled=err.status===409
   }finally{busy=editor.readOnly=false}
  }
 }
 async function request(body){
  const r=await fetch('/api/bookmark-note',{method:'POST',credentials:'same-origin',cache:'no-store',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
  if(!r.ok)throw r;
  return r.json()
 }
 async function open(button,title){
  if(!dialog)setup();
  if(dialog.open)return;
  const ticket=++serial;trigger=button;
  dialog.querySelector('strong').textContent=title;
  save.disabled=editor.disabled=true;editor.value='';
  message.textContent='正在读取…';dialog.showModal();
  try{
   const result=await request({ref:button.dataset.ref});
   if(ticket!==serial||!dialog.open)return;
   original=editor.value=result.note;button.classList.toggle('noted',!!original);
   save.disabled=editor.disabled=false;message.textContent='仅登录后可见，清空并保存可删除。';editor.focus()
  }catch(err){
   if(ticket===serial)message.textContent=err.status===401?'登录已失效，请重新登录。':'无法读取备注，请刷新页面。'
  }
 }
 const icon=document.createElement('button');
 icon.type='button';icon.className='note-open';icon.title='私密备注';
 icon.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 3.5h14a1 1 0 0 1 1 1V15l-5.5 5.5H5a1 1 0 0 1-1-1v-15a1 1 0 0 1 1-1ZM14 20v-6h6M8 8h8M8 12h3"/></svg>';
 function prepare(tile){
  if(!tile?.classList.contains('book-tile'))return;
  const current=tile.querySelector('.note-open');
  if(current)return current;
  const button=icon.cloneNode(true);
  button.dataset.ref=tile.dataset.cardRef;
  button.classList.toggle('noted',tile.hasAttribute('data-noted'));
  button.setAttribute('aria-label','私密备注 · '+tile.querySelector('a b').textContent);
  tile.append(button);return button
 }
 function wrap(link,ref,noted){
  const tile=document.createElement('div');
  tile.className='book-tile';tile.dataset.cardRef=ref;
  if(noted)tile.setAttribute('data-noted','');
  tile.append(link);return tile
 }
 document.addEventListener('click',e=>{
  const button=e.target.closest('.book-tile .note-open');
  if(button)open(button,button.parentElement.querySelector('a b').textContent)
 });
 document.addEventListener('contextmenu',e=>{
  if(e.shiftKey||e.metaKey||e.ctrlKey||e.defaultPrevented)return;
  const link=e.target.closest('.book-tile > a.site');
  if(!link)return;
  e.preventDefault();open(prepare(link.parentElement),link.querySelector('b').textContent)
 });
 document.addEventListener('focusin',e=>{
  if(e.target.matches('.book-tile > a'))prepare(e.target.parentElement)
 });
 return {wrap,prepare}
})();
