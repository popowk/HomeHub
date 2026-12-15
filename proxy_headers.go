package main

import (
 "net/http"
 "net/url"
 "strings"
 "strconv"
 "time"
)

// Only called after HomeHub has authenticated the request and checked its origin.
// Never forward edge identity assertions or the original hub referer to devices.
func adaptUpstreamHeaders(h http.Header,target *url.URL,base,mode string,r *http.Request){
 for k:=range h{
  lower:=strings.ToLower(k)
  if lower=="forwarded"||lower=="proxy-authorization"||lower=="x-real-ip"||lower=="true-client-ip"||lower=="x-original-url"||lower=="x-rewrite-url"||lower=="remote-user"||strings.HasPrefix(lower,"x-forwarded-")||strings.HasPrefix(lower,"cf-access-")||strings.HasPrefix(lower,"cf-connecting-")||strings.HasPrefix(lower,"x-auth-request-")||strings.HasPrefix(lower,"x-authelia-")||strings.HasPrefix(lower,"x-authentik-")||strings.HasPrefix(lower,"tailscale-user-"){h.Del(k)}
 }
 upstreamOrigin:=target.Scheme+"://"+target.Host
 // Browser-origin validation already occurred for mutations. For WebSocket
 // GETs, only rewrite an Origin whose host is exactly the hub request host.
 if raw:=r.Header.Get("Origin");raw!=""{
  // The outer server already validated Origin against its configured public
  // origin. Here normalize default ports and host casing before rewriting.
  u,e:=url.Parse(raw)
  if e==nil&&normalizedOrigin(raw,false)!=""&&normalizedOrigin(u.Scheme+"://"+r.Host,false)==normalizedOrigin(raw,false){h.Set("Origin",upstreamOrigin)}else{h.Del("Origin")}
 }
 if raw:=r.Header.Get("Referer");raw!=""{
  h.Del("Referer")
  u,e:=url.Parse(raw)
  if e==nil&&u.User==nil&&normalizedOrigin(raw,true)!=""&&normalizedOrigin(u.Scheme+"://"+r.Host,false)==normalizedOrigin(raw,true)&&strings.HasPrefix(u.Path,base+"/"){
   p:=u.Path
   if mode!="prefix"{p=strings.TrimPrefix(p,base)}
   v:=url.URL{Scheme:target.Scheme,Host:target.Host,Path:p}
   h.Set("Referer",v.String())
  }
 }
}

func (a *App) validWebSocketOrigin(r *http.Request)bool{
 expected:=a.expectedOrigin(r)
 return expected!=""&&normalizedOrigin(r.Header.Get("Origin"),false)==expected
}

func(a *App) proxyLoginTrace(s Service,r *http.Request,resp *http.Response,cs []*http.Cookie){
 // Only fixed classifications and counts. Never record login credentials,
 // request paths, query parameters, cookie names/values or authorization.
 method:="other";switch r.Method{case "GET","POST","PUT","PATCH","DELETE","HEAD","OPTIONS":method=r.Method}
 sent:=0
 for _,c:=range r.Cookies(){if _,ok:=decodeServiceCookie(s.ID,c.Name);ok{sent++}}
 readable,secure:=0,0
 for _,c:=range cs{if !c.HttpOnly{readable++};if c.Secure{secure++}}
 policy:="default_same_origin"
 if len(resp.Header.Values("Referrer-Policy"))>0{policy="upstream_explicit";for _,v:=range resp.Header.Values("Referrer-Policy"){if strings.Contains(strings.ToLower(v),"no-referrer"){policy="upstream_no_referrer";break}}}
 if method=="GET"&&len(cs)==0&&resp.StatusCode<400&&policy=="default_same_origin"{return}
 detail:="method="+method+";cookies_in="+strconv.Itoa(sent)+";cookies_set="+strconv.Itoa(len(cs))+";js_readable_set="+strconv.Itoa(readable)+";secure_set="+strconv.Itoa(secure)+";policy="+policy
 if resp.Header.Get("Location")!=""{detail+=";redirect"}
 a.event("proxy_login_trace",s.ID,resp.StatusCode,0,detail)
}
func(a *App) proxyPathDiagnostic(r *http.Request){
 raw:=r.Header.Get("Referer")
 if raw==""||normalizedOrigin(raw,true)!=a.expectedOrigin(r){return}
 u,e:=url.Parse(raw);if e!=nil||!strings.HasPrefix(u.Path,"/p/"){return}
 p:=strings.SplitN(strings.TrimPrefix(u.Path,"/p/"),"/",2)
 if len(p)!=2{return}
 a.mu.RLock();found:=false;for _,s:=range a.services{if s.ID==p[0]&&s.Mode!="direct"{found=true;break}};a.mu.RUnlock()
 if !found{return}
 // Never route a root-level request automatically from Referer. Multiple
 // applications share the origin and root API paths belong to HomeHub.
 a.authDiagMu.Lock()
 if a.authDiag==nil{a.authDiag=map[string]time.Time{}}
 key:="escaped_proxy:"+p[0]
 if time.Since(a.authDiag[key])<5*time.Second{a.authDiagMu.Unlock();return}
 a.authDiag[key]=time.Now();a.authDiagMu.Unlock()
 a.event("proxy_path_escape",p[0],0,0,"request_left_service_prefix")
}
