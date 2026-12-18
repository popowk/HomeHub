package main
import("net/url";"net/http/httptest";"testing")
func TestProxyCookieNamespace(t *testing.T){
 n:=encodeServiceCookie("nas","session")
 if v,ok:=decodeServiceCookie("nas",n);!ok||v!="session"{t.Fatal(v,ok)}
 if _,ok:=decodeServiceCookie("ikuai",n);ok{t.Fatal("cross-service cookie")}
 if _,ok:=decodeServiceCookie("nas",cookieName);ok{t.Fatal("hub cookie")}
 if got:=proxyCookiePath("/p/nas","strip","/webman/");got!="/p/nas/webman/"{t.Fatal(got)}
 if got:=proxyCookiePath("/p/nas","prefix","/p/nas/webman");got!="/p/nas/webman"{t.Fatal(got)}
}
func TestProxyRedirect(t *testing.T){
 target,_:=url.Parse("http://192.168.2.5:5000")
 req,_:=url.Parse("http://192.168.2.5:5000/webman/index")
 for _,tc:=range []struct{in,want string}{
  {"/webman/login?next=1","/p/nas/webman/login?next=1"},
  {"../login","/p/nas/login"},
  {"../../../login","/p/nas/login"},
  {"http://192.168.2.5:5000/","/p/nas/"},
  {"?next=1","/p/nas/webman/index?next=1"},
  {"/%2e%2e/login","/p/nas/login"},
 }{got,e:=rewriteLocation(tc.in,target,req,"/p/nas","strip");if e!=nil||got!=tc.want{t.Fatalf("%s => %s %v; want %s",tc.in,got,e,tc.want)}}
 for _,v:=range []string{"//evil.example/login","https://192.168.2.5:5000/","javascript:alert(1)","http://user@192.168.2.5:5000/"}{if _,e:=rewriteLocation(v,target,req,"/p/nas","strip");e==nil{t.Fatalf("accepted %s",v)}}
}
func TestWorkerBlocked(t *testing.T){
 r:=httptest.NewRequest("GET","http://hub/p/nas/worker.js",nil);r.Header.Set("Sec-Fetch-Dest","serviceworker");if !isProxyWorker(r){t.Fatal("worker allowed")}
}
