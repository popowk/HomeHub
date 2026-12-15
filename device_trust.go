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
// Load once at startup. Host binding prevents a later configuration edit from
// transferring trust to a different device using the same service ID.
func(a *App) loadDeviceTrust(){
 a.privateTrust=map[string]*deviceTrust{}
 if a.file==""{return}
 for _,s:=range a.services{
  u,e:=url.Parse(s.URL);if e!=nil{continue}
  roots,state:=readDeviceRoots(filepath.Join(filepath.Dir(a.file),"upstream-ca",s.ID+".pem"))
  if state==""{continue}
  t:=&deviceTrust{host:u.Hostname(),roots:roots,state:state}
  if roots!=nil{
   tr:=a.upstreamTransport().Clone()
   tr.TLSClientConfig=&tls.Config{RootCAs:roots,MinVersion:tls.VersionTLS12}
   t.transport=tr
  }
  a.privateTrust[s.ID]=t
  if state=="invalid"{a.event("device_ca_invalid",s.ID,0,0,"invalid_certificate_file")}
 }
}
func(a *App) deviceTLS(id,rawURL string)*tls.Config{
 t:=a.privateTrust[id]
 if t==nil||t.roots==nil{return nil}
 u,e:=url.Parse(rawURL)
 if e!=nil||u.Scheme!="https"||u.Hostname()!=t.host{return nil}
 return &tls.Config{RootCAs:t.roots,MinVersion:tls.VersionTLS12}
}
func(a *App) transportFor(s Service)*http.Transport{
 t:=a.privateTrust[s.ID]
 if t!=nil&&t.transport!=nil&&a.deviceTLS(s.ID,s.URL)!=nil{return t.transport}
 return a.upstreamTransport()
}
func(a *App) probeDevice(ctx context.Context,s Service,deep bool)Probe{
 return runProbeTrusted(ctx,s,deep,a.deviceTLS(s.ID,s.URL))
}
func(a *App) deviceTrustSummary()map[string]string{
 out:=map[string]string{}
 a.mu.RLock();defer a.mu.RUnlock()
 for _,s:=range a.services{
  t:=a.privateTrust[s.ID];if t==nil{continue}
  u,e:=url.Parse(s.URL);if e!=nil||u.Hostname()!=t.host{out[s.ID]="host_changed";continue}
  out[s.ID]=t.state
 }
 return out
}
