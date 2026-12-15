package main

import (
 "net/http"
 "net/url"
 "strings"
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
