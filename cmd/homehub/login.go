package main

import(
 "crypto/hmac"
 "crypto/rand"
 "encoding/base64"
 _ "embed"
 "html/template"
 "log"
 "net"
 "net/http"
 "net/netip"
 "net/url"
 "strings"
 "time"
)

const maxLoginFormBytes = 8192

func(a *App) cookieFailure(r *http.Request)string{
 c,e:=r.Cookie(requestSessionCookie(r));if e!=nil{return "cookie_missing"}
 if len(c.Value)>512{return "cookie_malformed"}
 p:=strings.Split(c.Value,".");if len(p)!=3{return "cookie_malformed"}
 t,e:=time.Parse(time.RFC3339,p[0]);if e!=nil{return "cookie_malformed"}
 if !t.After(time.Now()){return "cookie_expired"}
 if !hmac.Equal([]byte(a.signSession(r,p[0]+"."+p[1])),[]byte(p[2])){return "cookie_signature"}
 a.authMu.Lock();defer a.authMu.Unlock()
 expiry,ok:=a.sessions[p[1]]
 if !ok||!expiry.Equal(t)||!expiry.After(time.Now()){return "session_revoked_or_missing"}
 return ""
}
func(a *App) authenticated(r *http.Request)bool{return a.cookieFailure(r)==""}
func normalizedOrigin(raw string,referer bool)string{
 u,e:=url.Parse(raw)
 if e!=nil||u.User!=nil||u.Hostname()==""||(u.Scheme!="http"&&u.Scheme!="https")||u.Opaque!=""{return ""}
 if !referer&&(u.Path!=""||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""){return ""}
 host:=strings.ToLower(u.Host)
 if u.Scheme=="http"&&u.Port()=="80"{host=strings.TrimSuffix(host,":80")}
 if u.Scheme=="https"&&u.Port()=="443"{host=strings.TrimSuffix(host,":443")}
 return u.Scheme+"://"+host
}
func(a *App) expectedOrigin(r *http.Request)string{
 if origin,reason:=a.publicOrigin(r);origin!=""||reason!=""{return origin}
 if alias:=a.loopbackPortalOrigin(r);alias!=""{return alias}
 if a.origin!=""{return normalizedOrigin(a.origin,false)}
 scheme:="http";if a.secure||r.TLS!=nil{scheme="https"}
 return normalizedOrigin(scheme+"://"+r.Host,false)
}
// A browser on the same machine may use the local port mapping instead of the
// private-IP URL. This exception applies to the portal only, not device proxy trust.
func(a *App) loopbackPortalOrigin(r *http.Request)string{
 if a.secure||r.TLS!=nil||forwardingMetadata(r.Header)||strings.HasPrefix(r.URL.Path,"/p/"){return ""}
 if r.Header.Get("Sec-Fetch-Site")!="same-origin"{return ""}
 configured:=normalizedOrigin(a.origin,false)
 authority,ok:=strings.CutPrefix(configured,"http://");if !ok{return ""}
 _,port,ok:=privateHTTPAuthority(authority);if !ok||port==80{return ""}
 if r.Host!="127.0.0.1:"+strings.SplitN(authority,":",2)[1]{return ""}
 peer,_,err:=net.SplitHostPort(r.RemoteAddr);if err!=nil{return ""}
 ip,err:=netip.ParseAddr(peer);if err!=nil||ip.Zone()!=""{return ""}
 ip=ip.Unmap()
 if !ip.IsLoopback()&&!(ip.Is4()&&ip.IsPrivate()){return ""}
 return "http://"+r.Host
}
func(a *App) originFailure(r *http.Request)string{
 if _,reason:=a.publicOrigin(r);reason!=""{return reason}
 site:=r.Header.Get("Sec-Fetch-Site")
 if site=="cross-site"{return "cross_site"}
 safe:=r.Method=="GET"||r.Method=="HEAD"||r.Method=="OPTIONS"
 expected:=a.expectedOrigin(r)
 if raw:=r.Header.Get("Origin");raw!=""{
  if raw=="null"{return "origin_null"}
  if expected==""||normalizedOrigin(raw,false)!=expected{return "origin_mismatch"}
  return ""
 }
 if safe{return ""}
 if site=="same-site"{return "cross_origin_same_site"}
 if raw:=r.Header.Get("Referer");raw!=""{
  if expected!=""&&normalizedOrigin(raw,true)==expected{return ""}
  return "referer_mismatch"
 }
 // Modern browsers may omit Origin/Referer on same-origin requests.
 // Never accept unspecified or cross-origin fetch metadata for mutations.
 if site=="same-origin"&&expected!=""&&normalizedOrigin(strings.SplitN(expected,"://",2)[0]+"://"+r.Host,false)==expected{return ""}
 return "origin_missing"
}
// Only an ordinary top-level GET may reach the public entry pages.
func isDocumentEntry(r *http.Request)bool{
 return r.Method=="GET"&&len(r.Header.Values("Origin"))==0&&r.Header.Get("Sec-Fetch-Mode")=="navigate"&&r.Header.Get("Sec-Fetch-Dest")=="document"
}
func(a *App) sameOrigin(r *http.Request)bool{return a.originFailure(r)==""}
func(a *App) authDiagnostic(kind,reason string,status int){
 // A bounded set of fixed categories; avoid filling disk on repeated bad cookies.
 if !a.allowDiagnostic(kind+":"+reason,30*time.Second){return}
 log.Printf("HomeHub auth: %s reason=%s status=%d",kind,reason,status)
 a.event(kind,"",status,0,reason)
}
//go:embed login.html
var loginHTML string
var loginTemplate = template.Must(template.New("login").Parse(loginHTML))

