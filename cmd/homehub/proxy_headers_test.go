package main
import("path/filepath";"net/http";"net/http/httptest";"net/url";"testing")
func TestUpstreamHeaders(t *testing.T){
 a:=&App{}
 r:=httptest.NewRequest("POST","https://hub.example/p/nas/webman/index",nil)
 r.Header.Set("Origin","https://hub.example")
 r.Header.Set("Referer","https://hub.example/p/nas/webman/index?secret=1")
 r.Header.Set("Cf-Access-Jwt-Assertion","token")
 r.Header.Set("X-Auth-Request-User","user")
 r.Header.Set("X-Forwarded-For","fake")
 r.Header.Set("X-Requested-With","XMLHttpRequest")
 h:=r.Header.Clone();u,_:=url.Parse("http://192.168.2.5:5000")
 a.adaptUpstreamHeaders(h,u,"/p/nas","auto",r)
 if h.Get("Origin")!="http://192.168.2.5:5000"||h.Get("Referer")!="http://192.168.2.5:5000/webman/index"{t.Fatal(h)}
 for _,k:=range []string{"Cf-Access-Jwt-Assertion","X-Auth-Request-User","X-Forwarded-For"}{if h.Get(k)!=""{t.Fatal("forwarded identity header",k)}}
 if h.Get("X-Requested-With")==""{t.Fatal("lost application header")}
 r.Header.Set("Referer","https://hub.example/api/config");h=r.Header.Clone();a.adaptUpstreamHeaders(h,u,"/p/nas","strip",r);if h.Get("Referer")!=""{t.Fatal("cross-service referrer")}
}
func TestAutoModeAndCrossOriginUpgrade(t *testing.T){
 s:=Service{ID: "nas", Name: "NAS", URL: "http://192.168.2.5:5000", Mode: "auto"}
 if e:=validate([]Service{s});e!=nil{t.Fatal(e)}
 a:=&App{services:[]Service{s},secure:true,origin:"https://hub.example"}
 r:=httptest.NewRequest("GET","https://hub.example/p/nas/ws",nil);r.Header.Set("Upgrade","websocket");r.Header.Set("Origin","https://evil.example")
 w:=httptest.NewRecorder();a.proxy(w,r);if w.Code!=http.StatusForbidden{t.Fatal(w.Code)}
}

func TestProxyDefaultPortNormalization(t *testing.T){
 a:=&App{}
 r:=httptest.NewRequest("POST","https://hub.example:443/p/nas/index",nil)
 r.Header.Set("Origin","https://HUB.example")
 r.Header.Set("Referer","https://hub.example/p/nas/index")
 h:=r.Header.Clone();u,_:=url.Parse("http://192.168.2.5:5000")
 a.adaptUpstreamHeaders(h,u,"/p/nas","strip",r)
 if h.Get("Origin")!="http://192.168.2.5:5000"||h.Get("Referer")!="http://192.168.2.5:5000/index"{t.Fatal(h)}
}

func TestProxyPathEscapeTrace(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json"),origin:"http://hub",services:[]Service{{ID: "nas", Name: "NAS", URL: "http://192.168.2.5:5000", Mode: "strip"}}}
 r:=httptest.NewRequest("POST","http://hub/webapi/auth.cgi?password=secret",nil);r.Header.Set("Referer","http://hub/p/nas/webman/index?token=private")
 a.proxyPathDiagnostic(r)
 es:=a.recentEvents();if len(es)!=1||es[0].Kind!="proxy_path_escape"||es[0].Service!="nas"||es[0].Detail!="request_left_service_prefix"{t.Fatal(es)}
}
