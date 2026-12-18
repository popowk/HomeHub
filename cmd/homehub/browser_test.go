package main
import("net/http/httptest";"testing")
func TestBrowserMode(t *testing.T){
 s:=Service{ID: "browser", Name: "Remote browser", URL: "http://192.168.2.5:5808", Mode: "browser"}
 if e:=validate([]Service{s});e!=nil{t.Fatal(e)}
 a:=&App{services:[]Service{s}}
 w:=httptest.NewRecorder();a.proxy(w,httptest.NewRequest("GET","http://hub/p/browser/",nil))
 if w.Code!=403{t.Fatal("remote browser must require secure configuration",w.Code)}
 s.URL="http://127.0.0.1:5808"
 if validate([]Service{s})==nil{t.Fatal("accepted loopback")}
}
