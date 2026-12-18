package main
import("archive/zip";"bytes";"encoding/json";"net/http";"net/http/httptest";"net/url";"os";"path/filepath";"strings";"testing";"time";"io")
func TestDiagnosticRedaction(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json"),services:[]Service{{ID: "nas", Name: "SECRET_NAME", URL: "http://192.168.2.5:5000", Mode: "strip"}},origin:"https://SECRET_ORIGIN"}
 t.Setenv("HOMEHUB_PASSWORD","SECRET_PASSWORD")
 a.event("proxy_error","nas",502,time.Second,"connection_refused")
 w:=httptest.NewRecorder();a.diagnostics(w,httptest.NewRequest("GET","http://hub/api/diagnostics.zip",nil))
 if w.Code!=200{t.Fatal(w.Code)}
 z,e:=zip.NewReader(bytes.NewReader(w.Body.Bytes()),int64(w.Body.Len()));if e!=nil{t.Fatal(e)}
 if len(z.File)!=2{t.Fatal(len(z.File))}
 for _,f:=range z.File{r,e:=f.Open();if e!=nil{t.Fatal(e)};b,e:=io.ReadAll(r);r.Close();if e!=nil{t.Fatal(e)};for _,secret:=range []string{"SECRET_NAME","SECRET_ORIGIN","SECRET_PASSWORD","192.168.2.5"}{if strings.Contains(string(b),secret){t.Fatal("leaked",secret)}}}
 w=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub/api/diagnostics.zip",nil));if w.Code!=401{t.Fatal(w.Code)}
}
func TestDiagnosticRotation(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json")}
 for i:=0;i<800;i++{a.event("test","nas",502,time.Second,strings.Repeat("x",800))}
 for _,p:=range []string{"diagnostics.jsonl","diagnostics.jsonl.1"}{s,e:=os.Stat(filepath.Join(filepath.Dir(a.file),p));if e!=nil{t.Fatal(e)};if s.Size()>diagLimit{t.Fatal("unbounded log")}}
 events:=a.recentEvents();if len(events)==0||len(events)>500{t.Fatal(len(events))}
}
func TestInspectHeaders(t *testing.T){
 h:=http.Header{"X-Frame-Options":[]string{"DENY"},"Content-Security-Policy":[]string{"frame-ancestors 'none'"},"Location":[]string{"https://example.org/private?token=SECRET"}}
 u,_:=url.Parse("http://192.168.2.1")
 var p Probe;inspectHeaders(&p,h,u);if p.FrameOptions!="deny"||!p.CSPFrameAncestors||p.Redirect!="other_host"{t.Fatalf("%+v",p)}
 b,_:=json.Marshal(p);if strings.Contains(string(b),"SECRET"){t.Fatal("leaked redirect")}
}
