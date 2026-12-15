package main

import (
 "crypto/rand"
 "crypto/hmac"
 "crypto/sha256"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "log"
 "net"
 "net/http"
 "net/http/httputil"
 "net/netip"
 "net/url"
 "os"
 "path/filepath"
 "regexp"
 "strings"
 "sync"
 "time"
 _ "embed"
)

//go:embed index.html
var index []byte
var version = "dev"
var idRE = regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")
const cookieName = "homehub_session"

type Service struct {
 ID string `json:"id"`
 Name string `json:"name"`
 URL string `json:"url"`
 Mode string `json:"mode"`
 Group string `json:"group,omitempty"`
}
type App struct {
 mu sync.RWMutex
 services []Service
 monitorMu sync.RWMutex
 monitor map[string]monitorEntry
 runtimeMu sync.RWMutex
 runtimeConfig RuntimeConfig
 runtimeReady bool
 compatibilityMu sync.Mutex
 compatibility map[string]compatibilityEntry
 proxyMu sync.Mutex
 transportOnce sync.Once
 proxyTransport *http.Transport
 privateTrust map[string]*deviceTrust
 proxyStats map[string]ProxyCounter
 notifier *Notifier
 metrics *DeviceMetrics
 disableSharedProxy bool
 file string
 password [32]byte
 storedPassword *PasswordRecord
 key []byte
 secure bool
 origin string
 authMu sync.Mutex
 sessions map[string]time.Time
 sessionStreams map[string]*sessionStream
 totpSecret []byte
 lastTOTPStep int64
 attempts sync.Mutex
 failures int
 reset time.Time
}
func validate(ss []Service) error {
 if len(ss)>64 {return errors.New("too many services")}
 seen:=map[string]bool{}
 for _,s:=range ss {
  if !idRE.MatchString(s.ID)||seen[s.ID]||len(s.Name)==0||len(s.Name)>120||len(s.Group)>60 {return errors.New("invalid or duplicate service ID/name")}
  seen[s.ID]=true
  u,e:=url.Parse(s.URL)
  if e!=nil||u.User!=nil||u.Fragment!=""||u.RawQuery!=""||(u.Scheme!="http"&&u.Scheme!="https"){return errors.New("use an http/https private IP URL without credentials/query/fragment")}
  ip,e:=netip.ParseAddr(u.Hostname())
  if e!=nil||!ip.IsPrivate()||ip.Zone()!="" {return errors.New("only literal RFC1918 or IPv6 ULA addresses allowed")}
  if s.Mode!="direct"&&s.Mode!="strip"&&s.Mode!="prefix"&&s.Mode!="browser"&&s.Mode!="auto" {return errors.New("invalid mode")}
  if s.Mode!="direct"&&u.Path!=""&&u.Path!="/" {return errors.New("proxy target must use its root path")}
  if len(s.URL)>2048||strings.ContainsAny(s.URL,"\r\n\t\\"){return errors.New("invalid target URL")}
 }
 return nil
}
func (a *App) save(ss []Service) error {
 if err:=validate(ss);err!=nil{return err}
 b,e:=json.MarshalIndent(ss,"","  ");if e!=nil{return e}
 a.mu.Lock();defer a.mu.Unlock()
 f,e:=os.CreateTemp(filepath.Dir(a.file),".config-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if _,e=f.Write(b);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e};if e=f.Close();e!=nil{return e}
 if old,err:=os.ReadFile(a.file);err==nil{
  if !hmac.Equal(old,b){if err=a.backupConfig(old);err!=nil{return fmt.Errorf("configuration backup failed: %w",err)}}
 }else if !errors.Is(err,os.ErrNotExist){return err}
 if e=os.Rename(f.Name(),a.file);e!=nil{return e}
 a.services=ss;return nil
}
func (a *App) sign(s string) string {
 h:=hmac.New(sha256.New,a.key);h.Write([]byte(s));return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func (a *App) authenticated(r *http.Request) bool {
 c,e:=r.Cookie(cookieName);if e!=nil{return false}
 p:=strings.Split(c.Value,".");if len(p)!=3{return false}
 t,e:=time.Parse(time.RFC3339,p[0]);if e!=nil||time.Now().After(t){return false}
 if !hmac.Equal([]byte(a.sign(p[0]+"."+p[1])),[]byte(p[2])){return false}
 a.authMu.Lock();defer a.authMu.Unlock()
 expiry,ok:=a.sessions[p[1]];return ok&&expiry.After(time.Now())&&expiry.Equal(t)
}
func (a *App) sameOrigin(r *http.Request) bool {
 if r.Method=="GET"||r.Method=="HEAD"||r.Method=="OPTIONS" {return r.Header.Get("Sec-Fetch-Site")!="cross-site"}
 o:=r.Header.Get("Origin")
 if o=="" {return false}
 expected:=a.origin
 if expected=="" {scheme:="http";if a.secure{scheme="https"};expected=scheme+"://"+r.Host}
 return o==expected
}
func (a *App) login(w http.ResponseWriter,r *http.Request) {
 if r.Method=="GET" {
  w.Header().Set("Content-Type","text/html; charset=utf-8")
  w.Header().Set("Content-Security-Policy","default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'")
  w.Header().Set("X-Frame-Options","DENY")
  otpField:="";if len(a.totpSecret)>0{otpField="<label>动态验证码</label><input name=otp inputmode=numeric pattern=\"[0-9]{6}\" maxlength=6 required autocomplete=one-time-code>"}
  io.WriteString(w,"<!doctype html><meta charset=utf-8><meta name=viewport content='width=device-width,initial-scale=1'><title>HomeHub 登录</title><style>body{font:16px system-ui;background:#101827;color:#fff;display:grid;place-items:center;height:90vh}form{display:grid;gap:16px;padding:32px;background:#202c40;border-radius:16px}input,button{padding:12px;border-radius:8px;font:inherit}</style><form method=post action=/login><h1>HomeHub</h1><label>管理密码</label><input type=password name=password required autofocus autocomplete=current-password>"+otpField+"<button>登录</button></form>")
  return
 }
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 r.Body=http.MaxBytesReader(w,r.Body,8192);if r.ParseForm()!=nil{http.Error(w,"Bad request",400);return}
 a.attempts.Lock()
 if time.Now().After(a.reset){a.failures=0;a.reset=time.Now().Add(time.Minute)}
 if a.failures>=10 {a.attempts.Unlock();a.event("login_limited","",429,0,"rate_limit");http.Error(w,"Too many attempts; retry in one minute",429);return}
 if !a.verifyPassword(r.PostForm.Get("password")) {a.failures++;a.attempts.Unlock();a.event("login_failed","",401,0,"invalid_credentials");http.Error(w,"Wrong credentials",401);return}
 if len(a.totpSecret)>0&&!a.consumeTOTP(r.PostForm.Get("otp"),time.Now()) {a.failures++;a.attempts.Unlock();a.event("login_failed","",401,0,"invalid_totp");http.Error(w,"Wrong credentials",401);return}
 a.failures=0;defer a.attempts.Unlock()
 a.event("login_success","",200,0,"")
 nonce:=make([]byte,24);if _,e:=rand.Read(nonce);e!=nil{http.Error(w,"Unavailable",503);return}
 until:=time.Now().Add(12*time.Hour).UTC().Truncate(time.Second)
 expiry:=until.Format(time.RFC3339)
 sid:=base64.RawURLEncoding.EncodeToString(nonce)
 if !a.addSession(sid,until){http.Error(w,"Too many active sessions; log out other sessions",429);return}
 s:=expiry+"."+sid
 http.SetCookie(w,&http.Cookie{Name:cookieName,Value:s+"."+a.sign(s),Path:"/",HttpOnly:true,Secure:a.secure,SameSite:http.SameSiteStrictMode,MaxAge:43200})
 http.Redirect(w,r,"/",303)
}
func (a *App) upstreamTransport()*http.Transport{
 a.transportOnce.Do(func(){a.proxyTransport=&http.Transport{Proxy:nil,DialContext:(&net.Dialer{Timeout:10*time.Second,KeepAlive:30*time.Second}).DialContext,ResponseHeaderTimeout:90*time.Second,TLSHandshakeTimeout:10*time.Second,IdleConnTimeout:45*time.Second,MaxIdleConns:32,MaxIdleConnsPerHost:4}})
 return a.proxyTransport
}
func (a *App) proxy(w http.ResponseWriter,r *http.Request) {
 if a.disableSharedProxy{http.Error(w,"Shared-origin proxy disabled by administrator",403);return}
 if r.Header.Get("Upgrade")!=""&&r.Header.Get("Origin")!=""&&!a.validWebSocketOrigin(r){a.event("proxy_blocked","",403,0,"websocket_origin");http.Error(w,"Cross-origin upgrade denied",403);return}
 if isProxyWorker(r){http.Error(w,"Service worker not supported through shared-origin proxy",403);return}
 if !a.sameOrigin(r){http.Error(w,"Cross-origin request denied",403);return}
 p:=strings.SplitN(strings.TrimPrefix(r.URL.Path,"/p/"),"/",2)
 if len(p)!=2||!idRE.MatchString(p[0]){http.NotFound(w,r);return}
 a.mu.RLock();var s Service;for _,v:=range a.services{if v.ID==p[0]{s=v;break}};a.mu.RUnlock()
 if s.ID==""||s.Mode=="direct"{http.NotFound(w,r);return}
 if s.Mode=="browser"&&!a.secure{http.Error(w,"Remote browser requires HTTPS HomeHub configuration",403);return}
 r,release,ok:=a.bindProxySession(r);if !ok{http.Error(w,"Login required",401);return};defer release()
 target,_:=url.Parse(s.URL)
 base:="/p/"+s.ID
 start:=time.Now()
 rp:=&httputil.ReverseProxy{
  Transport:a.transportFor(s),
  FlushInterval:-1,
  Rewrite:func(pr *httputil.ProxyRequest){
   pr.SetURL(target)
   if s.Mode=="strip"||s.Mode=="browser"||s.Mode=="auto"{pr.Out.URL.Path="/"+p[1]}else{pr.Out.URL.Path=r.URL.Path}
   pr.Out.URL.RawPath=""
   if r.URL.RawPath!=""{if s.Mode=="prefix"{pr.Out.URL.RawPath=r.URL.RawPath}else if strings.HasPrefix(r.URL.RawPath,base+"/"){pr.Out.URL.RawPath=strings.TrimPrefix(r.URL.RawPath,base)}}
   pr.Out.Header.Del("Authorization")
   pr.Out.Header.Del("Cookie")
   for _,c:=range r.Cookies(){if name,ok:=decodeServiceCookie(s.ID,c.Name);ok&&name!=cookieName{c.Name=name;pr.Out.AddCookie(c)}}
   adaptUpstreamHeaders(pr.Out.Header,target,base,s.Mode,r)
   pr.SetXForwarded()
   if a.secure{pr.Out.Header.Set("X-Forwarded-Proto","https")}
   pr.Out.Header.Set("X-Forwarded-Prefix",base)
  },
  ModifyResponse:func(resp *http.Response)error{
   probe:=Probe{};inspectHeaders(&probe,resp.Header,target)
   detail:="frame="+probe.FrameOptions;if probe.CSPFrameAncestors{detail+=";csp_frame_ancestors"};if probe.Redirect!=""{detail+=";redirect="+probe.Redirect};if probe.AuthChallenge{detail+=";auth_challenge"}

   resp.Header.Del("WWW-Authenticate")
   resp.Header.Del("Service-Worker-Allowed")
   resp.Header.Set("Cache-Control","no-store")
   loc:=resp.Header.Get("Location")
   if loc!=""{
    u,e:=rewriteLocation(loc,target,resp.Request.URL,base,s.Mode);if e!=nil{return e}
    resp.Header.Set("Location",u)
   }
   cs:=resp.Cookies();resp.Header.Del("Set-Cookie")
   for _,c:=range cs{if c.Name==cookieName{continue};c.Name=encodeServiceCookie(s.ID,c.Name);c.Domain="";c.Path=proxyCookiePath(base,s.Mode,c.Path);c.Secure=a.secure;c.SameSite=http.SameSiteStrictMode;resp.Header.Add("Set-Cookie",c.String())}
   // An upstream must not clear every other application's browser state.
   resp.Header.Del("Clear-Site-Data")
   // The browser gateway is explicitly opted in, but is not an origin boundary.
   // Never remove the upstream frame or content security policy.
   a.recordProxy(s.ID,resp.StatusCode,time.Since(start),false)
   if resp.StatusCode>=400||a.getRuntimeConfig().VerboseProxy {a.event("proxy_response",s.ID,resp.StatusCode,time.Since(start),detail)}
   return nil
  },
  ErrorHandler:func(w http.ResponseWriter,r *http.Request,e error){a.recordProxy(s.ID,502,time.Since(start),true);a.event("proxy_error",s.ID,502,time.Since(start),errorClass(e));log.Printf("proxy %s: %s",s.ID,errorClass(e));http.Error(w,"Upstream unavailable or incompatible",502)},
 }
 rp.ServeHTTP(w,r)
}
func (a *App) ServeHTTP(w http.ResponseWriter,r *http.Request){
 w.Header().Set("Cache-Control","no-store")
 w.Header().Set("X-Content-Type-Options","nosniff")
 w.Header().Set("Referrer-Policy","no-referrer")
 if r.URL.Path=="/healthz"{w.Header().Set("Content-Type","text/plain");fmt.Fprintln(w,"ok");return}
 if r.URL.Path=="/login"{a.login(w,r);return}
 if !a.sameOrigin(r){http.Error(w,"Cross-origin request denied",403);return}
 if !a.authenticated(r){if r.URL.Path=="/"&&r.Method=="GET"{http.Redirect(w,r,"/login",303)}else{http.Error(w,"Login required",401)};return}
 if strings.HasPrefix(r.URL.Path,"/p/"){a.proxy(w,r);return}
 w.Header().Set("X-Frame-Options","DENY")
 switch r.URL.Path {
 case "/":
  if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
  w.Header().Set("Content-Type","text/html; charset=utf-8")
  w.Header().Set("Content-Security-Policy","default-src 'self'; script-src 'unsafe-inline' 'self'; style-src 'unsafe-inline'; frame-src 'self' http: https:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
  w.Write(index)
 case "/api/diagnostics","/api/diagnostics.zip":a.diagnostics(w,r)
 case "/api/probe":a.probe(w,r)
 case "/api/status":a.serviceStatus(w,r)
 case "/api/runtime":a.runtimeSettings(w,r)
 case "/api/resources":a.resources(w,r)
 case "/api/device-metrics":a.deviceMetrics(w,r)
 case "/api/device-metrics/settings":a.deviceMetricsSettings(w,r)
 case "/api/notify/test":a.testNotification(w,r)
 case "/api/config/export":a.exportConfig(w,r)
 case "/api/config/backups":a.listBackups(w,r)
 case "/api/config/backup":a.readBackup(w,r)
 case "/api/update/request":a.requestUpdate(w,r)
 case "/api/update/check":a.checkRelease(w,r)
 case "/api/update/network":a.updateNetworkSettings(w,r)
 case "/api/security":a.securityStatus(w,r)
 case "/api/security/logout-all":a.logoutAll(w,r)
 case "/api/security/password":a.changePassword(w,r)
 case "/api/config":
  w.Header().Set("Content-Type","application/json")
  if r.Method=="GET"{a.mu.RLock();defer a.mu.RUnlock();json.NewEncoder(w).Encode(map[string]any{"services":a.services,"version":version,"shared_proxy_disabled":a.disableSharedProxy});return}
  if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
  r.Body=http.MaxBytesReader(w,r.Body,128<<10);var ss []Service
  d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
  if d.Decode(&ss)!=nil||ss==nil{http.Error(w,"Invalid JSON",400);return}
 var trailing any;if d.Decode(&trailing)!=io.EOF{http.Error(w,"Unexpected trailing JSON",400);return}
  if e:=a.save(ss);e!=nil{http.Error(w,e.Error(),400);return}
  a.event("config_saved","",200,0,"");fmt.Fprintln(w,"{}")
 case "/logout":
  if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
  a.revokeSession(r);a.expireCookie(w);a.event("logout","",200,0,"")
  http.Redirect(w,r,"/login",303)
 default:http.NotFound(w,r)
 }
}
func main(){
 if len(os.Args)>1&&os.Args[1]=="--version"{fmt.Println(version);return}
 if len(os.Args)>1&&os.Args[1]=="--supports-web-password"{fmt.Println("1");return}
 if len(os.Args)>1&&os.Args[1]=="--update-network"{dir:=os.Getenv("HOMEHUB_DATA");if dir==""{dir="/data"};c,e:=readUpdateNetwork(dir);if e!=nil{os.Exit(2)};_ = json.NewEncoder(os.Stdout).Encode(c);return}
 pass:=os.Getenv("HOMEHUB_PASSWORD")
 if pass==""{log.Fatal("HOMEHUB_PASSWORD must not be empty")}
 totp,e:=parseTOTPSecret(os.Getenv("HOMEHUB_TOTP_SECRET"));if e!=nil{log.Fatal("Invalid HOMEHUB_TOTP_SECRET: use at least 16 random bytes encoded as Base32")}
 if len(totp)>0&&os.Getenv("HOMEHUB_INSECURE_HTTP")=="1"{log.Fatal("TOTP requires HTTPS configuration; disable insecure HTTP mode or remove the optional secret")}
 dir:=os.Getenv("HOMEHUB_DATA");if dir==""{dir="/data"}
 if e:=os.MkdirAll(dir,0700);e!=nil{log.Fatal(e)}
 key:=make([]byte,32);if _,e:=rand.Read(key);e!=nil{log.Fatal(e)}
 a:=&App{disableSharedProxy:os.Getenv("HOMEHUB_DISABLE_SHARED_PROXY")=="1",totpSecret:totp,file:filepath.Join(dir,"services.json"),password:sha256.Sum256([]byte(pass)),key:key,secure:os.Getenv("HOMEHUB_INSECURE_HTTP")!="1",origin:strings.TrimSuffix(os.Getenv("HOMEHUB_ORIGIN"),"/")}
 if e:=a.loadPassword();e!=nil{log.Fatal("Unable to load stored password; repair credentials file from the host")}
 b,e:=os.ReadFile(a.file)
 if errors.Is(e,os.ErrNotExist){if e=a.save([]Service{{"ikuai","iKuai","http://192.168.2.1","direct",""},{"openwrt","OpenWrt","http://192.168.2.2","direct",""},{"nas","群晖 NAS","http://192.168.2.5:5000","direct",""}});e!=nil{log.Fatal(e)}}else if e!=nil{log.Fatal(e)}else{if e=json.Unmarshal(b,&a.services);e!=nil{log.Fatal(e)};if e=validate(a.services);e!=nil{log.Fatal(e)}}
 a.loadDeviceTrust()
 srv:=&http.Server{Addr:":8080",Handler:a,ReadHeaderTimeout:10*time.Second,IdleTimeout:90*time.Second,MaxHeaderBytes:1<<20}
 a.event("app_started","",200,0,"")
 if err:=a.loadRuntime();err!=nil{log.Printf("runtime settings invalid; using defaults");a.event("runtime_config_error","",0,0,"invalid_config")}
 a.notifier=newNotifier(a)
 a.metrics=newDeviceMetrics(a)
 go a.monitorLoop()
 log.Printf("HomeHub %s listening on :8080",version)
 log.Fatal(srv.ListenAndServe())
}
