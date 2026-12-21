// Mirror assembleUI and withPageSwitch for isolated browser fixtures.
const fs=require('node:fs'),path=require('node:path');
const read=file=>fs.readFileSync(path.join(__dirname,'../cmd/homehub',file),'utf8');
module.exports=read('index.html')
 .replace(/\/\*(ui\/[a-z-]+\.(?:css|js))\*\//g,(_,file)=>read(file))
 .replace('/* page-switch */',()=>read('page_switch.css'));
