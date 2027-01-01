// Shared with the signed-in navigation. Never store the user's location in the page.
function weatherScene(current){
 const code=current?.weather_code;
 if(!Number.isInteger(code))return '';
 if(code===45||code===48)return 'mist';
 if((code>=71&&code<=77)||code===85||code===86)return 'snow';
 if(code>=95)return 'storm';
 if(code>=51&&code<=67||code>=80&&code<=82)return 'rain';
 if(!current.is_day)return code===3?'cloud':'night';
 return code===0?'sun':'cloud'
}
function restoreSky(){
 const hint=document.body.dataset.skyHint;
 if(!hint)return;
 const [weather_code,is_day]=hint.split(',').map(Number);
 paintSky(document.body,weatherScene({weather_code,is_day}))
}
function paintSky(root,scene){
 const old=root.querySelector(':scope > .weather-sky');
 if(!scene){old?.remove();root.removeAttribute('data-weather');return}
 const style=document.getElementById('skyStyle');
 if(style&&!style.textContent)needUI('sky');
 root.dataset.weather=scene;
 if(old)return;
 const sky=document.createElement('div');
 sky.className='weather-sky';sky.setAttribute('aria-hidden','true');
 sky.append(document.createElement('i'),document.createElement('i'));
 root.prepend(sky)
}
