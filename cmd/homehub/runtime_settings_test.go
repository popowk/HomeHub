package main
import("net/http/httptest";"path/filepath";"testing";"time")
func TestRuntimeSettings(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json")}
 if c:=a.getRuntimeConfig();!c.MonitorEnabled||c.MonitorSeconds!=60||c.VerboseProxy{t.Fatal(c)}
 if a.saveRuntime(RuntimeConfig{MonitorEnabled:true,MonitorSeconds:10,VerboseProxy:false,LogDays:7})==nil{t.Fatal("invalid interval accepted")}
 c:=RuntimeConfig{MonitorEnabled:false,MonitorSeconds:120,VerboseProxy:true,LogDays:7};if e:=a.saveRuntime(c);e!=nil{t.Fatal(e)}
 b:=&App{file:a.file};if e:=b.loadRuntime();e!=nil{t.Fatal(e)}
 if b.getRuntimeConfig()!=c{t.Fatal("settings not persisted")}
 b.services=[]Service{{ID: "nas", Name: "NAS", URL: "http://192.168.2.5", Mode: "direct"}}
 if s:=b.monitorSnapshot();len(s)!=1||s[0].State!="disabled"{t.Fatal(s)}
 for _,p:=range []string{"/api/runtime","/api/resources"}{w:=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub"+p,nil));if w.Code!=401{t.Fatal(w.Code)}}
}
func TestProxyCounters(t *testing.T){
 a:=&App{services:[]Service{{ID: "nas", Name: "NAS", URL: "http://192.168.2.5", Mode: "strip"}}}
 for _,s:=range []int{200,302,401,502}{a.recordProxy("nas",s,time.Second,s==502)}
 x:=a.proxySnapshot()["nas"];if x.Requests!=4||x.HTTP4xx!=1||x.HTTP5xx!=1||x.TransportErrors!=1||x.LastDurationMS!=1000{t.Fatal(x)}
 if n,ok:=parseRSS("Name: homehub\nVmRSS: 123 kB\n");!ok||n!=125952{t.Fatal(n,ok)}
}
