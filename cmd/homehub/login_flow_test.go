package main

import(
 "crypto/sha256"
 "net/http"
 "net/http/httptest"
 "net/url"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"
)
func loginFlowRequest(a *App,origin,referer,site,password string)*httptest.ResponseRecorder{
 r:=httptest.NewRequest("POST","http://192.168.2.1:8098/login",strings.NewReader(url.Values{"password":{password}}.Encode()))
 r.Header.Set("Content-Type","application/x-www-form-urlencoded")
 if origin!=""{r.Header.Set("Origin",origin)}
 if referer!=""{r.Header.Set("Referer",referer)}
 if site!=""{r.Header.Set("Sec-Fetch-Site",site)}
 w:=httptest.NewRecorder();a.ServeHTTP(w,r);return w
}
func TestLANLoginOrigin(t *testing.T){
 base:="http://192.168.2.1:8098"
 a:=&App{key:[]byte("test"),password:sha256.Sum256([]byte("1"))}
 w:=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET",base+"/login",nil))
 if w.Code!=200||w.Header().Get("Referrer-Policy")!="same-origin"{t.Fatal(w.Code,w.Header())}
 for _,x:=range []struct{o,r,s string;want int}{
  {base,"","",303},{"",base+"/login","",303},{"","","same-origin",303},
  {"null",base+"/login","same-origin",403},{"http://evil.invalid","","",403},
  {base,"","cross-site",403},{"","","",403},{"","http://evil.invalid/","",403},
  {"","","same-site",403},
 }{
  w=loginFlowRequest(a,x.o,x.r,x.s,"1")
  if w.Code!=x.want{t.Fatalf("%+v got %d",x,w.Code)}
 }
 w=loginFlowRequest(a,base,"","","bad")
 if w.Code!=401||!strings.Contains(w.Body.String(),"管理密码错误"){t.Fatal(w.Code,w.Body.String())}
 w=loginFlowRequest(a,base,"","","1")
 c:=w.Result().Cookies()[0]
 if c.Secure||!c.HttpOnly||c.SameSite!=http.SameSiteStrictMode{t.Fatal(c)}
 r:=httptest.NewRequest("GET",base+"/login",nil);r.AddCookie(c)
 w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=303||w.Header().Get("Location")!="/"{t.Fatal(w.Code)}
 a.origin="http://other.local"
 if w=loginFlowRequest(a,"","","same-origin","1");w.Code!=403{t.Fatal("wrong configured origin accepted")}
}
func TestPersistentLoginLifecycle(t *testing.T){
 dir:=t.TempDir()
 if e:=os.MkdirAll(filepath.Join(dir,"update"),0700);e!=nil{t.Fatal(e)}
 if e:=os.WriteFile(filepath.Join(dir,"update","session-capable"),[]byte("1\n"),0600);e!=nil{t.Fatal(e)}
 t.Setenv("HOMEHUB_PERSIST_SESSIONS","1")
 makeApp:=func(password string)*App{
  a:=&App{file:filepath.Join(dir,"services.json"),key:[]byte("temporary"),password:sha256.Sum256([]byte(password))}
  if e:=a.initSessionState();e!=nil{t.Fatal(e)}
  return a
 }
 base:="http://192.168.2.1:8098"
 a:=makeApp("1")
 w:=loginFlowRequest(a,base,"","","1")
 if w.Code!=303{t.Fatal(w.Code,w.Body.String())}
 c:=w.Result().Cookies()[0]
 req:=func(a *App,method,path string)*httptest.ResponseRecorder{
  r:=httptest.NewRequest(method,base+path,nil);r.AddCookie(c);r.Header.Set("Origin",base)
  w:=httptest.NewRecorder();a.ServeHTTP(w,r);return w
 }
 b:=makeApp("1")
 if w=req(b,"GET","/api/config");w.Code!=200{t.Fatal("restart lost session",w.Code)}
 if w=req(b,"POST","/logout");w.Code!=303{t.Fatal(w.Code)}
 if w=req(makeApp("1"),"GET","/api/config");w.Code!=401{t.Fatal("revoked session resurrected")}
 a=makeApp("1");w=loginFlowRequest(a,base,"","","1");c=w.Result().Cookies()[0]
 if w=req(makeApp("2"),"GET","/api/config");w.Code!=401{t.Fatal("changed environment password accepted")}
 a=makeApp("1");w=loginFlowRequest(a,base,"","","1");c=w.Result().Cookies()[0]
 t.Setenv("HOMEHUB_PERSIST_SESSIONS","0");_ = makeApp("1")
 t.Setenv("HOMEHUB_PERSIST_SESSIONS","1")
 if w=req(makeApp("1"),"GET","/api/config");w.Code!=401{t.Fatal("disabled session resurrected")}
 if info,e:=os.Stat(a.sessionPath());e!=nil||info.Mode().Perm()!=0600{t.Fatal("unsafe file mode")}
 // Expired or tampered tokens remain rejected.
 c.Value=time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+".fake.signature"
 if w=req(makeApp("1"),"GET","/api/config");w.Code!=401{t.Fatal("expired accepted")}
 for _,e:=range a.recentEvents(){if strings.Contains(e.Detail,"192.168.2.1")||strings.Contains(e.Detail,c.Value){t.Fatal("secret logged")}}
}

