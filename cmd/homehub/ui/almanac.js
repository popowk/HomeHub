// Hong Kong Observatory dates (README). Each row stores lunar New Year
// (MMDD), leap month, 29/30-day month bits, and one term-pair key per month.
// A = 318 (3rd and 18th), B = 418, etc. 1999 covers early 2000 only.
const chineseDate=(()=>{
 const pairs=[318,418,419,420,519,520,521,620,621,622,721,722,723,822,823,824,924];
 const years={
  1999:[216,0,'100100101110'],
  2000:[205,0,'110010010110','ICFDGGLMMOLK'],
  2001:[124,4,'1101010010101','FBFFGGMMMOLL'],
  2002:[212,0,'110101001010','FCIFIIMOOOLL'],
  2003:[201,0,'110110100101','HCIFIJMOOQOL'],
  2004:[122,2,'0101101010101','ICFDGGLMMOLK'],
  2005:[209,0,'010101101010','FBFFGGMMMOLL'],
  2006:[129,7,'1010101011011','FCIFGIMMOOLL'],
  2007:[218,0,'001001011101','HCIFIJMOOQOL'],
  2008:[207,0,'100100101101','ICFDGGLMLOLK'],
  2009:[126,5,'1100100101011','FBFDGGMMMOLL'],
  2010:[214,0,'101010010101','FCIFGIMMOOLL'],
  2011:[203,0,'101101001010','HCIFIJMOOPOL'],
  2012:[123,4,'1011010101010','ICFDFGLMLOLK'],
  2013:[210,0,'101011010101','FBFDGGLMMOLL'],
  2014:[131,9,'0101010110101','FCIFGIMMOOLL'],
  2015:[219,0,'010010111010','HCIFIJMOOPNL'],
  2016:[208,0,'101001011011','HCFCFGLMLOLK'],
  2017:[128,6,'0101001010111','FAFDGGLMMOLL'],
  2018:[216,0,'010100101011','FCGFGIMMOOLL'],
  2019:[205,0,'101010010011','FCIFIIMOOPNL'],
  2020:[125,4,'0111010010101','HCFCFGJLLOLK'],
  2021:[212,0,'011010101010','FAFDGGLMMOLK'],
  2022:[201,0,'101011010101','FCFFGIMMMOLL'],
  2023:[122,2,'0100110110101','FCIFIIMOOPNL'],
  2024:[210,0,'010010110110','HCFCFGJLLOLI'],
  2025:[129,6,'1010010101110','FAFDGGLMMOLK'],
  2026:[217,0,'101001001110','FBFFGGMMMOLL'],
  2027:[206,0,'110100100110','FCIFIIMOOOLL'],
  2028:[126,5,'1110100100110','HCFCFGJLLOLI'],
  2029:[213,0,'110101010011','FAFDGGLMMOLK'],
  2030:[203,0,'010110101010','FBFFGGMMMOLL'],
  2031:[123,3,'0110101101010','FCIFIIMOOOLL'],
  2032:[211,0,'100101101101','HCFCFGJLLOLI'],
  2033:[131,11,'0100101011101','FAFDGGLMMOLK'],
  2034:[219,0,'010010101101','FBFFGGMMMOLL'],
  2035:[208,0,'101001001101','FCIFGIMMOOLL'],
  2036:[128,6,'1101001001011','HCFCFGJLLOLI'],
  2037:[215,0,'110100100101','FAFDGGLMMOLK'],
  2038:[204,0,'110101010010','FBFFGGMMMOLL'],
  2039:[124,5,'1101101010100','FCIFGIMMOOLL'],
  2040:[212,0,'101101011010','HCFCFGJLLOLI'],
  2041:[201,0,'010101101101','FAFDFGLMLOLK'],
  2042:[122,2,'0100101011011','FBFDGGMMMOLL'],
  2043:[210,0,'010010011011','FCIFGIMMOOLL'],
  2044:[130,7,'1010010010111','HCFCFGJLLMLI'],
  2045:[217,0,'101001001011','FAFCFGLMLOLK'],
  2046:[206,0,'101010100101','FBFDGGLMMOLL'],
  2047:[126,5,'1011010100101','FCIFGIMMOOLL'],
  2048:[214,0,'011011010010','HCFCFFJLLMKI'],
  2049:[202,0,'101011011010','EAFCFGJLLOLK'],
  2050:[123,3,'0101010110110','FAFDGGLMMOLL']
 };
 const terms='小寒 大寒 立春 雨水 惊蛰 春分 清明 谷雨 立夏 小满 芒种 夏至 小暑 大暑 立秋 处暑 白露 秋分 寒露 霜降 立冬 小雪 大雪 冬至'.split(' ');
 const months='正 二 三 四 五 六 七 八 九 十 冬 腊'.split(' ');
 const digits='一二三四五六七八九十';
 function dayName(day){
  if(day===20)return '二十';
  if(day===30)return '三十';
  return (day<=10?'初':day<20?'十':'廿')+digits[(day-1)%10]
 }
 return (year,month,day)=>{
  const pair=pairs[years[year]?.[3]?.charCodeAt(month-1)-65];
  if(!pair)return null;
  const idx=(month-1)*2;
  const term=day===Math.floor(pair/100)?terms[idx]:day===pair%100?terms[idx+1]:'';
  const y=month*100+day<years[year][0]?year-1:year;
  const [start,leap,lengths]=years[y];
  // Use UTC for day arithmetic only, preserving the civil date across DST.
  let offset=(Date.UTC(year,month-1,day)-Date.UTC(y,Math.floor(start/100)-1,start%100))/86400000;
  for(let i=0;i<lengths.length;i++){
   const length=29+Number(lengths[i]);
   if(offset<length){
    const afterLeap=leap>0&&i>=leap;
    const name=(afterLeap&&i===leap?'闰':'')+months[afterLeap?i-1:i]+'月';
    const date=dayName(offset+1);
    return {lunar:name+date,short:offset?date:name,term}
   }
   offset-=length
  }
  return null
 }
})();
