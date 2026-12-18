package main
import("context";"encoding/pem";"net/http";"net/http/httptest";"os";"path/filepath";"testing";"time";"strings";"encoding/json")
func TestDeviceTrust(t *testing.T){
 upstream:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Write([]byte("ok"))}));defer upstream.Close()
 dir:=t.TempDir();s:=Service{ID: "nas", Name: "NAS", URL: upstream.URL, Mode: "strip"}
 a:=&App{file:filepath.Join(dir,"services.json"),services:[]Service{s},key:[]byte("test-key")}
 if p:=a.probeDevice(context.Background(),s,false);p.Error!="tls_certificate"{t.Fatal(p)}
 if e:=os.MkdirAll(filepath.Join(dir,"upstream-ca"),0700);e!=nil{t.Fatal(e)}
 path:=filepath.Join(dir,"upstream-ca","nas.pem")
 cert:=pem.EncodeToMemory(&pem.Block{Type:"CERTIFICATE",Bytes:upstream.Certificate().Raw})
 if e:=os.WriteFile(path,cert,0600);e!=nil{t.Fatal(e)}
 a.loadDeviceTrust()
 if p:=a.probeDevice(context.Background(),s,false);p.Status!=200||p.Error!=""{t.Fatal(p)}
 if a.deviceTLS("other",s.URL)!=nil||a.deviceTLS("nas","https://192.168.2.8")!=nil{t.Fatal("trust escaped scope")}
 if a.transportFor(s)==a.upstreamTransport(){t.Fatal("custom transport not selected")}
 until:=time.Now().Add(time.Hour).UTC().Truncate(time.Second);a.addSession("test",until)
 token:=until.Format(time.RFC3339)+".test"
 r:=httptest.NewRequest("GET","http://hub/p/nas/",nil)
 r.AddCookie(&http.Cookie{Name:cookieName,Value:token+"."+a.sign(token)})
 w:=httptest.NewRecorder();a.ServeHTTP(w,r)
 if w.Code!=200||w.Body.String()!="ok"{t.Fatal(w.Code,w.Body.String())}
 b,_:=json.Marshal(a.deviceTrustSummary());if strings.Contains(string(b),"127.0.0.1")||strings.Contains(string(b),"CERTIFICATE"){t.Fatal("trust details leaked")}
 if e:=os.WriteFile(path,append(cert,[]byte("PRIVATE KEY")...),0600);e!=nil{t.Fatal(e)}
 if roots,state:=readDeviceRoots(path);roots!=nil||state!="invalid"{t.Fatal(state)}
}
