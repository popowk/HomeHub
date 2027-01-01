package main

import (
 "crypto/rand"
 "crypto/hmac"
 "crypto/sha256"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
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
var indexSource string
//go:embed page_switch.css
var pageSwitchCSS string
func withPageSwitch(page string)string{return strings.Replace(page,"/* page-switch */",pageSwitchCSS,1)}
var index = withPageSwitch(assembleUI(indexSource))
var version = "dev"
var idRE = regexp.MustCompile("^[a-z][a-z0-9-]{0,31}$")
const cookieName = "homehub_session"

func (a *App) serviceByID(id string) Service {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.serviceLocked(id)
}

func (a *App) serviceLocked(id string) Service {
	for i := range a.services {
		if a.services[i].ID == id {
			return a.services[i]
		}
	}
	return Service{}
}

func (a *App) serviceSnapshot() []Service {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]Service(nil), a.services...)
}

func requireGet(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		return true
	}
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	return false
}

func (a *App) requirePost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost && a.sameOrigin(r) {
		return true
	}
	http.Error(w, "Forbidden", http.StatusForbidden)
	return false
}

func isJSON(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
}

func (a *App) requireJSONPost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost && a.sameOrigin(r) && isJSON(r) {
		return true
	}
	w.WriteHeader(http.StatusForbidden)
	return false
}

func decodeBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	return decodeSettings(http.MaxBytesReader(w, r.Body, limit), dst)
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

type Service struct {
 ID string `json:"id"`
 Name string `json:"name"`
 URL string `json:"url"`
 Mode string `json:"mode"`
 Group string `json:"group,omitempty"`
 TopNav string `json:"top_nav,omitempty"`
 DisablePrefill bool `json:"disable_prefill,omitempty"`
 PreferLAN bool `json:"prefer_lan,omitempty"`
 TLSPin string `json:"tls_pin,omitempty"`
 TLSPinTarget string `json:"tls_pin_target,omitempty"`
 IKuaiTLSTarget string `json:"ikuai_tls_target,omitempty"`
}
type App struct {
 cards cardCache
 forecast forecastCache
 feeds widgetFeeds
 // All four configuration writers and backup operations take configMu first.
 // Normal readers still use their short-lived domain locks.
 configMu sync.Mutex
 checks bookmarkChecks
 catalogCache catalogCache
 pages pageCache
 logFeed diagnosticFeed
 fillMu sync.Mutex
 ddns ddnsSession
 mu sync.RWMutex
 services []Service
 monitorMu sync.RWMutex
 monitor map[string]monitorEntry
 monitorWake chan struct{}
 monitorGeneration uint64
 runtimeMu sync.RWMutex
 runtimeConfig RuntimeConfig
 localLANHTTP lanHTTPSettings
 runtimeReady bool
 compatibilityMu sync.Mutex
 compatibility map[string]compatibilityEntry
 proxyMu sync.Mutex
 transportOnce sync.Once
 proxyTransport *http.Transport
 privateTrust map[string]*deviceTrust
 proxyStats map[string]ProxyCounter
 notifyMu sync.RWMutex
 notifier *Notifier
 metrics *DeviceMetrics
 appAuthOrigins map[string]string
 disableSharedProxy bool
 file string
 password [32]byte
 storedPassword *PasswordRecord
 standaloneWebPassword bool
 key []byte
 secure bool
 lanHTTPAdaptClients map[netip.Addr]struct{}
 lanHTTPAdaptSubnet netip.Prefix
 deviceTopNav map[string]bool
 deviceWorkspaces map[string]bool
 inlineWorkspace bool
 lanHTTPSubnetConfigInvalid, lanHTTPClientConfigInvalid bool
 lanRelay lanHTTPRelay
 origin string
 authMu sync.Mutex
 sessions map[string]time.Time
 durableSessions bool
 sessionRoot []byte
 sessionBinding string
 browserMu sync.Mutex
 browserWindow time.Time
 browserCount int
 authDiagMu sync.Mutex
 authDiag map[string]time.Time
 sessionStreams map[string]*sessionStream
 totpSecret []byte
 lastTOTPStep int64
 attempts sync.Mutex
 failures int
 reset time.Time
}
func validate(ss []Service) error {
 if len(ss)>maxServices {return errors.New("too many services")}
 seen:=map[string]bool{}
 for _,s:=range ss {
  if !idRE.MatchString(s.ID)||seen[s.ID]||len(s.Name)==0||len(s.Name)>120||len(s.Group)>60 {return errors.New("invalid or duplicate service ID/name")}
  seen[s.ID]=true
  if !validDevicePin(s){return errors.New("设备证书指纹或绑定目标无效")}
  if s.TopNav!=""&&((s.Mode!=adaptiveMode&&s.Mode!="auto")||(s.TopNav!="on"&&s.TopNav!="off")){return errors.New("顶部导航仅支持网页代理或自动模式的开启或关闭选项")}
  u,e:=url.Parse(s.URL)
  if e!=nil||u.User!=nil||u.Fragment!=""||u.RawQuery!=""||(u.Scheme!="http"&&u.Scheme!="https"){return errors.New("use an http/https private IP URL without credentials/query/fragment")}
  ip,e:=netip.ParseAddr(u.Hostname())
  if e!=nil||!ip.IsPrivate()||ip.Zone()!="" {return errors.New("only literal RFC1918 or IPv6 ULA addresses allowed")}
  if s.Mode!="direct"&&s.Mode!="strip"&&s.Mode!="prefix"&&s.Mode!="browser"&&s.Mode!="auto"&&s.Mode!=adaptiveMode {return errors.New("invalid mode")}
  if adaptiveDeviceMode(s.Mode){
   if !validDeviceLandingPath(u)||strings.ContainsAny(s.URL,"?#"){return errors.New("自动或代理模式只支持固定入口路径，例如 /dashboard；不支持查询、编码字符或相对路径")}
  }else if s.Mode!="direct"&&u.Path!=""&&u.Path!="/" {return errors.New("proxy target must use its root path")}
  if len(s.URL)>2048||strings.ContainsAny(s.URL,"\r\n\t\\"){return errors.New("invalid target URL")}
 }
 return nil
}
const serviceRevisionHeader = "X-HomeHub-Services-Revision"
var errStaleServiceRevision = errors.New("服务清单已在其他页面更新，本次未保存。")

