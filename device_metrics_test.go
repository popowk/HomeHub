package main
import("context";"strings";"testing";"time";"net/http/httptest";"encoding/json")
func TestMetricsTargets(t *testing.T){
 for _,s:=range []string{"", "{\"nas\":\"http://192.168.2.5:9100/metrics\"}"}{if _,e:=parseMetricsTargets(s);e!=nil{t.Fatal(e)}}
 for _,s:=range []string{"null","{\"nas\":\"http://127.0.0.1/metrics\"}","{\"nas\":\"https://example.org/metrics\"}","{\"nas\":\"http://192.168.2.5/metrics?token=x\"}","{\"nas\":\"http://192.168.2.5/admin\"}"}{if _,e:=parseMetricsTargets(s);e==nil{t.Fatal("invalid accepted",s)}}
}
func TestNodeMetrics(t *testing.T){
 raw:="node_memory_MemTotal_bytes 1000\nnode_memory_MemAvailable_bytes 400\nnode_filesystem_size_bytes{device=\"secret\",mountpoint=\"/\"} 2000\nnode_filesystem_avail_bytes{mountpoint=\"/\"} 500\nnode_cpu_seconds_total{cpu=\"0\",mode=\"idle\"} 80\nnode_cpu_seconds_total{cpu=\"0\",mode=\"user\"} 20\nnode_cpu_seconds_total{cpu=\"0\",mode=\"guest\"} 10\nnode_load1 0.25 1790000000000\n"
 v,c,e:=parseNodeMetrics(strings.NewReader(raw),"nas",time.Now())
 if e!=nil||v.State!="ok"||v.MemoryTotal==nil||*v.MemoryTotal!=1000||v.RootSize==nil||*v.RootSize!=2000||c.total!=100||c.idle!=80||c.cores!=1{t.Fatal(v,c,e)}
 if p:=cpuDelta(c,cpuSample{200,140,1});p==nil||*p!=40{t.Fatal(p)}
 b,_:=json.Marshal(v);if strings.Contains(string(b),"secret"){t.Fatal("raw metrics leaked")}
 a:=&App{disableSharedProxy:true}
 w:=httptest.NewRecorder();a.proxy(w,httptest.NewRequest("GET","http://hub/p/nas/",nil));if w.Code!=403{t.Fatal(w.Code)}
 w=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub/api/device-metrics",nil));if w.Code!=401{t.Fatal(w.Code)}
}

func TestMetricsRejectTruncatedResponse(t *testing.T){
 raw:="node_memory_MemTotal_bytes 1000\n"+strings.Repeat("# padding\n",110000)
 if _,_,e:=parseNodeMetrics(strings.NewReader(raw),"nas",time.Now());e==nil{t.Fatal("oversized response accepted")}
}
func TestMetricsConfigurationInvalidation(t *testing.T){
 s:=Service{ID: "nas", Name: "NAS", URL: "http://192.168.2.5", Mode: "direct"}
 endpoint:="http://192.168.2.5:9100/metrics"
 a:=&App{services:[]Service{s}}
 m:=&DeviceMetrics{a:a,targets:map[string]string{"nas":endpoint},snapshot:map[string]DeviceMetric{"nas":{ID:"nas",State:"ok"}},snapshotServices:map[string]string{"nas":s.URL+"\n"+endpoint},previous:map[string]cpuSample{"nas":{100,80,1}},previousTargets:map[string]string{"nas":s.URL+"\n"+endpoint},wake:make(chan struct{},1)}
 a.metrics=m
 if a.metricsSnapshot()["nas"].State!="ok"{t.Fatal("missing sample")}
 a.services[0].URL="http://192.168.2.6"
 if a.metricsSnapshot()["nas"].State!="pending"{t.Fatal("stale device sample")}
 m.servicesChanged()
 m.targets=map[string]string{}
 m.round(context.Background())
 if len(m.previous)!=0||len(m.previousTargets)!=0||len(a.metricsSnapshot())!=0{t.Fatal("stale disabled metrics")}
}
