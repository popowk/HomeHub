package main
import("testing";"encoding/json";"strings";"net/http/httptest";"time")
func TestNoticeFormats(t *testing.T){
 v:=Notice{Service: "nas", State: "unreachable", Status: 0, Time: "2026-01-01T00:00:00Z"}
 for _,format:=range []string{"json","dingtalk","feishu"}{b,e:=json.Marshal(noticePayload(format,v));if e!=nil||!strings.Contains(string(b),"nas"){t.Fatal(format,e)}}
 a:=&App{}
 w:=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("POST","http://hub/api/notify/test",nil));if w.Code==200||w.Code==202{t.Fatal("unauthorized")}
 n:=&Notifier{queue:make(chan Notice,1)};if !n.enqueue(v)||n.enqueue(v)||n.dropped!=1{t.Fatal("queue bound")}
 a.notifier=n
 <-n.queue
 s:=Service{ID: "nas", Name: "NAS", URL: "http://192.168.2.5", Mode: "direct", Group: "Network"}
 m:=monitorEntry{s,Probe{Error:"timeout"},time.Now().Format(time.RFC3339)}
 a.notifyRound(map[string]monitorEntry{"nas":m})
 if len(n.queue)!=1{t.Fatal("missing outage")}
 <-n.queue
 a.notifyRound(map[string]monitorEntry{"nas":m})
 if len(n.queue)!=0{t.Fatal("duplicate outage")}
}
