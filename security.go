package main

import (
 "crypto/hmac"
 "crypto/sha1"
 "encoding/base32"
 "encoding/binary"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "strings"
 "time"
)

const maxSessions=64

func parseTOTPSecret(raw string)([]byte,error){
 if raw==""{return nil,nil}
 if len(raw)>256{return nil,errors.New("invalid TOTP secret")}
 normalized:=strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw)," ",""))
 normalized=strings.TrimRight(normalized,"=")
 b,e:=base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(normalized)
 if e!=nil||len(b)<16||len(b)>64{return nil,errors.New("invalid TOTP secret")}
 return b,nil
}
func totpCode(secret []byte,step int64)string{
 var counter [8]byte
 binary.BigEndian.PutUint64(counter[:],uint64(step))
 h:=hmac.New(sha1.New,secret);h.Write(counter[:]);sum:=h.Sum(nil)
 offset:=int(sum[len(sum)-1]&15)
 value:=binary.BigEndian.Uint32(sum[offset:offset+4])&0x7fffffff
 return fmt.Sprintf("%06d",value%1000000)
}
// Serialize consumption and reject reuse of the same or earlier time step.
// Replay memory survives compatible restarts when persistent sessions are enabled.
func (a *App) consumeTOTP(code string,now time.Time)bool{
 if len(code)!=6{return false}
 for _,c:=range code{if c<'0'||c>'9'{return false}}
 a.authMu.Lock();defer a.authMu.Unlock()
 step:=now.Unix()/30
 for _,n:=range []int64{step,step-1,step+1}{
  if n>a.lastTOTPStep&&hmac.Equal([]byte(totpCode(a.totpSecret,n)),[]byte(code)){
   a.lastTOTPStep=n;return a.saveSessionsLocked()==nil
  }
 }
 return false
}
func (a *App) pruneSessions(now time.Time){
 for id,until:=range a.sessions{if !until.After(now){a.cancelSessionLocked(id);delete(a.sessions,id)}}
}
func (a *App) addSession(id string,until time.Time)bool{return a.createSession(id,until)==nil}
func (a *App) revokeSession(r *http.Request)error{
 c,e:=r.Cookie(requestSessionCookie(r));if e!=nil{return nil}
 p:=strings.Split(c.Value,".");if len(p)!=3{return nil}
 a.authMu.Lock();defer a.authMu.Unlock();a.cancelSessionLocked(p[1]);delete(a.sessions,p[1])
 return a.persistRevocationLocked()
}
func (a *App) expireCookie(w http.ResponseWriter,req ...*http.Request){
 secure:=a.secure;name:=cookieName;if len(req)>0{secure=a.requestUsesSecureCookies(req[0]);name=requestSessionCookie(req[0])}
 http.SetCookie(w,&http.Cookie{Name:name,Path:"/",MaxAge:-1,HttpOnly:true,Secure:secure,SameSite:http.SameSiteStrictMode})
}
func (a *App) authSummary()map[string]any{
 a.authMu.Lock();defer a.authMu.Unlock();a.pruneSessions(time.Now())
 return map[string]any{"totp_enabled":len(a.totpSecret)>0,"active_sessions":len(a.sessions),"max_sessions":maxSessions,"session_lifetime_hours":12,"password_complexity_required":false,"web_password_supported":a.webPasswordSupported(),"session_stream_cancellation":true,"persistent_sessions":a.durableSessions,"cookie_secure":a.secure,"external_entry_configured":a.externalEntryConfig().Origin!="","origin_configured":a.origin!="","origin_valid":a.origin==""||normalizedOrigin(a.origin,false)!="","http_secure_cookie_mismatch":a.secure&&strings.HasPrefix(normalizedOrigin(a.origin,false),"http://")}
}
func (a *App) securityStatus(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 s:=a.authSummary();markNativeAuthSummary(s,r)
 w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(s)
}
func (a *App) logoutAll(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 e:=a.revokeAllSessions()
 a.expireCookie(w,r);if e!=nil{http.Error(w,"当前会话已注销，但磁盘保存失败。",500);return};a.event("logout_all","",200,0,"")
 w.Header().Set("Content-Type","application/json");fmt.Fprintln(w,"{}")
}