type loginView struct{
 Title,Message string
 Logo,OTP,Native,Secure,InvalidOrigin,Continue bool
}

func(a *App) loginPage(w http.ResponseWriter,r *http.Request,status int,message string){
 native:=nativeRequestOrigin(r)!=""
 site:=a.site()
 renderLogin(w,status,loginView{
  Title:site.Title,Message:message,Logo:!native&&len(site.Logo)>0,OTP:len(a.totpSecret)>0,Native:native,
  Secure:native||r.TLS!=nil||a.requestUsesSecureCookies(r),InvalidOrigin:!native&&a.origin!=""&&normalizedOrigin(a.origin,false)=="",
 })
}
func renderLogin(w http.ResponseWriter,status int,view loginView){
 w.Header().Set("Content-Type","text/html; charset=utf-8")
 w.Header().Set("Content-Security-Policy","default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
 w.Header().Set("Referrer-Policy","same-origin")
 w.Header().Set("X-Frame-Options","DENY")
 if view.Continue{
  // Discard the original query and prevent the referring window from controlling this one.
  w.Header().Set("Referrer-Policy","no-referrer")
  w.Header().Set("Cross-Origin-Opener-Policy","same-origin")
 }
 w.WriteHeader(status)
 if err:=loginTemplate.Execute(w,view);err!=nil{log.Print("HomeHub: login page rendering interrupted")}
}
func(a *App) login(w http.ResponseWriter,r *http.Request){
 if r.Method=="GET"{
  if a.authenticated(r){http.Redirect(w,r,"/",303);return}
  message:=""
  if reason:=a.cookieFailure(r);reason!="cookie_missing"{a.authDiagnostic("cookie_rejected",reason,401);message="登录已过期或会话已失效，请重新登录。"}
  if r.URL.Query().Get("reason")=="session"{message="登录已过期或会话已失效，请重新登录。"}
  a.loginPage(w,r,200,message);return
 }
 if r.Method!="POST"{w.Header().Set("Allow","GET, POST");a.loginPage(w,r,405,"不支持此请求方式。");return}
 if reason:=a.originFailure(r);reason!=""{
  a.authRequestDiagnostic(r,reason)
  w.Header().Set("X-HomeHub-Auth-Reason",reason)
  message:="登录页和提交地址不一致。请在当前地址刷新登录页后重试；如果仍失败，请导出诊断日志。"
  if strings.HasPrefix(reason,"proxy_"){message="反代请求头不一致，请确认转发了当前域名和 HTTPS 协议。"}
  if reason=="origin_null"{message="浏览器未提供有效的登录来源（Origin 为 null）。请直接在浏览器打开 HomeHub，不要在其他网页的嵌入框中登录，并刷新登录页。"}
  if reason=="origin_missing"{message="浏览器未提供可验证的登录来源。请刷新登录页，或使用正常浏览器窗口重新登录。"}
  a.loginPage(w,r,403,message+"（诊断代码："+reason+"）");return
 }
 r.Body=http.MaxBytesReader(w,r.Body,maxLoginFormBytes)
 if r.ParseForm()!=nil{a.loginPage(w,r,400,"登录表单无效或内容过长，请重新输入。");return}
 if r.PostForm.Get("password")==""{a.loginPage(w,r,400,"请输入管理密码。");return}
 a.attempts.Lock();defer a.attempts.Unlock()
 if time.Now().After(a.reset){a.failures=0;a.reset=time.Now().Add(time.Minute)}
 if a.failures>=10{a.event("login_limited","",429,0,"rate_limit");w.Header().Set("Retry-After","60");a.loginPage(w,r,429,"登录失败次数过多，请一分钟后重试。");return}
 // Password-only clients predate the visible admin field. Reject every other explicit identity.
 if users,ok:=r.PostForm["username"];ok&&(len(users)!=1||users[0]!="admin"){a.failures++;a.event("login_failed","",401,0,"invalid_credentials");a.loginPage(w,r,401,"用户名或管理密码错误，请重新输入。");return}
 if !a.verifyPassword(r.PostForm.Get("password")){a.failures++;a.event("login_failed","",401,0,"invalid_credentials");a.loginPage(w,r,401,"用户名或管理密码错误，请重新输入。");return}
 if len(a.totpSecret)>0&&!a.consumeTOTP(r.PostForm.Get("otp"),time.Now()){a.failures++;a.event("login_failed","",401,0,"invalid_totp");a.loginPage(w,r,401,"动态验证码错误、已过期或已使用，请核对时间后重试。");return}
 nonce:=make([]byte,24)
 if _,e:=rand.Read(nonce);e!=nil{a.loginPage(w,r,503,"暂时无法创建登录会话，请稍后重试。");return}
 lifetime:=a.sessionLifetime()
 until:=time.Now().Add(lifetime).UTC().Truncate(time.Second)
 sid:=base64.RawURLEncoding.EncodeToString(nonce)
 if e:=a.createSession(sid,until);e!=nil{
  if e==errSessionLimit{a.loginPage(w,r,429,"登录设备过多，请注销其他会话或等待过期。")}else{a.event("session_store_error","",503,0,"write_failed");a.loginPage(w,r,503,"无法保存登录会话，请检查挂载目录权限及可用空间。")}
  return
 }
 a.failures=0
 a.event("login_success","",200,0,"")
 s:=until.Format(time.RFC3339)+"."+sid
 http.SetCookie(w,&http.Cookie{Name:requestSessionCookie(r),Value:s+"."+a.signSession(r,s),Path:"/",HttpOnly:true,Secure:r.TLS!=nil||a.requestUsesSecureCookies(r),SameSite:http.SameSiteStrictMode,MaxAge:int(lifetime/time.Second),Expires:until})
 http.Redirect(w,r,"/",303)
}
