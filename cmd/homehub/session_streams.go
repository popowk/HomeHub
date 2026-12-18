package main

import (
 "context"
 "crypto/hmac"
 "net/http"
 "strings"
 "time"
)

type sessionStream struct {
 ctx context.Context
 cancel context.CancelFunc
}

// Caller holds authMu.
func (a *App) cancelSessionLocked(id string){
 if s:=a.sessionStreams[id];s!=nil{s.cancel();delete(a.sessionStreams,id)}
}
func (a *App) revokeAllSessions()error{
 a.authMu.Lock();defer a.authMu.Unlock()
 for id:=range a.sessionStreams{a.cancelSessionLocked(id)}
 a.sessions=make(map[string]time.Time)
 return a.persistRevocationLocked()
}
// Bind each proxied request to the current server-side session, while retaining
// its original request context. Logout/expiry cancels the upstream request,
// including a ReverseProxy WebSocket upgrade. Direct iframe traffic is separate.
func (a *App) bindProxySession(r *http.Request)(*http.Request,func(),bool){
 c,e:=r.Cookie(requestSessionCookie(r));if e!=nil{return r,func(){},false}
 p:=strings.Split(c.Value,".");if len(p)!=3{return r,func(){},false}
 t,e:=time.Parse(time.RFC3339,p[0]);if e!=nil||!hmac.Equal([]byte(a.signSession(r,p[0]+"."+p[1])),[]byte(p[2])){return r,func(){},false}
 return a.bindProxySessionID(r,p[1],t)
}
// Only callers that already validated a portal cookie or a device-specific,
// opaque gate may bind a request to the corresponding server-side session.
func (a *App) bindProxySessionID(r *http.Request,id string,t time.Time)(*http.Request,func(),bool){
 a.authMu.Lock()
 until,ok:=a.sessions[id]
 if !ok||!until.Equal(t)||!until.After(time.Now()){a.authMu.Unlock();return r,func(){},false}
 if a.sessionStreams==nil{a.sessionStreams=make(map[string]*sessionStream)}
 s:=a.sessionStreams[id]
 if s==nil{ctx,cancel:=context.WithDeadline(context.Background(),until);s=&sessionStream{ctx,cancel};a.sessionStreams[id]=s}
 a.authMu.Unlock()
 ctx,cancel:=context.WithCancel(r.Context())
 stop:=context.AfterFunc(s.ctx,cancel)
 if s.ctx.Err()!=nil{cancel()}
 return r.WithContext(ctx),func(){stop();cancel()},true
}
