package main
import("net/http";"net/http/httptest";"strings";"testing";"time")
func TestProxyEndToEnd(t *testing.T){
 upstream:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.Header.Get("Authorization")!=""||r.Header.Get("Cf-Access-Jwt-Assertion")!=""{t.Error("edge credentials leaked")}
  if _,e:=r.Cookie(cookieName);e==nil{t.Error("hub cookie leaked")}
  switch r.URL.Path{
  case "/form":
   w.Header().Set("Content-Type","text/html");w.Write([]byte("<form method=post action=login><input name=password></form>"))
  case "/explicit-policy":
   w.Header().Set("Referrer-Policy","no-referrer");w.Write([]byte("policy"))
  case "/login":
   if r.Method=="POST"&&r.Header.Get("Origin")!="http://"+r.Host{t.Error("upstream Origin not adapted")}
   http.SetCookie(w,&http.Cookie{Name:"sid",Value:"abc",Path:"/",HttpOnly:true})
   w.Header().Set("Location","/dashboard")
   w.WriteHeader(302)
  case "/dashboard":
   c,e:=r.Cookie("sid");if e!=nil||c.Value!="abc"{t.Error("upstream cookie missing")}
   if _,e:=r.Cookie("other");e==nil{t.Error("other service cookie leaked")}
   w.Header().Set("X-Frame-Options","SAMEORIGIN")
   w.Write([]byte("dashboard"))
  case "/external":
   w.Header().Set("Location","https://external.invalid/login");w.WriteHeader(302)
  default:http.NotFound(w,r)
  }
 }))
 defer upstream.Close()
 // A local fixture is injected directly for testing only; public config validation
 // still rejects loopback targets.
 a:=&App{services:[]Service{{ID: "nas", Name: "NAS", URL: upstream.URL, Mode: "strip"}},key:[]byte("test-key"),origin:"http://hub"}
 until:=time.Now().Add(time.Hour).UTC().Truncate(time.Second)
 a.addSession("test",until);token:=until.Format(time.RFC3339)+".test"
 session:=&http.Cookie{Name:cookieName,Value:token+"."+a.sign(token)}
 req:=func(path string,c *http.Cookie)*httptest.ResponseRecorder{
  r:=httptest.NewRequest("GET","http://hub"+path,nil);r.AddCookie(session)
  r.Header.Set("Authorization","Bearer private");r.Header.Set("Cf-Access-Jwt-Assertion","private")
  r.AddCookie(&http.Cookie{Name:encodeServiceCookie("other","other"),Value:"private"})
  if c!=nil{r.AddCookie(c)}
  w:=httptest.NewRecorder();a.ServeHTTP(w,r);return w
 }
 w:=req("/p/nas/login",nil);if w.Code!=302||w.Header().Get("Location")!="/p/nas/dashboard"{t.Fatal(w.Code,w.Header())}
 cookies:=w.Result().Cookies();if len(cookies)!=1||cookies[0].Name!=encodeServiceCookie("nas","sid")||cookies[0].Path!="/p/nas/"{t.Fatal(cookies)}
 w=req("/p/nas/dashboard",cookies[0]);if w.Code!=200||!strings.Contains(w.Body.String(),"dashboard")||w.Header().Get("X-Frame-Options")!="SAMEORIGIN"{t.Fatal(w.Code,w.Header())}
 w=req("/p/nas/external",nil);if w.Code!=502{t.Fatal(w.Code)}
 x:=a.proxySnapshot()["nas"];if x.Requests!=3||x.TransportErrors!=1{t.Fatal(x)}
 w=req("/p/nas/form",nil);if w.Code!=200||w.Header().Get("Referrer-Policy")!="same-origin"{t.Fatal(w.Code,w.Header())}
 w=req("/p/nas/explicit-policy",nil);if w.Code!=200||len(w.Header().Values("Referrer-Policy"))!=1||w.Header().Get("Referrer-Policy")!="no-referrer"{t.Fatal(w.Code,w.Header())}
 r:=httptest.NewRequest("POST","http://hub/p/nas/login",strings.NewReader("password=fixture"));r.AddCookie(session);r.Header.Set("Origin","http://hub");r.Header.Set("Referer","http://hub/p/nas/form");w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=302{t.Fatal(w.Code,w.Body.String())}
 r=httptest.NewRequest("POST","http://hub/p/nas/login",nil);r.AddCookie(session);r.Header.Set("Origin","null");w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=403{t.Fatal("opaque Origin accepted")}

}
