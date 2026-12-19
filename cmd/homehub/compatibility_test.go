package main
import("net/http";"net/http/httptest";"context";"encoding/json";"strings";"testing")
func TestDeepCompatibility(t *testing.T){
 server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
 w.Header().Set("Content-Type","text/html")
 w.Header().Set("X-Frame-Options","DENY")
 w.Write([]byte("<script src='/private-secret.js'></script><link href='https://example.com/private.css'><form action='/login'></form>"))
 }));defer server.Close()
 s:=Service{ID: "nas", Name: "NAS", URL: server.URL, Mode: "strip"}
 p:=runProbeTrusted(context.Background(),s,true,nil)
 if p.Compatibility==nil||p.Compatibility.RootReferences!=2||p.Compatibility.ExternalReferences!=1||p.Compatibility.Level!="review"{t.Fatal(p)}
 if shallow:=runProbeTrusted(context.Background(),s,false,nil);shallow.Compatibility!=nil{t.Fatal("periodic probe inspected body")}
 b,_:=json.Marshal(p);if strings.Contains(string(b),"private-secret")||strings.Contains(string(b),"example.com"){t.Fatal("raw HTML leaked")}
 a:=&App{services:[]Service{s}};a.rememberCompatibility(s,*p.Compatibility)
 if len(a.compatibilitySnapshot())!=1{t.Fatal("missing diagnostic")}
 a.services[0].URL="http://192.168.2.5";if len(a.compatibilitySnapshot())!=0{t.Fatal("stale result")}
}
