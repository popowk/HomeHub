package main

import (
 "encoding/base64"
 "errors"
 "net/http"
 "net/url"
 "path"
 "strings"
)

func serviceCookiePrefix(id string) string {return "hhp_"+id+"__"}
func encodeServiceCookie(id,name string) string {
 return serviceCookiePrefix(id)+base64.RawURLEncoding.EncodeToString([]byte(name))
}
func decodeServiceCookie(id,name string)(string,bool){
 prefix:=serviceCookiePrefix(id)
 if !strings.HasPrefix(name,prefix){return "",false}
 b,e:=base64.RawURLEncoding.DecodeString(strings.TrimPrefix(name,prefix))
 if e!=nil||len(b)==0||len(b)>256{return "",false}
 return string(b),true
}
// Device auth cookies are separate across the native TLS / legacy routes,
// too. The Secure prefix is used with (deliberately) device-specific paths.
const nativeDeviceCookiePrefix = "__Secure-hhn_"
func encodeRequestServiceCookie(r *http.Request,id,name string)string{
	encoded:=encodeServiceCookie(id,name)
	if nativeRequestOrigin(r)!=""{return nativeDeviceCookiePrefix+encoded}
	return encoded
}
func decodeRequestServiceCookie(r *http.Request,id,name string)(string,bool){
	if nativeRequestOrigin(r)!=""{
		var ok bool
		name,ok=strings.CutPrefix(name,nativeDeviceCookiePrefix)
		if !ok{return "",false}
	}
	return decodeServiceCookie(id,name)
}
// Preserve upstream cookie paths within the service prefix, so equal names in
// separate services cannot collide. This is not an origin security boundary.
func proxyCookiePath(base,mode,p string)string{
 if p==""||!strings.HasPrefix(p,"/"){return base+"/"}
 clean:=path.Clean(p)
 if strings.HasSuffix(p,"/")&&clean!="/"{clean+="/"}
 if mode=="prefix"&&(clean==base||strings.HasPrefix(clean,base+"/")){return clean}
 return base+clean
}
func rewriteLocation(raw string,target,requestURL *url.URL,base,mode string)(string,error){
 u,e:=url.Parse(raw);if e!=nil{return "",errors.New("invalid redirect")}
 resolved:=requestURL.ResolveReference(u)
 same:=strings.EqualFold(resolved.Host,target.Host)&&strings.EqualFold(resolved.Scheme,target.Scheme)&&resolved.User==nil
 if adaptiveDeviceMode(mode){same=sameAdaptiveDeviceOrigin(resolved,target)}
 if !same{
  return "",errors.New("external redirect denied")
 }
 if strings.Contains(resolved.Path,"\\")||strings.ContainsRune(resolved.Path,0){return "",errors.New("invalid redirect path")}
 clean:=path.Clean(resolved.Path)
 if !strings.HasPrefix(clean,"/"){clean="/"+clean}
 if strings.HasSuffix(resolved.Path,"/")&&clean!="/"{clean+="/"}
 // Resolve encoded dot segments as well. A redirect must not leave its own service.
 if mode=="prefix"&&(clean==base||strings.HasPrefix(clean,base+"/")){resolved.Path=clean}else{resolved.Path=base+clean}
 resolved.RawPath=""
 resolved.Host="";resolved.Scheme="";resolved.User=nil
 return resolved.String(),nil
}
func isProxyWorker(r *http.Request)bool{
 return strings.EqualFold(r.Header.Get("Sec-Fetch-Dest"),"serviceworker")||strings.EqualFold(r.Header.Get("Service-Worker"),"script")
}
