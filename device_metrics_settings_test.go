package main
import("testing";"path/filepath";"os";"net/http/httptest";"strings")
func TestDeviceMetricsSettings(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json"),origin:"http://hub",services:[]Service{{ID: "nas", Name: "NAS", URL: "http://192.168.2.5", Mode: "direct"}}}
 m:=&DeviceMetrics{a:a,targets:map[string]string{},wake:make(chan struct{},1)}
 a.metrics=m
 r:=httptest.NewRequest("POST","http://hub/api/device-metrics/settings",strings.NewReader("{\"nas\":\"http://192.168.2.5:9100/metrics\"}"))
 r.Header.Set("Origin","http://hub")
 w:=httptest.NewRecorder();a.deviceMetricsSettings(w,r)
 if w.Code!=200||m.generation!=1||len(m.targets)!=1{t.Fatal(w.Code,w.Body.String())}
 raw,e:=os.ReadFile(filepath.Join(filepath.Dir(a.file),"device-metrics.json"));if e!=nil{t.Fatal(e)}
 if targets,e:=parseMetricsTargets(string(raw));e!=nil||targets["nas"]==""{t.Fatal(e)}
 w=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub/api/device-metrics/settings",nil));if w.Code!=401{t.Fatal(w.Code)}
 r=httptest.NewRequest("POST","http://hub/api/device-metrics/settings",strings.NewReader("{}"));r.Header.Set("Origin","http://hub")
 w=httptest.NewRecorder();a.deviceMetricsSettings(w,r);if w.Code!=200||len(m.targets)!=0{t.Fatal(w.Code)}
}