func serviceRevision(ss []Service) string {
 // Pins are independently managed and preserved by preservePinsLocked.
 editable:=make([]Service,len(ss))
 for i,v:=range ss{v.TLSPin="";v.TLSPinTarget="";v.IKuaiTLSTarget="";editable[i]=v}
 b,_:=json.Marshal(editable)
 return contentRevision(b)
}
func validServiceRevision(rev string) bool {
 return len(rev)==sha256.Size*2&&strings.Trim(rev,"0123456789abcdef")==""
}
func (a *App) save(ss []Service) error { return a.saveWithRevision(ss,"",nil) }
func (a *App) saveWithRevision(ss []Service,rev string,reuse []int) error {
 a.configMu.Lock();defer a.configMu.Unlock()
 a.mu.Lock();defer a.mu.Unlock()
 if rev!=""&&rev!=serviceRevision(a.services){return errStaleServiceRevision}
 // Resolve unchanged addresses from the exact revision the editor loaded.
 for _,i:=range reuse{
  s:=&ss[i]
  if rev==""||s.URL!=""{return errors.New("沿用设备地址需要匹配的配置版本且不能同时提交新地址")}
  s.URL=a.serviceLocked(s.ID).URL
  if s.URL==""{return errors.New("新设备需要填写地址")}
 }
 if err:=a.preservePinsLocked(ss);err!=nil{return err}
 return a.saveLocked(ss)
}
func (a *App) saveLocked(ss []Service) error {
 if err:=validate(ss);err!=nil{return err}
 b,e:=json.MarshalIndent(ss,"","  ");if e!=nil{return e}
 if old,err:=os.ReadFile(a.file);err==nil{
  if !hmac.Equal(old,b){if err=a.backupCurrent("change",time.Now());err!=nil{return errors.New("configuration backup failed")}}
 }else if !errors.Is(err,os.ErrNotExist){return err}
 if e=writePrivate(a.file,b);e!=nil{return e}
 for _,old:=range a.services{
  keep:=false
  for _,next:=range ss{if old.ID==next.ID&&hmac.Equal(fillBinding(old),fillBinding(next)){keep=true;break}}
  if !keep&&idRE.MatchString(old.ID){_ = os.Remove(a.dataPath("site-icons/"+a.deviceIconKey(old)));if err:=os.Remove(a.fillPath(old.ID));err!=nil&&!os.IsNotExist(err){log.Print("Unable to retire saved device account")}}
 }
 a.useServices(ss);return nil
}
func (a *App) useServices(ss []Service){
 a.services=ss;if a.metrics!=nil{a.metrics.servicesChanged()};a.wakeMonitor()
}
func (a *App) sign(s string) string {
 h:=hmac.New(sha256.New,a.key);h.Write([]byte(s));return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func (a *App) upstreamTransport()*http.Transport{
 a.transportOnce.Do(func(){a.proxyTransport=&http.Transport{Proxy:nil,DialContext:(&net.Dialer{Timeout:10*time.Second,KeepAlive:30*time.Second}).DialContext,ResponseHeaderTimeout:90*time.Second,TLSHandshakeTimeout:10*time.Second,IdleConnTimeout:45*time.Second,MaxIdleConns:32,MaxIdleConnsPerHost:4}})
 return a.proxyTransport
}
// Check existing requirements without changing the proxy security boundary.
func (a *App) adaptiveProxyStatus(r *http.Request) string {
 if a.disableSharedProxy{return "shared_proxy_disabled"}
 if !a.requestUsesSecureCookies(r){
  if a.allowLANHTTPAdapt(r){return "lan_http_ready"}
  if a.lanHTTPAdaptConfigured(){return "lan_http_unavailable"}
  return "secure_cookie_disabled"
 }
 if !strings.HasPrefix(a.expectedOrigin(r),"https://"){return "https_origin_required"}
 return "ready"
}
func (a *App) proxy(w http.ResponseWriter,r *http.Request) {a.proxyDevice(w,r,"",false)}
func (a *App) proxyDevice(w http.ResponseWriter,r *http.Request,tag string,thumbnail bool) {
 if a.disableSharedProxy{http.Error(w,"Shared-origin proxy disabled by administrator",403);return}
 if r.Header.Get("Upgrade")!=""&&r.Header.Get("Origin")!=""&&!a.validWebSocketOrigin(r){a.event("proxy_blocked","",403,0,"websocket_origin");http.Error(w,"Cross-origin upgrade denied",403);return}
 if isProxyWorker(r){http.Error(w,"Service worker not supported through shared-origin proxy",403);return}
 if !a.sameOrigin(r){http.Error(w,"Cross-origin request denied",403);return}
 p:=strings.SplitN(strings.TrimPrefix(r.URL.Path,"/p/"),"/",2)
 if len(p)!=2||!idRE.MatchString(p[0]){http.NotFound(w,r);return}
 s := a.serviceByID(p[0])
 if tag!=""&&!hmac.Equal([]byte(tag),[]byte(a.routeLabel(r,s))){http.Error(w,"Device changed",403);return}
 if s.ID==""||s.Mode=="direct"{http.NotFound(w,r);return}
 if adaptiveDeviceMode(s.Mode){
  if status:=a.adaptiveProxyStatus(r);status!="ready"&&status!="lan_http_ready"{
   w.Header().Set("X-HomeHub-Adapt-Reason",status)
   http.Error(w,"网页代理（试验）默认需要 HTTPS 入口和安全 Cookie；HTTPS 请使用 HOMEHUB_INSECURE_HTTP=0。无公网入口的可信局域网也可明确允许一个内网网段或指定内网客户端，并直接访问；同机局域网反代须核对其专用入口配置。",403);return
  }
  if !validAdaptivePath(r.URL.Path){http.Error(w,"Invalid device path",400);return}
 }
 if s.Mode=="browser"&&!a.requestUsesSecureCookies(r){http.Error(w,"Remote browser requires HTTPS HomeHub configuration",403);return}
 r,release,ok:=a.bindProxySession(r);if !ok{http.Error(w,"Login required",401);return};defer release()
 if tag==""&&a.assistantLaunch(r,s){http.Redirect(w,r,s.URL,http.StatusSeeOther);return}
 target,_:=url.Parse(s.URL)
 // The saved path is only the browser's landing page, never an upstream base path.
 if adaptiveDeviceMode(s.Mode){target.Path="";target.RawPath=""}
 base:="/p/"+s.ID
 if canonical,ok:=a.quickstartCanonicalURL(r,s,base);ok&&tag==""{http.Redirect(w,r,canonical,http.StatusTemporaryRedirect);return}
 // A blanket no-referrer policy makes some native POST forms send Origin:null.
 // Use same-origin only as the default; an explicit upstream policy remains authoritative.
 w.Header().Set("Referrer-Policy","same-origin")
 appAuth:=a.scopedAppAuth(r,s,target,base)
 mount,cookieID:=base,s.ID
 if tag!=""{
  mount,cookieID="",tag
  if assistantService(s){appAuth.header=assistantAuth(r,base)}
 }
 start:=time.Now()
 rp:=&httputil.ReverseProxy{
  Transport:a.transportFor(s),
  FlushInterval:-1,
  Rewrite:func(pr *httputil.ProxyRequest){
   pr.SetURL(target)
   if s.Mode=="strip"||s.Mode=="browser"||adaptiveDeviceMode(s.Mode){pr.Out.URL.Path="/"+p[1]}else{pr.Out.URL.Path=r.URL.Path}
   pr.Out.URL.RawPath=""
   if r.URL.RawPath!=""{if s.Mode=="prefix"{pr.Out.URL.RawPath=r.URL.RawPath}else if strings.HasPrefix(r.URL.RawPath,base+"/"){pr.Out.URL.RawPath=strings.TrimPrefix(r.URL.RawPath,base)}}
   if adaptiveDeviceMode(s.Mode){
    // Let Go negotiate/decompress gzip itself; never rewrite compressed bytes.
    pr.Out.Header.Del("Accept-Encoding")
   }
   pr.Out.Header.Del("Authorization")
   pr.Out.Header.Del("X-HomeHub-Application-Auth")
   if appAuth.header!=""{pr.Out.Header.Set("Authorization",appAuth.header)}
   pr.Out.Header.Del("Cookie")
   for _,c:=range r.Cookies(){if name,ok:=decodeRequestServiceCookie(r,cookieID,c.Name);ok&&!reservedHubCookie(name){c.Name=name;pr.Out.AddCookie(c)}}
   a.adaptUpstreamHeaders(pr.Out.Header,target,base,s.Mode,r)
   // Root workspaces behave like a direct client of the private service.
   // In particular HA rejects forwarded client IPs from unregistered proxies.
   if tag!=""{return}
   pr.SetXForwarded()
   if a.requestUsesSecureCookies(r){pr.Out.Header.Set("X-Forwarded-Proto","https")}
   pr.Out.Header.Set("X-Forwarded-Prefix",base)
  },
  ModifyResponse:func(resp *http.Response)error{
   if tag!=""{
    // Keep module imports on their signed route. Never send the query to another origin.
    resp.Header.Del("Referrer-Policy")
   }else if len(resp.Header.Values("Referrer-Policy"))>0{w.Header().Del("Referrer-Policy")}
   probe:=Probe{};inspectHeaders(&probe,resp.Header,target)
   detail:="frame="+probe.FrameOptions;if probe.CSPFrameAncestors{detail+=";csp_frame_ancestors"};if probe.Redirect!=""{detail+=";redirect="+probe.Redirect};if probe.AuthChallenge{detail+=";auth_challenge"}

   resp.Header.Del("WWW-Authenticate")
   resp.Header.Del("Service-Worker-Allowed")
   allowTransform:=!noTransform(resp.Header)
   if !thumbnail || !cacheDSMThumbnail(w,resp) {
    if allowTransform{resp.Header.Set("Cache-Control","no-store")}else{resp.Header.Set("Cache-Control","no-store, no-transform")}
   }
   loc:=resp.Header.Get("Location")
   if loc!=""{
    u,e:=rewriteLocation(loc,target,resp.Request.URL,mount,s.Mode);if e!=nil{return e}
    if tag!=""{u=queryReference(u,tag);if u==""{return errors.New("ambiguous device redirect")}}
    resp.Header.Set("Location",u)
   }
   cs:=resp.Cookies();resp.Header.Del("Set-Cookie")
   if a.getRuntimeConfig().VerboseProxy{a.proxyLoginTrace(s,r,resp,cs)}
   for _,c:=range cs{if reservedHubCookie(c.Name){continue};c.Name=encodeRequestServiceCookie(r,cookieID,c.Name);c.Domain="";c.Path=proxyCookiePath(mount,s.Mode,c.Path);c.Secure=a.requestUsesSecureCookies(r);c.SameSite=http.SameSiteStrictMode;resp.Header.Add("Set-Cookie",c.String())}
   appAuth.finishPBH(a,r,resp,mount)
   if s.ID=="jellyfin" && r.Method==http.MethodPost && strings.EqualFold("/"+p[1],"/Users/AuthenticateByName") && resp.StatusCode>=400 {
    detail:="client_metadata=not_forwarded"
    if appAuth.header!="" {detail="client_metadata=forwarded"}
    ct:=resp.Header.Get("Content-Type")
    if strings.HasPrefix(ct,"text/plain"){detail+=";reply=plain_error"}else if strings.HasPrefix(ct,"application/problem+json"){detail+=";reply=validation_json"}else{detail+=";reply=other"}
    a.event("device_login_diagnostic",s.ID,resp.StatusCode,0,detail)
   }
   // An upstream must not clear every other application's browser state.
   resp.Header.Del("Clear-Site-Data")
   // The browser gateway is explicitly opted in, but is not an origin boundary.
   // Never remove the upstream frame or content security policy.
   if tag!=""&&allowTransform{
    if e:=adaptQueryResponse(resp,tag,encodeRequestServiceCookie(r,tag,""),target);e!=nil{return e}
   }else if adaptiveDeviceMode(s.Mode)&&allowTransform{
    nav:=a.buildDeviceTopNav(r,s)
    if e:=adaptVerifiedDPanelAsset(resp,s,target,base);e!=nil{return e}
    if e:=adaptDeviceResponseWithWorkspace(resp,target,base,a.workspaceProfile(s),nav);e!=nil{return e}
    if e:=a.adaptVerifiedIKuaiBundle(resp,r,s,base);e!=nil{return e}
    if e:=a.adaptVerifiedWorkspaceAsset(resp,s,base);e!=nil{return e}
    if nav!=nil{if !nav.added{detail+=";top_nav=skipped"}else if nav.guarded{detail+=";top_nav=guarded"}else{detail+=";top_nav=added"}}
   }
   a.recordProxy(s.ID,resp.StatusCode,time.Since(start),false)
   if resp.StatusCode>=400||a.getRuntimeConfig().VerboseProxy {a.event("proxy_response",s.ID,resp.StatusCode,time.Since(start),detail)}
   return nil
  },
  ErrorHandler:func(w http.ResponseWriter,r *http.Request,e error){a.recordProxy(s.ID,502,time.Since(start),true);a.event("proxy_error",s.ID,502,time.Since(start),errorClass(e));log.Printf("proxy %s: %s",s.ID,errorClass(e));http.Error(w,"Upstream unavailable or incompatible",502)},
 }
 rp.ServeHTTP(w,r)
}
func hubHeaders(w http.ResponseWriter,isolated bool){
  w.Header().Set("Content-Type","text/html; charset=utf-8")
  w.Header().Set("Referrer-Policy","same-origin")
  w.Header().Set("Content-Security-Policy","default-src 'self'; img-src 'self' blob:; script-src 'unsafe-inline' 'self'; style-src 'unsafe-inline'; frame-src 'self' http: https:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
  if isolated{w.Header().Set("Content-Security-Policy","default-src 'self'; img-src 'self' blob:; script-src 'self' 'unsafe-inline'; style-src 'unsafe-inline'; frame-src 'none'; worker-src 'none'; frame-ancestors 'none'; object-src 'none'; form-action 'self'; base-uri 'none'")}
}

func (a *App) ServeHTTP(w http.ResponseWriter,r *http.Request){
 w.Header().Set("Cache-Control","no-store")
 w.Header().Set("X-HomeHub-Version",version)
 w.Header().Set("X-Content-Type-Options","nosniff")
 w.Header().Set("Referrer-Policy","no-referrer")
 nw:=workspaceFrom(r)
 if nw==nil {
  if a.queryRequest(w,r){return}
 }else if _,present:=r.URL.Query()["hh"];present{http.NotFound(w,r);return}
 if r.URL.Path=="/"&&r.Method=="GET"&&idRE.MatchString(r.URL.Query().Get("device")){
  r=r.Clone(r.Context());r.URL.Path="/hub"
 }
 if r.URL.Path=="/healthz"{w.Header().Set("Content-Type","text/plain");fmt.Fprintln(w,"ok");return}
 if r.URL.Path=="/login"{a.login(w,r);return}
 if reason:=a.originFailure(r);reason!=""{
  external:=reason=="cross_site"&&isDocumentEntry(r)
  if external&&nw==nil&&r.URL.Path=="/hub"{
   // Never serve a private page on the external request, even with a cookie.
   renderLogin(w,http.StatusOK,loginView{Title:"HomeHub",Continue:true});return
  }
  if !external||r.URL.Path!="/"{
   a.authRequestDiagnostic(r,reason);w.Header().Set("X-HomeHub-Auth-Reason",reason)
   http.Error(w,"HomeHub 请求来源校验失败（"+reason+"）。请在浏览器地址栏直接打开 HomeHub。",403);return
  }
 }
 reason:=a.cookieFailure(r)
 if r.URL.Path=="/"&&r.Method=="GET"{a.navigation(w,r,reason=="");return}
 if r.URL.Path=="/site-wallpaper"{a.wallpaper(w,r);return}
 if r.URL.Path=="/site-logo"{a.siteLogo(w,r);return}
 if strings.HasPrefix(r.URL.Path,"/site-icon/"){a.serveBookmarkIcon(w,r,reason=="");return}
 if reason!=""{
  if reason!="cookie_missing"{a.authDiagnostic("cookie_rejected",reason,401)}
  if r.URL.Path=="/hub"&&r.Method=="GET"{http.Redirect(w,r,"/login",303)}else{http.Error(w,"登录已失效，请重新登录。",401)}
  return
 }
 if nw==nil{
 if strings.HasPrefix(r.URL.Path,"/ddns/"){a.ddnsPanel(w,r);return}
 if strings.HasPrefix(r.URL.Path,"/p/"){a.proxy(w,r);return}
 if strings.HasPrefix(r.URL.Path,deviceWorkspacePrefix){a.serveDeviceWorkspace(w,r);return}
 if r.URL.Path==pbhManifestBootstrap && a.pbhBootstrapRedirect(w,r){return}
 if a.dsmFileIconRedirect(w,r){return}
 }
 verbose:=a.getRuntimeConfig().VerboseProxy
 if verbose{a.proxyPathDiagnostic(r)}
 w.Header().Set("X-Frame-Options","DENY")
 if strings.HasPrefix(r.URL.Path,"/device-icon/"){a.deviceIcon(w,r);return}
 if strings.HasPrefix(r.URL.Path,"/link-icon/"){a.hubLinks(w,r);return}
 if asset:=hubAssets[r.URL.Path];asset!=nil{asset.serve(w,r);return}
 switch r.URL.Path {
 case "/api/direct-links":a.hubLinks(w,r)
 case "/api/quick-sites":a.quickSites(w,r)
 case "/api/layout":a.layoutAPI(w,r)
 case "/api/subscriptions":a.subscriptions(w,r)
 case "/api/trends":a.trends(w,r)
 case "/api/network":a.networkInfo(w,r)
 case "/api/weather":a.weather(w,r)
 case "/api/weather/cities":a.citySearch(w,r)
 case "/api/site-settings":a.siteSettingsAPI(w,r)
 case "/api/history/settings":a.backupSettingsAPI(w,r)
 case "/api/history":a.historyAPI(w,r)
 case "/api/bookmark-note":a.bookmarkNote(w,r)
 case "/api/cards":a.cardSettings(w,r)
 case "/api/card-values":a.cardValues(w,r)
 case "/api/bookmarks/checks":a.checksAPI(w,r)
 case "/api/bookmarks/order":a.orderBookmarks(w,r)
 case "/api/bookmarks","/api/bookmarks/changes":a.editBookmarks(w,r)
 case "/api/bookmarks/title":a.bookmarkTitle(w,r)
 case "/api/device-login":a.deviceLoginSettings(w,r)
 case "/device-fill":
  if nw!=nil{http.NotFound(w,r);return};a.deviceFill(w,r)
 case nativeWorkspacePath:
  if nw==nil{http.NotFound(w,r);return};nw.serve(w,r)
 case "/hub":
  if !requireGet(w,r){return}
  a.serveHubPage(w,r,nw!=nil)
 case deviceTopNavJSPath:a.serveDeviceTopNavJS(w,r)
 case deviceTopNavCSSPath:
  if !a.deviceTopNavStyleAvailable(r){http.NotFound(w,r);return}
  if r.Method!="GET"&&r.Method!="HEAD"{w.Header().Set("Allow","GET, HEAD");http.Error(w,"Method not allowed",405);return}
  w.Header().Set("Content-Type","text/css; charset=utf-8")
  if r.Method=="GET"{fmt.Fprint(w,deviceTopNavCSS)}
 case "/api/diagnostics","/api/diagnostics.zip":a.diagnostics(w,r)
 case "/api/diagnostics/browser":a.browserDiagnostics(w,r)
 case "/api/diagnostics/clear":a.clearDiagnostics(w,r)
 case "/api/probe":a.probe(w,r)
 case "/api/status":a.serviceStatus(w,r)
 case "/api/runtime":a.runtimeSettings(w,r)
 case "/api/lan-http":a.appLANHTTPSettings(w,r)
 case "/api/resources":a.resources(w,r)
 case "/api/device-pin":a.devicePinSettings(w,r)
 case "/api/device-metrics":a.deviceMetrics(w,r)
 case "/api/device-metrics/settings":a.deviceMetricsSettings(w,r)
 case "/api/notify":a.notifySettings(w,r)
 case "/api/notify/test":a.testNotification(w,r)
 case "/api/config/export":a.exportConfig(w,r)
 case "/api/config/backups":a.listBackups(w,r)
 case "/api/config/backup":a.readBackup(w,r)
 case "/api/update/request":a.requestUpdate(w,r)
 case "/api/update/check":a.checkRelease(w,r)
 case "/api/update/network":a.updateNetworkSettings(w,r)
 case "/api/security":a.securityStatus(w,r)
 case "/api/security/session":a.saveSessionPolicy(w,r)
 case "/api/security/logout-all":a.logoutAll(w,r)
 case "/api/security/password":a.changePassword(w,r)
 case "/api/config":
  w.Header().Set("Content-Type","application/json")
  if r.Method=="GET"{
   a.mu.RLock()
   w.Header().Set(serviceRevisionHeader,serviceRevision(a.services))
   meta:=map[string]any{"site":a.site().summary(),"services":a.services,"device_routes":a.routeLabelsLocked(r),"ddns_panel":a.ddnsEnabled(r),"ddns_managed":a.ddnsEnabled(r)&&managedDDNS(),"device_prefill":a.fillAvailability(),"version":version,"shared_proxy_disabled":a.disableSharedProxy,"adaptive_proxy_status":a.adaptiveProxyStatus(r),"lan_entry":a.localDeviceEntry(r),"lan_managed":a.appLANManagedByEnv(),"loopback_lan_setup":a.loopbackPortalOrigin(r)!="","device_top_nav":a.deviceTopNavSettingsLocked(r),"device_pin_totp_required":len(a.totpSecret)>0}
   if r.Header.Get("X-HomeHub-View")=="hub"{
    meta["verbose_proxy"]=verbose
    meta["device_status"]=a.statusForServices(a.services)
    meta["metrics_limit"]=metricsLimit()
    meta["device_metrics"]=a.metricsSnapshotLocked()
    links,err:=a.privateLinks(r)
    if err==nil{meta["direct_links"]=links.sections}
    if items,_,e:=a.readCards();e==nil&&len(items)>0{
     if cards:=scopeFor(links,a.services).views(items,false);len(cards)>0{meta["api_cards"]=cards}
    }
   }
   if nw!=nil{
    meta["native_workspace_isolated"]=true;meta["native_workspace"]=nw.optionsLocked()
    meta["ddns_panel"]=false;delete(meta,"device_routes");delete(meta,"device_prefill")
   }
   // Serialize a consistent snapshot, then release the service lock before network I/O.
   data,err:=json.Marshal(meta)
   a.mu.RUnlock()
   if err!=nil{http.Error(w,"配置生成失败",500);return}
   writeHubResponse(w,r,append(data,'\n'));return
  }
  if !a.requirePost(w,r){return}
  var rev string
  if values:=r.Header.Values(serviceRevisionHeader);len(values)>0{
   if len(values)!=1||!validServiceRevision(values[0]){http.Error(w,"服务清单版本无效。",400);return}
   rev=values[0]
  }
  var rows []struct{Service;KeepURL bool `json:"keep_url"`}
  if !decodeBody(w,r,128<<10,&rows)||rows==nil||len(rows)>maxServices{http.Error(w,"设备列表无效",400);return}
  ss:=make([]Service,len(rows));var reuse []int
  for i,row:=range rows{
   ss[i]=row.Service
   if row.KeepURL{reuse=append(reuse,i)}
  }
  if e:=a.saveWithRevision(ss,rev,reuse);e!=nil{
   if errors.Is(e,errStaleServiceRevision){http.Error(w,e.Error(),http.StatusPreconditionFailed);return}
   http.Error(w,e.Error(),400);return
  }
  // A follow-up account save must use this commit's revision, not a fresh read.
  w.Header().Set(serviceRevisionHeader,serviceRevision(ss))
  a.event("config_saved","",200,0,"");fmt.Fprintln(w,"{}")
 case "/logout":
  if !a.requirePost(w,r){return}
  e:=a.revokeSession(r);a.expireCookie(w,r);if e!=nil{http.Error(w,"会话已在当前进程注销，但磁盘保存失败，请检查数据目录。",500);return};a.event("logout","",200,0,"")
  http.Redirect(w,r,"/",303)
 default:http.NotFound(w,r)
 }
}
func httpListenAddr(loopbackOnly bool) string {
 if loopbackOnly { return "127.0.0.1:8080" }
 return ":8080"
}
func main(){
 if len(os.Args)>1&&os.Args[1]=="--isolated-worker"{
  if err:=isolatedWorkerMain(os.Args[2:]);err!=nil{log.Fatal(err)};return
 }
 if len(os.Args)>1&&os.Args[1]==trustDeviceCommand{
  if e:=trustDeviceMain(os.Args[2:]);e!=nil{log.Fatal(e)}
  return
 }
 if len(os.Args)>1&&os.Args[1]==nativeLaneCommand{
  if e:=nativeLaneMain(os.Args[2:]);e!=nil{log.Fatal(e)}
  return
 }
 if len(os.Args)>1&&os.Args[1]=="--version"{fmt.Println(version);return}
 if len(os.Args)>1&&os.Args[1]=="--supports-loopback-http"{fmt.Println("1");return}
 if len(os.Args)>1&&os.Args[1]=="--supports-web-password"{fmt.Println("1");return}
 if len(os.Args)>1&&os.Args[1]=="--supports-persistent-sessions"{fmt.Println("1");return}
 if len(os.Args)>1&&os.Args[1]=="--update-network"{dir:=os.Getenv("HOMEHUB_DATA");if dir==""{dir="/data"};c,e:=readUpdateNetwork(dir);if e!=nil{os.Exit(2)};_ = json.NewEncoder(os.Stdout).Encode(c);return}
 pass:=os.Getenv("HOMEHUB_PASSWORD")
 if pass==""{log.Fatal("HOMEHUB_PASSWORD must not be empty")}
 totp,e:=parseTOTPSecret(os.Getenv("HOMEHUB_TOTP_SECRET"));if e!=nil{log.Fatal("Invalid HOMEHUB_TOTP_SECRET: use at least 16 random bytes encoded as Base32")}
 if len(totp)>0&&os.Getenv("HOMEHUB_INSECURE_HTTP")=="1"{log.Fatal("TOTP requires HTTPS configuration; disable insecure HTTP mode or remove the optional secret")}
 dir:=os.Getenv("HOMEHUB_DATA");if dir==""{dir="/data"}
 if e:=os.MkdirAll(dir,0700);e!=nil{log.Fatal(e)}
 key:=make([]byte,32);if _,e:=rand.Read(key);e!=nil{log.Fatal(e)}
 a:=&App{monitorWake:make(chan struct{},1),disableSharedProxy:os.Getenv("HOMEHUB_DISABLE_SHARED_PROXY")=="1",totpSecret:totp,file:filepath.Join(dir,"services.json"),password:sha256.Sum256([]byte(pass)),key:key,secure:os.Getenv("HOMEHUB_INSECURE_HTTP")!="1",origin:strings.TrimSuffix(os.Getenv("HOMEHUB_ORIGIN"),"/")}
 a.appAuthOrigins=deviceAuthOrigins(os.Getenv("HOMEHUB_DEVICE_AUTH_ORIGINS"))
 a.standaloneWebPassword=standalonePasswordEnabled(os.Getenv("HOMEHUB_STANDALONE"),os.Getenv("HOMEHUB_LOOPBACK_HTTP"))
 a.lanRelay=configureLANHTTPRelay(os.Getenv(lanRelayKeyEnv),os.Getenv(lanRelaySubnetEnv),os.Getenv(lanRelayGatewayEnv),a.origin,os.Getenv("HOMEHUB_STANDALONE")=="1",os.Getenv("HOMEHUB_LOOPBACK_HTTP")=="1",!a.secure)
 if a.lanRelay.invalid{log.Print("HomeHub LAN relay disabled: invalid dedicated local ingress configuration")}
 if nav,ok:=parseDeviceTopNav(os.Getenv(deviceTopNavEnv));ok{a.deviceTopNav=nav}else{log.Print("HomeHub top navigation disabled: invalid device list")}
 if ids,ok:=parseDeviceTopNav(os.Getenv("HOMEHUB_DEVICE_WORKSPACES"));ok{a.deviceWorkspaces=ids}else{log.Print("HomeHub device workspaces disabled: invalid device list")}
 a.inlineWorkspace=os.Getenv("HOMEHUB_INLINE_WORKSPACE")=="1"
 clients,clientErr:=parseLANHTTPClients(os.Getenv(lanHTTPClientEnv))
 if clientErr!=nil{a.lanHTTPClientConfigInvalid=true;log.Print("HomeHub LAN HTTP client list disabled: invalid client list")}else{a.lanHTTPAdaptClients=clients}
 subnet,subnetErr:=parseLANHTTPSubnet(os.Getenv(lanHTTPSubnetEnv))
 if subnetErr!=nil{a.lanHTTPSubnetConfigInvalid=true;log.Print("HomeHub LAN HTTP subnet disabled: invalid subnet")}else{a.lanHTTPAdaptSubnet=subnet}
 if a.origin!=""&&normalizedOrigin(a.origin,false)==""{log.Print("HOMEHUB_ORIGIN 格式无效，应为 http(s)://主机[:端口]；登录将拒绝错误来源");a.event("auth_config_warning","",0,0,"invalid_origin")}
 if a.origin!=""&&normalizedOrigin(a.origin,false)!=""&&strings.HasPrefix(normalizedOrigin(a.origin,false),"http://")&&a.secure{log.Print("HOMEHUB_ORIGIN 为 HTTP，但安全 Cookie 已启用；请检查 HTTPS 反代或局域网 HTTP 配置");a.event("auth_config_warning","",0,0,"http_secure_cookie_mismatch")}
 if e:=a.loadPassword();e!=nil{log.Fatal("Unable to load stored password; repair credentials file from the host")}
 if e:=a.initSessionState();e!=nil{log.Fatal("Unable to initialize persistent sessions; check /data permissions and session-state.json")}
 if err:=a.recoverRestore();err!=nil{log.Fatal("Unfinished configuration restore could not be rolled back. Preserve the data directory and check permissions.")}
 b,e:=os.ReadFile(a.file)
 if errors.Is(e,os.ErrNotExist){if e=a.save([]Service{{ID: "ikuai", Name: "iKuai", URL: "http://192.168.2.1", Mode: "direct"},{ID: "openwrt", Name: "OpenWrt", URL: "http://192.168.2.2", Mode: "direct"},{ID: "nas", Name: "群晖 NAS", URL: "http://192.168.2.5:5000", Mode: "direct"}});e!=nil{log.Fatal(e)}}else if e!=nil{log.Fatal(e)}else{if e=json.Unmarshal(b,&a.services);e!=nil{log.Fatal(e)};if e=validate(a.services);e!=nil{log.Fatal(e)}}
 a.loadDeviceTrust()
 srv:=&http.Server{Addr:httpListenAddr(os.Getenv("HOMEHUB_LOOPBACK_HTTP")=="1"),Handler:a,ReadHeaderTimeout:10*time.Second,IdleTimeout:90*time.Second,MaxHeaderBytes:1<<20}
 a.event("app_started","",200,0,"")
 if err:=a.loadRuntime();err!=nil{log.Printf("runtime settings invalid; using defaults");a.event("runtime_config_error","",0,0,"invalid_config")}
 if err:=a.loadAppLAN();err!=nil{log.Print("HomeHub LAN HTTP settings ignored: invalid saved configuration")}
 if os.Getenv("HOMEHUB_BUILTIN_ENTRY")=="1"{
  entry,err:=a.builtinEntry();if err!=nil{log.Fatal(err)}
  go func(){log.Printf("HomeHub entry listening on %s",entry.Addr);log.Fatal(entry.ListenAndServe())}()
 }
 a.notifier=newNotifier(a)
 a.metrics=newDeviceMetrics(a)
 go a.diagnosticRetentionLoop()
 go a.historyLoop()
 go a.checksLoop()
 go a.monitorLoop()
 go a.startNativeHTTPS()
 log.Printf("HomeHub %s listening on %s",version,srv.Addr)
 log.Fatal(srv.ListenAndServe())
}
