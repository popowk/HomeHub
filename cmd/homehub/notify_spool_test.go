package main
import("net/http";"net/http/httptest";"path/filepath";"testing";"time")
func TestDurableQueueRestart(t *testing.T){
 dir:=t.TempDir();a:=&App{file:filepath.Join(dir,"services.json")}
 server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(200)}));defer server.Close()
 n:=&Notifier{a:a,endpoint:server.URL,format:"json"};if !n.initSpool(){t.Fatal("init")}
 v:=Notice{Service: "nas", State: "unreachable", Status: 0, Time: time.Now().UTC().Format(time.RFC3339)}
 if !n.enqueue(v)||n.pendingCount()!=1{t.Fatal("persist")}
 m:=&Notifier{a:a,endpoint:server.URL,format:"json"};if !m.initSpool()||m.pendingCount()!=1{t.Fatal("restart lost queue")}
 m.drain(server.Client());if m.pendingCount()!=0||m.sent!=1{t.Fatal("delivery",m.pendingCount(),m.sent)}
}
func TestDurableRetry(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json")}
 server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(503)}));defer server.Close()
 n:=&Notifier{a:a,endpoint:server.URL,format:"json"};if !n.initSpool(){t.Fatal("init")}
 if !n.enqueue(Notice{Service: "nas", State: "unreachable", Status: 0, Time: time.Now().UTC().Format(time.RFC3339)}){t.Fatal("enqueue")}
 n.drain(server.Client())
 paths:=n.spoolFiles();if len(paths)!=1{t.Fatal("lost retry")}
 v,e:=readNotice(paths[0]);if e!=nil||v.Attempts!=1||v.Next<=time.Now().Unix(){t.Fatal(v,e)}
 m:=&Notifier{a:a,endpoint:server.URL+"/other",format:"json"};if !m.initSpool()||m.pendingCount()!=0{t.Fatal("wrong endpoint replay")}
}
