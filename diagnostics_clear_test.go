package main

import (
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "testing"
 "time"
)

func TestClearDiagnostics(t *testing.T){
 dir:=t.TempDir()
 a:=&App{file:filepath.Join(dir,"services.json"),origin:"http://hub",key:[]byte("fixture-key")}
 for _,name:=range []string{"services.json","runtime.json","session-state.json","diagnostics.jsonl.1"}{
  if err:=os.WriteFile(filepath.Join(dir,name),[]byte("fixture"),0600);err!=nil{t.Fatal(err)}
 }
 a.event("test","",0,0,"")
 until:=time.Now().Add(time.Hour).UTC().Truncate(time.Second)
 a.addSession("clear-test",until);token:=until.Format(time.RFC3339)+".clear-test"
 c:=&http.Cookie{Name:cookieName,Value:token+"."+a.sign(token)}
 request:=func(method,origin string,authenticated bool)*httptest.ResponseRecorder{
  r:=httptest.NewRequest(method,"http://hub/api/diagnostics/clear",nil)
  if origin!=""{r.Header.Set("Origin",origin)}
  if authenticated{r.AddCookie(c)}
  w:=httptest.NewRecorder();a.ServeHTTP(w,r);return w
 }
 if w:=request("POST","http://hub",false);w.Code!=401{t.Fatal(w.Code)}
 if w:=request("POST","http://evil",true);w.Code!=403{t.Fatal(w.Code)}
 if w:=request("GET","",true);w.Code!=405{t.Fatal(w.Code)}
 if len(a.recentEvents())==0{t.Fatal("history prematurely cleared")}
 if w:=request("POST","http://hub",true);w.Code!=200{t.Fatal(w.Code,w.Body.String())}
 if len(a.recentEvents())!=0{t.Fatal("history remains")}
 for _,name:=range []string{"diagnostics.jsonl","diagnostics.jsonl.1"}{if _,err:=os.Stat(filepath.Join(dir,name));!os.IsNotExist(err){t.Fatal(name,err)}}
 for _,name:=range []string{"services.json","runtime.json","session-state.json"}{if b,err:=os.ReadFile(filepath.Join(dir,name));err!=nil||string(b)!="fixture"{t.Fatal(name,err)}}
 if w:=request("POST","http://hub",true);w.Code!=200{t.Fatal("not idempotent",w.Code)}
 a.event("after_clear","",0,0,"")
 if es:=a.recentEvents();len(es)!=1||es[0].Kind!="after_clear"{t.Fatal(es)}
}