func TestTopLevelNavigationAndAuthDiagnostics(t *testing.T){
 a:=&App{key:[]byte("test"),password:sha256.Sum256([]byte("1"))}
 base:="http://192.168.2.1:8098"
 for _,x:=range []struct{path,method,dest,origin string;want int}{
  {"/","GET","document","",200},
  {"/","GET","iframe","",403},
  {"/","GET","document","null",403},
  {"/hub","POST","document","",403},
  {"/hub","HEAD","document","",403},
  {"/hub","GET","iframe","",403},
  {"/hub","GET","image","",403},
  {"/hub","GET","document","null",403},
  {"/hub","GET","document","https://other.invalid",403},
  {"/api/config","POST","document","",403},
  {"/api/config","GET","document","",403},
  {"/p/nas/","GET","document","",403},
  {"/","POST","document","",403},
 }{
  r:=httptest.NewRequest(x.method,base+x.path,nil);r.Header.Set("Sec-Fetch-Site","cross-site");r.Header.Set("Sec-Fetch-Mode","navigate");r.Header.Set("Sec-Fetch-Dest",x.dest)
  if x.origin!=""{r.Header.Set("Origin",x.origin)}
  w:=httptest.NewRecorder();a.ServeHTTP(w,r)
  if w.Code!=x.want||w.Header().Get("X-HomeHub-Version")!=version{t.Fatal(x,w.Code,w.Header())}
  if x.want==403&&w.Header().Get("X-HomeHub-Auth-Reason")!="cross_site"{t.Fatal("missing diagnosis")}
 }
 w:=loginFlowRequest(a,"null","","","1")
 if w.Code!=403||w.Header().Get("X-HomeHub-Auth-Reason")!="origin_null"{t.Fatal(w.Code,w.Header())}
 w=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET",base+"/healthz",nil))
 if w.Code!=200||w.Header().Get("X-HomeHub-Version")!=version{t.Fatal("health version missing")}
}

func TestHubExternalEntry(t *testing.T) {
	a, cookie := navFixture(t)
	get := func(path, site, mode string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", a.origin+path, nil)
		r.Header.Set("Sec-Fetch-Site", site)
		r.Header.Set("Sec-Fetch-Mode", mode)
		r.Header.Set("Sec-Fetch-Dest", "document")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	var entry string
	for _, c := range []*http.Cookie{nil, cookie, {Name: cookie.Name, Value: "expired"}} {
		w := get("/hub?device=box&next=https://other.invalid", "cross-site", "navigate", c)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `href="/hub"`) || strings.Count(body, "href=") != 1 ||
			w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("Cache-Control") != "no-store" ||
			w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" || w.Header().Get("X-HomeHub-Auth-Reason") != "" {
			t.Fatal("invalid entry response", w.Code, w.Header())
		}
		for _, token := range []string{"<form", "<script", "PrivateBox", "other.invalid", "device=", "hubUI", cookie.Value} {
			if strings.Contains(body, token) {
				t.Fatal("unexpected active content or private data")
			}
		}
		if entry != "" && entry != body {
			t.Fatal("external entry reveals login state")
		}
		entry = body
	}
	if get("/hub", "cross-site", "cors", cookie).Code != 403 {
		t.Fatal("non-navigation request accepted")
	}
	for _, site := range []string{"same-origin", "none"} {
		w := get("/hub", site, "navigate", cookie)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "hubUI") {
			t.Fatal("valid session not reused", site, w.Code)
		}
	}
	if w := get("/hub", "same-origin", "navigate", nil); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatal("guest must still log in")
	}
}
