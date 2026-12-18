package main
import("testing";"net/http";"net/http/httptest";"crypto/sha256";"strings")
func TestValidate(t *testing.T){
 for _,s:=range []Service{{ID: "a", Name: "A", URL: "http://127.0.0.1", Mode: "strip"},{ID: "a", Name: "A", URL: "http://example.com", Mode: "strip"},{ID: "a", Name: "A", URL: "http://192.168.2.1@evil.com", Mode: "strip"},{ID: "a", Name: "A", URL: "http://192.168.2.1/a", Mode: "strip"}}{if validate([]Service{s})==nil{t.Fatalf("accepted %+v",s)}}
 if e:=validate([]Service{{ID: "a", Name: "A", URL: "http://192.168.2.1", Mode: "strip"}});e!=nil{t.Fatal(e)}
}
func TestAuth(t *testing.T){
 a:=&App{password:sha256.Sum256([]byte("a-long-test-password")),key:[]byte("test-key"),origin:"http://hub.local"}
 w:=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub.local/p/a/",nil));if w.Code!=401{t.Fatal(w.Code)}
 r:=httptest.NewRequest("POST","http://hub.local/login",strings.NewReader("password=a-long-test-password"));r.Header.Set("Content-Type","application/x-www-form-urlencoded");r.Header.Set("Origin","http://evil.local");w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=403{t.Fatal(w.Code)}
 r=httptest.NewRequest("POST","http://hub.local/login",strings.NewReader("password=a-long-test-password"));r.Header.Set("Content-Type","application/x-www-form-urlencoded");r.Header.Set("Origin","http://hub.local");w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=303{t.Fatal(w.Code)}
 c:=w.Result().Cookies()[0];r=httptest.NewRequest("GET","http://hub.local/api/config",nil);r.AddCookie(c);w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=http.StatusOK{t.Fatal(w.Code)}
}
