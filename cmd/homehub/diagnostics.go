package main

import (
 "archive/zip"
 "bytes"
 "context"
 "crypto/tls"
 "crypto/x509"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net"
 "net/http"
 "net/http/httptrace"
 "net/url"
 "os"
 "path/filepath"
 "runtime"
 "strconv"
 "strings"
 "sync"
 "sync/atomic"
 "syscall"
 "time"
)

const diagLimit = 256 << 10
var diagMu sync.Mutex
var startedAt = time.Now().UTC()
type Event struct {
 Time string `json:"time"`
 Kind string `json:"kind"`
 Service string `json:"service,omitempty"`
 Status int `json:"status,omitempty"`
 Duration int64 `json:"duration_ms,omitempty"`
 Detail string `json:"detail,omitempty"`
}
func (a *App) event(kind,id string,status int,duration time.Duration,detail string) {
 if a.file=="" {return}
 e:=Event{time.Now().UTC().Format(time.RFC3339Nano),kind,id,status,duration.Milliseconds(),detail}
 b,err:=json.Marshal(e);if err!=nil||len(b)+1>diagLimit{return}
 diagMu.Lock();defer diagMu.Unlock()
 path:=filepath.Join(filepath.Dir(a.file),"diagnostics.jsonl")
 if st,err:=os.Stat(path);err==nil&&st.Size()+int64(len(b))+1>diagLimit {
  if err=os.Rename(path,path+".1");err!=nil{return}
 }
 f,err:=os.OpenFile(path,os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600);if err!=nil{return}
 defer f.Close();_,_=f.Write(append(b,'\n'))
}
// Only clear HomeHub's own bounded diagnostic event history. Preserve configuration,
// sessions, update metadata, notification queues, and all device logs.
func (a *App) clearDiagnostics(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"{http.Error(w,"Method not allowed",405);return}
 if !a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 if a.file==""{http.Error(w,"Diagnostics unavailable",503);return}
 diagMu.Lock()
 defer diagMu.Unlock()
 base:=filepath.Join(filepath.Dir(a.file),"diagnostics.jsonl")
 a.logFeed=diagnosticFeed{}
 // Remove the rotated history first; never touch an arbitrary client path.
 for _,p:=range []string{base+".1",base}{
  if err:=os.Remove(p);err!=nil&&!os.IsNotExist(err){
   http.Error(w,"Unable to completely clear diagnostic history",500);return
  }
 }
 w.Header().Set("Content-Type","application/json")
 _=json.NewEncoder(w).Encode(map[string]bool{"cleared":true})
}
func errorClass(e error) string {
 if e==nil{return ""}
 if errors.Is(e,context.DeadlineExceeded){return "timeout"}
 var cert x509.UnknownAuthorityError;var host x509.HostnameError;var invalid x509.CertificateInvalidError;var verify *tls.CertificateVerificationError
 if errors.As(e,&cert)||errors.As(e,&host)||errors.As(e,&invalid)||errors.As(e,&verify){return "tls_certificate"}
 var dns *net.DNSError;if errors.As(e,&dns){return "dns"}
 var ne net.Error;if errors.As(e,&ne)&&ne.Timeout(){return "timeout"}
 // Inspect locally, never export the raw error, which may include a URL or credentials.
 s:=strings.ToLower(e.Error())
 switch{case strings.Contains(s,"connection refused"):return "connection_refused"
 case strings.Contains(s,"no route to host")||strings.Contains(s,"network is unreachable"):return "unreachable"
 case strings.Contains(s,"external redirect denied"):return "external_redirect"
 case strings.Contains(s,"tls")||strings.Contains(s,"certificate"):return "tls"
 case strings.Contains(s,"eof")||strings.Contains(s,"reset by peer"):return "connection_closed"}
 return "upstream_error"
}
type Probe struct {
 Service string `json:"service"`
 Status int `json:"status,omitempty"`
 DurationMS int64 `json:"duration_ms"`
 Timings *probeTimings `json:"timings,omitempty"`
 Error string `json:"error,omitempty"`
 ErrorStage string `json:"error_stage,omitempty"`
 Route *probeRouteResult `json:"route,omitempty"`
 TCPConnect *tcpConnectEvidence `json:"tcp_connect_evidence,omitempty"`
 TCPPath *tcpPathSummary `json:"tcp_path,omitempty"`
 TCPResult string `json:"tcp_result,omitempty"`
 TLSNameShape string `json:"tls_name_shape,omitempty"`
 TLSProblem string `json:"tls_problem,omitempty"`
 FrameOptions string `json:"frame_options"`
 CSPFrameAncestors bool `json:"csp_frame_ancestors"`
 Redirect string `json:"redirect,omitempty"`
 AuthChallenge bool `json:"auth_challenge"`
 Compatibility *CompatibilityReport `json:"compatibility,omitempty"`
}
func inspectHeaders(p *Probe,h http.Header,target *url.URL){
 switch strings.ToUpper(strings.TrimSpace(h.Get("X-Frame-Options"))){case "DENY":p.FrameOptions="deny";case "SAMEORIGIN":p.FrameOptions="sameorigin";case "":p.FrameOptions="absent";default:p.FrameOptions="other"}
 for _,v:=range h.Values("Content-Security-Policy"){if strings.Contains(strings.ToLower(v),"frame-ancestors"){p.CSPFrameAncestors=true}}
 p.AuthChallenge=h.Get("WWW-Authenticate")!=""
 if loc:=h.Get("Location");loc!=""{
  u,e:=url.Parse(loc)
  if e!=nil{p.Redirect="invalid"}else if u.Host=="" {p.Redirect="relative"}else if strings.EqualFold(u.Host,target.Host){p.Redirect="same_host"}else{p.Redirect="other_host"}
 }
}
func (a *App) probe(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 r.Body=http.MaxBytesReader(w,r.Body,4096)
 var req struct{ID string `json:"id"`}
 if json.NewDecoder(r.Body).Decode(&req)!=nil||!idRE.MatchString(req.ID){http.Error(w,"Invalid service",400);return}
 a.mu.RLock();var s Service;for _,v:=range a.services{if v.ID==req.ID{s=v;break}};a.mu.RUnlock()
 if s.ID==""{http.NotFound(w,r);return}
 start:=time.Now();p:=a.probeDevice(r.Context(),s,true)
 detail:=p.Error;if detail==""{detail="frame="+p.FrameOptions;if p.CSPFrameAncestors{detail+=";csp_frame_ancestors"};if p.Redirect!=""{detail+=";redirect="+p.Redirect};if p.AuthChallenge{detail+=";auth_challenge"}}
 if p.ErrorStage!=""{detail+=";stage="+p.ErrorStage}
 if p.TLSProblem!=""{detail+=";certificate="+p.TLSProblem}
 if p.TLSNameShape!=""{detail+=";tls_name_shape="+p.TLSNameShape}
 if p.TCPResult!=""{detail+=";tcp="+p.TCPResult}
 detail+=p.TCPConnect.logDetail()
 if adaptiveDeviceMode(s.Mode){detail+=";adaptive="+a.adaptiveProxyStatus(r)+";lan_http="+a.lanHTTPAdaptDecision(r)}
 if p.ErrorStage=="tcp_connect"{p.Route=probeRoute(r.Context(),s.URL);if p.Route!=nil{detail+=";route="+p.Route.Selection+";source="+p.Route.Source+";relation="+p.Route.TargetRelation}}
 if p.Compatibility!=nil{detail+=";compat="+p.Compatibility.Level;a.rememberCompatibility(s,*p.Compatibility)}
 a.event("probe",s.ID,p.Status,time.Since(start),detail)
 w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(p)
}
// A fresh transport is used per test. Boundaries are transport milestones,
// never inferred from an error message. Callbacks can run on other goroutines.
type probeTrace struct {
 start time.Time
 handshake, connected atomic.Int64
 wrote atomic.Bool
}

