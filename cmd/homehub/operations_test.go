package main
import("context";"encoding/json";"net/http";"net/http/httptest";"os";"path/filepath";"testing")
func TestProbeState(t *testing.T){
 for _,v:=range []struct{p Probe;want string}{{Probe{Status:200},"reachable"},{Probe{Status:302},"reachable"},{Probe{Status:401},"restricted"},{Probe{Status:503},"degraded"},{Probe{Error:"timeout"},"unreachable"},{Probe{},"unknown"}}{if s:=probeState(v.p);s!=v.want{t.Fatal(s,v.want)}}
}
func TestMonitorStaleTarget(t *testing.T){
 old:=Service{ID: "nas", Name: "NAS", URL: "http://192.168.2.5", Mode: "direct"}
 a:=&App{services:[]Service{old},monitor:map[string]monitorEntry{"nas":{old,Probe{Status:200},"2026-01-01T00:00:00Z"}}}
 if a.monitorSnapshot()[0].State!="reachable"{t.Fatal("missing status")}
 a.services[0].URL="http://192.168.2.6"
 if a.monitorSnapshot()[0].State!="unknown"{t.Fatal("stale result")}
}
func TestConfigBackups(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json")}
 for _,n:=range []string{"a","b","c","d","e","f","g"}{if e:=a.save([]Service{{ID: "nas", Name: n, URL: "http://192.168.2.5", Mode: "direct"}});e!=nil{t.Fatal(e)}}
 if n:=a.backupCount();n!=5{t.Fatal(n)}
 b,e:=os.ReadFile(a.file);if e!=nil{t.Fatal(e)}
 var ss []Service;if json.Unmarshal(b,&ss)!=nil||ss[0].Name!="g"{t.Fatal("latest config missing")}
 w:=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub/api/config/export",nil));if w.Code!=401{t.Fatal(w.Code)}
}
func TestManualUpdateMarker(t *testing.T){
 dir:=t.TempDir();a:=&App{file:filepath.Join(dir,"services.json"),origin:"http://hub"}
 request:=func() *http.Request{r:=httptest.NewRequest("POST","http://hub/api/update/request",nil);r.Header.Set("Origin","http://hub");return r}
 w:=httptest.NewRecorder();a.requestUpdate(w,request());if w.Code!=409{t.Fatal(w.Code)}
 if e:=os.MkdirAll(filepath.Join(dir,"update"),0700);e!=nil{t.Fatal(e)}
 if e:=os.WriteFile(filepath.Join(dir,"update","manual-capable"),[]byte("1\n"),0600);e!=nil{t.Fatal(e)}
 for i:=0;i<2;i++{w=httptest.NewRecorder();a.requestUpdate(w,request());if w.Code!=202{t.Fatal(w.Code)}}
 if _,e:=os.Stat(filepath.Join(dir,"update","request"));e!=nil{t.Fatal(e)}
}

func TestMonitorWakeCoalescesAndInvalidates(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json"),monitorWake:make(chan struct{},1)}
 for i:=0;i<3;i++{a.wakeMonitor()}
 if len(a.monitorWake)!=1||a.monitorGeneration!=3{t.Fatal("wake signal or generation lost")}
 <-a.monitorWake
 if e:=a.save([]Service{});e!=nil{t.Fatal(e)}
 if len(a.monitorWake)!=1||a.monitorGeneration!=4{t.Fatal("service change did not wake monitor")}
 <-a.monitorWake
 if e:=a.saveRuntime(RuntimeConfig{MonitorEnabled:false,MonitorSeconds:120,VerboseProxy:false,LogDays:7});e!=nil{t.Fatal(e)}
 if len(a.monitorWake)!=1||a.monitorGeneration!=5{t.Fatal("runtime change did not wake monitor")}
 a.monitorRound(context.Background())
 if len(a.monitorSnapshot())!=0{t.Fatal("empty config should not probe services")}
}

func TestDownloadPercent(t *testing.T){
 dir:=t.TempDir()
 put:=func(name string,b []byte){if err:=os.WriteFile(filepath.Join(dir,name),b,0600);err!=nil{t.Fatal(err)}}
 put("size",[]byte("1310720\n"))
 put("p0",make([]byte,512<<10))
 put("p524288",[]byte("partial"))
 put("p1048576",make([]byte,256<<10))
 if n:=downloadPercent(dir);n!=60{t.Fatal(n)}
 put("size",[]byte("-1"))
 if n:=downloadPercent(dir);n!=0{t.Fatal(n)}
}
