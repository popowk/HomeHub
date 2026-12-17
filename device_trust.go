package main

import(
 "context"
 "crypto/tls"
 "crypto/x509"
 "encoding/pem"
 "io"
 "net/http"
 "net/url"
 "os"
 "path/filepath"
 "strings"
)

type deviceTrust struct{
 host string
 roots *x509.CertPool
 transport *http.Transport
 nameTransport *http.Transport
 tlsEndpoint string
 tlsName string
 state string
}
func readDeviceRoots(path string)(*x509.CertPool,string){
 f,e:=os.Open(path)
 if os.IsNotExist(e){return nil,""}
 if e!=nil{return nil,"invalid"}
 defer f.Close()
 b,e:=io.ReadAll(io.LimitReader(f,65537))
 if e!=nil||len(b)>65536{return nil,"invalid"}
 // Only certificate blocks; reject keys and malformed or mixed content.
 pool:=x509.NewCertPool()
 count:=0
 for len(strings.TrimSpace(string(b)))>0{
  b=[]byte(strings.TrimSpace(string(b)))
  if !strings.HasPrefix(string(b),"-----BEGIN CERTIFICATE-----"){return nil,"invalid"}
  block,rest:=pem.Decode(b)
  if block==nil||block.Type!="CERTIFICATE"{return nil,"invalid"}
  cert,e:=x509.ParseCertificate(block.Bytes)
  if e!=nil{return nil,"invalid"}
  pool.AddCert(cert);count++;b=rest
 }
 if count==0{return nil,"invalid"}
 return pool,"configured"
}
// Load once at startup. CA roots retain their existing literal-IP scope.
// A TLS name is stricter: it must match both service ID and HTTPS authority.
func(a *App) loadDeviceTrust(){
 a.privateTrust=map[string]*deviceTrust{}
 if a.file==""{return}
 names,err:=parseDeviceTLSNames(os.Getenv(deviceTLSNamesEnv))
 if err!=nil{a.event("device_tls_names_invalid","",0,0,"invalid_name_bindings")}
 for _,s:=range a.services{
  u,e:=url.Parse(s.URL);if e!=nil{continue}
  roots,state:=readDeviceRoots(filepath.Join(filepath.Dir(a.file),"upstream-ca",s.ID+".pem"))
  t:=a.deviceTrustFor(s.URL,u,roots,state,names[s.ID])
  if t.state==""{continue}
  a.privateTrust[s.ID]=t
  if state=="invalid"{a.event("device_ca_invalid",s.ID,0,0,"invalid_certificate_file")}
 }
}
// TLS options are constructed independently of the target dial address.
func(a *App) deviceTrustFor(rawURL string,u *url.URL, roots *x509.CertPool,state string,binding deviceTLSNameBinding)*deviceTrust{
 t:=&deviceTrust{host:u.Hostname(),roots:roots,state:state}
 if roots!=nil{
  tr:=a.upstreamTransport().Clone()
  tr.TLSClientConfig=&tls.Config{RootCAs:roots,MinVersion:tls.VersionTLS12}
  t.transport=tr
 }
 if binding.ServerName!=""&&state!="invalid"{
  if fixedDeviceHTTPSAuthority(rawURL)==binding.Endpoint{
   t.tlsEndpoint,t.tlsName=binding.Endpoint,binding.ServerName
   tr:=a.upstreamTransport().Clone()
   // Dial still uses the original IP in the request URL. This is only
   // the TLS SNI and certificate verification name.
   tr.TLSClientConfig=&tls.Config{RootCAs:roots,MinVersion:tls.VersionTLS12,ServerName:t.tlsName}
   t.nameTransport=tr
   t.state="tls_name_configured"
  }else if t.state==""{t.state="tls_name_endpoint_mismatch"}
 }
 return t
}
func(a *App) deviceTLS(id,rawURL string)*tls.Config{
 t:=a.privateTrust[id]
 if t==nil{return nil}
 u,e:=url.Parse(rawURL)
 if e!=nil||u.Scheme!="https"||u.Hostname()!=t.host{return nil}
 name:=""
 if t.tlsName!=""&&fixedDeviceHTTPSAuthority(rawURL)==t.tlsEndpoint{name=t.tlsName}
 if t.roots==nil&&name==""{return nil}
 return &tls.Config{RootCAs:t.roots,MinVersion:tls.VersionTLS12,ServerName:name}
}
func(a *App) transportFor(s Service)*http.Transport{
 if s.TLSPin!=""||s.TLSPinTarget!=""||s.IKuaiTLSTarget!=""{
  // A handover must not reuse idle connections verified against an old
  // pin. The default transport and all other devices remain untouched.
  tr:=a.upstreamTransport().Clone()
  tr.TLSClientConfig=a.devicePageTLS(s)
  tr.DisableKeepAlives=true
  return tr
 }
 t:=a.privateTrust[s.ID]
 if t!=nil {
  if cfg:=a.deviceTLS(s.ID,s.URL);cfg!=nil{
   if cfg.ServerName!=""&&t.nameTransport!=nil{return t.nameTransport}
   if t.transport!=nil{return t.transport}
  }
 }
 return a.upstreamTransport()
}
func(a *App) probeDevice(ctx context.Context,s Service,deep bool)Probe{
 return runProbeTrusted(ctx,s,deep,a.devicePageTLS(s))
}
func(a *App) deviceTrustSummary()map[string]string{
 out:=map[string]string{}
 a.mu.RLock();defer a.mu.RUnlock()
 for _,s:=range a.services{
  if s.IKuaiTLSTarget!=""{out[s.ID]="verified_name_enabled";if !a.canUseIKuaiTLS(s){out[s.ID]="verified_name_conflict"};continue}
  if s.TLSPin!=""{out[s.ID]="leaf_sha256_pinned";continue}
  t:=a.privateTrust[s.ID];if t==nil{continue}
  u,e:=url.Parse(s.URL);if e!=nil||u.Hostname()!=t.host{out[s.ID]="host_changed";continue}
  if t.tlsName!=""&&fixedDeviceHTTPSAuthority(s.URL)!=t.tlsEndpoint{out[s.ID]="tls_name_endpoint_changed";continue}
  out[s.ID]=t.state
 }
 return out
}