func (t *probeTrace) trace() *httptrace.ClientTrace {
 return &httptrace.ClientTrace{
  TLSHandshakeStart: func() { t.handshake.Store(time.Since(t.start).Nanoseconds()+1) },
  GotConn: func(httptrace.GotConnInfo) { t.connected.Store(time.Since(t.start).Nanoseconds()+1) },
  WroteRequest: func(info httptrace.WroteRequestInfo) { if info.Err == nil { t.wrote.Store(true) } },
 }
}

func (t *probeTrace) stage() string {
 switch {
 case t.wrote.Load(): return "http_response"
 case t.connected.Load() != 0: return "http_send"
 case t.handshake.Load() != 0: return "tls_handshake"
 default: return "tcp_connect"
 }
}

// Omit steps that never started. Zero is a real, sub-millisecond interval.
type probeTimings struct {
 TCP int64 `json:"tcp_ms"`
 TLS *int64 `json:"tls_ms,omitempty"`
 HTTP *int64 `json:"http_ms,omitempty"`
}

func (t *probeTrace) timings(elapsed time.Duration) *probeTimings {
 var result probeTimings
 boundary := elapsed
 // Work backwards from the response headers or failure. The stored offset
 // reserves zero for "not reached", including on coarse clocks.
 interval := func(mark int64) *int64 {
  if mark == 0 { return nil }
  at := time.Duration(mark-1)
  if at > boundary { at = boundary }
  ms := (boundary-at).Milliseconds()
  boundary = at
  return &ms
 }
 result.HTTP = interval(t.connected.Load())
 result.TLS = interval(t.handshake.Load())
 result.TCP = boundary.Milliseconds()
 return &result
}

