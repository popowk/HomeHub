package main
import("context";"net/http";"net/http/httptest";"testing";"time")
func TestProxySessionCancellation(t *testing.T){
 a:=&App{key:[]byte("test-key")}
 until:=time.Now().Add(time.Hour).UTC().Truncate(time.Second)
 for _,id:=range []string{"one","two"}{if !a.addSession(id,until){t.Fatal("add")}}
 req:=func(id string)*http.Request{
  r:=httptest.NewRequest("GET","http://hub/p/nas/",nil)
  token:=until.Format(time.RFC3339)+"."+id
  r.AddCookie(&http.Cookie{Name:cookieName,Value:token+"."+a.sign(token)})
  return r
 }
 x,done,ok:=a.bindProxySession(req("one"));defer done();if !ok{t.Fatal("bind")}
 y,done2,ok:=a.bindProxySession(req("two"));defer done2();if !ok{t.Fatal("bind")}
 a.revokeSession(req("one"))
 select{case <-x.Context().Done():case <-time.After(time.Second):t.Fatal("not cancelled")}
 if y.Context().Err()!=nil{t.Fatal("unrelated session cancelled")}
 if _,done,ok:=a.bindProxySession(req("one"));ok{done();t.Fatal("revoked session accepted")}
 a.revokeAllSessions()
 select{case <-y.Context().Done():case <-time.After(time.Second):t.Fatal("all not cancelled")}
}
func TestProxySessionRequestContext(t *testing.T){
 a:=&App{key:[]byte("test-key")}
 until:=time.Now().Add(time.Hour).UTC().Truncate(time.Second);a.addSession("one",until)
 r:=httptest.NewRequest("GET","http://hub/p/nas/",nil);token:=until.Format(time.RFC3339)+".one";r.AddCookie(&http.Cookie{Name:cookieName,Value:token+"."+a.sign(token)})
 ctx,cancel:=context.WithCancel(r.Context());x,done,ok:=a.bindProxySession(r.WithContext(ctx));defer done();if !ok{t.Fatal("bind")}
 cancel();select{case <-x.Context().Done():case <-time.After(time.Second):t.Fatal("request context lost")}
}
