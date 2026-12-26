// Shared by the public search box and the authenticated launcher. No network lookups.
const assistant=(()=>{
 const initialCache=new Map(),textCache=new Map();
 let order;
 try{order=new Intl.Collator('zh-CN-u-co-pinyin',{usage:'sort'}).compare}catch{}
 function initial(ch){
  if(initialCache.has(ch))return initialCache.get(ch);
  const heads='八嚓搭蛾发噶哈击喀垃妈拿哦啪七然撒塌挖昔压匝';
  let i=0;
  if(order)while(i<heads.length&&order(ch,heads[i])>=0)i++;
  const value=order?'abcdefghjklmnopqrstwxyz'[i]:ch;
  initialCache.set(ch,value);return value
 }
 function matches(text,q){
  if(text.includes(q))return true;
  if(!/^[a-z0-9]{1,48}$/.test(q)||!/[\u3400-\u9fff]/.test(text))return false;
  let code=textCache.get(text);
  if(!code){
   code=text.replace(/[\u3400-\u9fff]/g,initial);
   if(textCache.size>=2000)textCache.clear();
   textCache.set(text,code)
  }
  return code.includes(q)
 }
 const format=n=>Number.isFinite(n)?String(Number(n.toPrecision(12))):'';
 // Numeric grammar only. Unfinished expressions never shadow an ordinary search.
 function arithmetic(text){
  if(!/^[\d.()+*/^%\s-]+$/.test(text)||!/[+*/^%-]/.test(text))return '';
  const tokens=text.match(/\d+(?:\.\d*)?|\.\d+|[^\s]/g);
  let pos=0,ops=0;
  function primary(){
   const t=tokens[pos++];
   if(t==='-'||t==='+')return (t==='-'?-1:1)*primary();
   let n;
   if(t==='('){n=sum();if(tokens[pos++]!==')')throw Error()}
   else{n=Number(t);if(!Number.isFinite(n))throw Error()}
   if(tokens[pos]==='%'){ops++;pos++;n/=100}
   if(tokens[pos]==='^'){ops++;pos++;n=n**primary()}
   return n
  }
  function product(){
   let n=primary();
   while(['*','/'].includes(tokens[pos])){
    const op=tokens[pos++],b=primary();ops++;
    if(op==='/'&&b===0)throw Error();
    n=op==='*'?n*b:n/b
   }
   return n
  }
  function sum(){
   let n=product();
   while(['+','-'].includes(tokens[pos])){
    const op=tokens[pos++],b=product();ops++;n+=op==='+'?b:-b
   }
   return n
  }
  const n=sum();
  return ops&&pos===tokens.length?format(n):''
 }
 const units=[
  {米:1,m:1,km:1000,公里:1000,千米:1000,cm:.01,厘米:.01,mm:.001,毫米:.001,英寸:.0254,in:.0254,英尺:.3048,ft:.3048,mi:1609.344,英里:1609.344},
  {克:1,g:1,kg:1000,公斤:1000,千克:1000,斤:500,lb:453.59237,磅:453.59237},
  {b:1,kb:1e3,mb:1e6,gb:1e9,tb:1e12,kib:1024,mib:1024**2,gib:1024**3,tib:1024**4},
  {秒:1,s:1,分:60,分钟:60,min:60,h:3600,小时:3600,天:86400,d:86400}
 ];
 const zones={北京:'Asia/Shanghai',上海:'Asia/Shanghai',中国:'Asia/Shanghai',东京:'Asia/Tokyo',新加坡:'Asia/Singapore',马来西亚:'Asia/Kuala_Lumpur',吉隆坡:'Asia/Kuala_Lumpur',达卡:'Asia/Dhaka',孟加拉:'Asia/Dhaka',尼泊尔:'Asia/Kathmandu',加德满都:'Asia/Kathmandu',迪拜:'Asia/Dubai',曼谷:'Asia/Bangkok',伦敦:'Europe/London',纽约:'America/New_York',洛杉矶:'America/Los_Angeles',柏林:'Europe/Berlin',拉各斯:'Africa/Lagos',悉尼:'Australia/Sydney',utc:'UTC',本地:undefined};
 function wallTime(ms,city){
  const timeZone=Object.hasOwn(zones,city)?zones[city]:city;
  if(!Object.hasOwn(zones,city)&&!city.includes('/'))throw Error();
  const parts=new Intl.DateTimeFormat('en-GB',{timeZone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'}).formatToParts(ms);
  const v=Object.fromEntries(parts.map(p=>[p.type,Number(p.value)]));
  return Date.UTC(v.year,v.month-1,v.day,v.hour,v.minute)
 }
 function answer(input,now=Date.now()){
  if(!input||input.length>96)return '';
  try{
   const s=input.toLowerCase().trim().replace(/[×]/g,'*').replace(/[÷]/g,'/').replace(/：/g,':').replace(/=$/,'');
   const time=s.match(/^([a-z_/\u4e00-\u9fff]+?)\s*(\d{1,2}):(\d{2})\s*(?:转|到|→|to|in)\s*([a-z_/\u4e00-\u9fff]+)$/);
   if(time){
    const [,src,h,m,dest]=time;
    if(+h>23||+m>59)return '';
    const day=Math.floor(wallTime(now,src)/86400000)*86400000,local=day+(+h*60+ +m)*60000;
    let stamp=local;
    for(let i=0;i<3;i++)stamp+=local-wallTime(stamp,src);
    if(wallTime(stamp,src)!==local)return '';
    const out=wallTime(stamp,dest);
    return dest+' '+(out<day?'前一天 ':out>=day+86400000?'次日 ':'')+new Date(out).toISOString().slice(11,16)
   }
   const unit=s.match(/^(-?(?:\d+\.?\d*|\.\d+))\s*([a-z°\u4e00-\u9fff]+?)\s*(?:转|换算成|到|→|to|in|=)\s*([a-z°\u4e00-\u9fff]+)$/);
   if(unit){
    const [,n,from,to]=unit;
    const temp=v=>['c','°c','摄氏度'].includes(v)?1:['f','°f','华氏度'].includes(v)?2:0;
    if(temp(from)&&temp(to)&&temp(from)!==temp(to))return format(temp(from)===1?n*1.8+32:(n-32)/1.8)+' '+to;
    const group=units.find(row=>Object.hasOwn(row,from)&&Object.hasOwn(row,to));
    if(!group)return '';
    const value=format(n*group[from]/group[to]);
    return value?value+' '+(group===units[2]?to.replace(/^.|b$/g,c=>c.toUpperCase()):to):''
   }
   return arithmetic(s)
  }catch{return ''}
 }
 return {matches,answer}
})();