func tlsCertificateProblem(e error)string{
 var host x509.HostnameError
 var ca x509.UnknownAuthorityError
 var invalid x509.CertificateInvalidError
 switch {
 case errors.Is(e,errDevicePinMismatch):return "pin_mismatch"
 case errors.As(e,&host):return "address_mismatch"
 case errors.As(e,&ca):return "untrusted_issuer"
 case errors.As(e,&invalid)&&invalid.Reason==x509.Expired:return "certificate_time"
 default:return "other"
 }
}
// Never serialize certificate names, raw certificate bytes or socket errors.
func tlsNameShape(e error) string {
 var v *tls.CertificateVerificationError
 var h x509.HostnameError
 var leaf *x509.Certificate
 if errors.As(e,&v)&&len(v.UnverifiedCertificates)>0{leaf=v.UnverifiedCertificates[0]}else if errors.As(e,&h){leaf=h.Certificate}
 if leaf==nil{return ""}
 dns,ip:=len(leaf.DNSNames)>0,len(leaf.IPAddresses)>0
 switch{case dns&&ip:return "dns_and_ip_san";case dns:return "dns_san_only";case ip:return "ip_san_only";default:return "no_dns_or_ip_san"}
}

func tcpFailureResult(e error) string {
 switch{
 case errors.Is(e,syscall.ECONNREFUSED):return "refused"
 case errors.Is(e,syscall.ENETUNREACH):return "network_unreachable"
 case errors.Is(e,syscall.EHOSTUNREACH):return "host_unreachable"
 case errors.Is(e,syscall.EACCES)||errors.Is(e,syscall.EPERM):return "local_permission_denied"
 case errors.Is(e,syscall.ETIMEDOUT):return "kernel_timeout"
 case errors.Is(e,context.Canceled):return "canceled"
 default:
  var n net.Error
  if errors.Is(e,context.DeadlineExceeded)||errors.As(e,&n)&&n.Timeout(){return "no_connection_before_deadline"}
  return "other"
 }
}

// The panel serves its login page only to HTML clients. Keep the probe
// identifiable and report the actual status, including genuine 404 responses.
func setProbeHeaders(req *http.Request, s Service) {
 if s.ID=="baota" || strings.EqualFold(s.Name,"BaoTa") || s.Name=="宝塔" || s.Name=="宝塔面板" {
  req.Header.Set("User-Agent","Mozilla/5.0 (compatible; HomeHub-Diagnostic/1.0)")
  req.Header.Set("Accept","text/html,application/xhtml+xml,*/*;q=0.8")
  return
 }
 req.Header.Set("User-Agent","HomeHub-Diagnostic")
}

func runProbeTrusted(parent context.Context,s Service,deep bool,trust *tls.Config) Probe {
 return runProbeObserved(parent,s,deep,trust,nil)
}
func runProbeObserved(parent context.Context,s Service,deep bool,trust *tls.Config,observed *probeSource) Probe {
 // No cookies, auth, credentials or redirect following; only a configured target.
 ctx,cancel:=context.WithTimeout(parent,8*time.Second);defer cancel()
 request,e:=http.NewRequestWithContext(ctx,http.MethodGet,s.URL,nil);if e!=nil{return Probe{Service:s.ID,Error:"invalid_target",FrameOptions:"unknown"}}
 trace:=&probeTrace{}
 request=request.WithContext(httptrace.WithClientTrace(ctx,trace.trace()))
 setProbeHeaders(request,s)
 if observed==nil{observed=&probeSource{}}
 dial:=observed.observe(net.Dialer{Timeout:4*time.Second})
 tr:=&http.Transport{Proxy:nil,TLSClientConfig:trust,DialContext:dial,TLSHandshakeTimeout:4*time.Second,ResponseHeaderTimeout:6*time.Second,DisableKeepAlives:true}
 defer tr.CloseIdleConnections()
 client:=&http.Client{Transport:tr,Timeout:8*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
 trace.start = time.Now()
 resp,e := client.Do(request)
 elapsed := time.Since(trace.start)
 p := Probe{Service:s.ID,DurationMS:elapsed.Milliseconds(),FrameOptions:"unknown"}
 if deep { p.Timings = trace.timings(elapsed) }
 if e != nil {
  p.Error = errorClass(e)
  p.ErrorStage = trace.stage()
  if p.Error == "tls_certificate" {
   p.TLSProblem = tlsCertificateProblem(e)
   p.TLSNameShape = tlsNameShape(e)
  }
  if p.ErrorStage == "tcp_connect" { p.TCPResult = tcpFailureResult(e) }
 } else {
  defer resp.Body.Close()
  p.Status = resp.StatusCode
  inspectHeaders(&p,resp.Header,request.URL)
  if deep {
   // Slow or streaming HTML must not hold a successful response until
   // the request deadline. Keep the original deadline and byte limit.
   timer := time.AfterFunc(750*time.Millisecond, cancel)
   p.Compatibility = analyzeCompatibility(s,p,resp)
   timer.Stop()
  }
 }
 if tcpTimeout(p){
  evidence:=unknownTCPConnectEvidence()
  p.TCPConnect=&evidence
  if sample:=observed.Load();sample!=nil&&sample.connect!=nil{p.TCPConnect=sample.connect}
 }
 return p
}
func (a *App) diagnosticReport() map[string]any{
 a.mu.RLock();ss:=append([]Service(nil),a.services...);a.mu.RUnlock()
 safe:=[]map[string]any{}
 for _,s:=range ss{
  u,e:=url.Parse(s.URL);if e!=nil{continue}
  port:=u.Port();if port==""{if u.Scheme=="https"{port="443"}else{port="80"}}
  family:="ipv4";if strings.Contains(u.Hostname(),":"){family="ipv6"}
  safe=append(safe,map[string]any{"id":s.ID,"mode":s.Mode,"top_nav_requested":a.wantsTopNav(s),"scheme":u.Scheme,"port":port,"address_family":family,"address":"redacted"})
 }
 var m runtime.MemStats;runtime.ReadMemStats(&m)
 interval,e:=strconv.Atoi(os.Getenv("HOMEHUB_UPDATE_INTERVAL"));if e!=nil{interval=1800};if interval<300{interval=300}
 update:=map[string]any{"auto_update":os.Getenv("HOMEHUB_AUTO_UPDATE")==""||os.Getenv("HOMEHUB_AUTO_UPDATE")=="1","interval_seconds":interval,"previous_binary":false}
 if a.file!=""{
  d:=filepath.Join(filepath.Dir(a.file),"update")
  if _,e:=os.Stat(filepath.Join(d,"previous"));e==nil{update["previous_binary"]=true}
  if b,e:=os.ReadFile(filepath.Join(d,"retry-interval"));e==nil&&len(b)<32{if n,e:=strconv.Atoi(strings.TrimSpace(string(b)));e==nil&&n>=60&&n<=interval{update["next_check_interval_seconds"]=n}}
  if b,e:=os.ReadFile(filepath.Join(d,"rejected"));e==nil{tag:=strings.TrimSpace(string(b));if validRelease(tag){update["rejected_version"]=tag}}
  if b,e:=os.ReadFile(filepath.Join(d,"status.json"));e==nil&&len(b)<4096{
   var st struct{State string;Version string;Time string}
   if json.Unmarshal(b,&st)==nil{
    switch st.State{case "checking","verifying","downloading","installing","no_update","download_failed","metadata_failed","updated","rolled_back","starting","disabled","rejected","watchdog_failed","watchdog_rollback":
     update["last_state"]=st.State
     if validRelease(st.Version){update["last_version"]=st.Version}
     if t,e:=time.Parse(time.RFC3339,st.Time);e==nil{update["last_time"]=t.UTC().Format(time.RFC3339)}
    }
   }
  }
 }
 if a.file!=""{
  p:=filepath.Join(filepath.Dir(a.file),"update","startup-health.json")
  if b,e:=os.ReadFile(p);e==nil&&len(b)<1024{
   var h struct{State string;Attempts int;Time string}
   if json.Unmarshal(b,&h)==nil&&h.Attempts>=0&&h.Attempts<=20{
    switch h.State{case "waiting","healthy","timeout","process_exited":update["startup_health"]=map[string]any{"state":h.State,"attempts":h.Attempts}}
   }
  }
 }
 if a.file!=""{
  dir:=a.dataPath("update")
  if _,err:=os.Stat(filepath.Join(dir,"request"));err==nil{
   update["last_state"]="queued"
   delete(update,"last_version")
  }else if update["last_state"]=="downloading"{
   if progress:=downloadPercent(filepath.Join(dir,"partial"));progress>0{update["percent"]=progress}
  }
 }
 update["manual_update_supported"]=a.manualUpdateSupported()
 browserCount:=0;for _,s:=range ss{if s.Mode=="browser"{browserCount++}}
 update["remote_browser_count"]=browserCount
 update["network"]=a.updateNetworkSummary()
 return map[string]any{"authentication":a.authSummary(),"shared_proxy_disabled":a.disableSharedProxy,"device_metrics":a.metricsSnapshot(),"notification":a.notificationSummary(),"runtime_settings":a.getRuntimeConfig(),"monitor_interval_seconds":a.getRuntimeConfig().MonitorSeconds,"resources":a.resourceSnapshot(),"proxy_counters":a.proxySnapshot(),"service_status":a.monitorSnapshot(),"compatibility":a.compatibilitySnapshot(),"private_tls_trust":a.deviceTrustSummary(),"backup_count":a.backupCount(),"schema":1,"generated_at":time.Now().UTC().Format(time.RFC3339),"version":version,"os":runtime.GOOS,"arch":runtime.GOARCH,"go_version":runtime.Version(),"cpu_available":runtime.NumCPU(),"heap_bytes":m.HeapAlloc,"go_memory_bytes":m.Sys,"goroutines":runtime.NumGoroutine(),"uptime_seconds":int64(time.Since(startedAt).Seconds()),"secure_cookie":a.secure,"configured_origin":a.origin!="","services":safe,"update":update,"privacy":"No upstream addresses, names, request paths, bodies, cookies, tokens, passwords, environment dump or raw errors. Service IDs are included; avoid sensitive IDs."}
}
func validRelease(s string)bool{
 if !strings.HasPrefix(s,"v0.1.")||len(s)>20{return false}
 n,e:=strconv.Atoi(strings.TrimPrefix(s,"v0.1."));return e==nil&&n>0
}
func (a *App) diagnostics(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 if r.Header.Get("Sec-Fetch-Site")=="cross-site"{http.Error(w,"Forbidden",403);return}
 report:=a.diagnosticReport();adaptive:=a.adaptiveDiagnostic(r);report["adaptive_proxy"]=adaptive
 if nativeRequestOrigin(r)!=""{adaptive["ingress"]="native_https";report["secure_cookie"]=true;report["configured_origin"]=true;if auth,ok:=report["authentication"].(map[string]any);ok{markNativeAuthSummary(auth,r)}}
 if r.URL.Path=="/api/diagnostics"{
  events,cursor,keep:=a.logPage(r.URL.Query().Get("cursor"))
  w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(map[string]any{"report":report,"events":events,"cursor":cursor,"keep":keep});return
 }
 events:=a.recentEvents()
 var buf bytes.Buffer
 zw:=zip.NewWriter(&buf)
 write:=func(name string,v any)error{f,e:=zw.Create(name);if e!=nil{return e};enc:=json.NewEncoder(f);enc.SetIndent("","  ");return enc.Encode(v)}
 if e:=write("report.json",report);e!=nil{http.Error(w,"Export failed",500);return}
 if e:=write("events.json",events);e!=nil{http.Error(w,"Export failed",500);return}
 if e:=zw.Close();e!=nil{http.Error(w,"Export failed",500);return}
 w.Header().Set("Content-Type","application/zip")
 w.Header().Set("Content-Disposition",fmt.Sprintf("attachment; filename=homehub-diagnostics-%s.zip",time.Now().UTC().Format("20060102-150405")))
 _,_=w.Write(buf.Bytes())
}
func (a *App) checkRelease(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 ctx,cancel:=context.WithTimeout(r.Context(),26*time.Second);defer cancel()
 c,configErr:=readUpdateNetwork(filepath.Dir(a.file))
 start:=time.Now();resp,route,e:=updateMetadata(ctx,c);status:=0
 result:=map[string]any{"current":version,"available":false,"route":route}
 if configErr!=nil{result["network_config_invalid"]=true}
 if e!=nil{result["error"]=errorClass(e)}else{
  defer resp.Body.Close();status=resp.StatusCode
  var release struct{Tag string `json:"tag_name"`;Draft bool `json:"draft"`;Prerelease bool `json:"prerelease"`}
  if status!=200||json.NewDecoder(io.LimitReader(resp.Body,1<<20)).Decode(&release)!=nil||release.Draft||release.Prerelease||!validRelease(release.Tag){result["error"]="release_unavailable"}else{
   result["latest"]=release.Tag
   next,_:=strconv.Atoi(strings.TrimPrefix(release.Tag,"v0.1."));old,_:=strconv.Atoi(strings.TrimPrefix(version,"v0.1."))
   result["available"]=next>old
  }
 }
 detail:=route+":ok";if v,ok:=result["error"].(string);ok{detail=route+":"+v}
 a.event("release_check","",status,time.Since(start),detail)
 w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(result)
}
