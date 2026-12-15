package main

import (
 "bytes"
 "encoding/json"
 "fmt"
 "net/http"
 "net/url"
 "os"
 "strings"
 "sync"
 "time"
)

type Notice struct{
 Service string `json:"service"`
 State string `json:"state"`
 Status int `json:"status"`
 Time string `json:"time"`
}
type Notifier struct{
 a *App
 endpoint string
 format string
 queue chan Notice
 mu sync.Mutex
 sent,failed,dropped uint64
}
func newNotifier(a *App)*Notifier{
 raw:=os.Getenv("HOMEHUB_WEBHOOK_URL")
 if raw==""{return nil}
 u,e:=url.Parse(raw)
 if e!=nil||u.Scheme!="https"||u.Hostname()==""||u.User!=nil||u.Fragment!=""{a.event("webhook_config_error","",0,0,"invalid_endpoint");return nil}
 format:=os.Getenv("HOMEHUB_WEBHOOK_FORMAT")
 if format==""{format="json"}
 if format!="json"&&format!="dingtalk"&&format!="feishu"{a.event("webhook_config_error","",0,0,"invalid_format");return nil}
 n:=&Notifier{a:a,endpoint:u.String(),format:format,queue:make(chan Notice,32)}
 go n.loop();return n
}
func noticePayload(format string,v Notice)any{
 msg:=fmt.Sprintf("HomeHub | %s | %s | HTTP %d | %s",v.Service,v.State,v.Status,v.Time)
 switch format{case "dingtalk":return map[string]any{"msgtype":"text","text":map[string]string{"content":msg}}
 case "feishu":return map[string]any{"msg_type":"text","content":map[string]string{"text":msg}}}
 return v
}
func (n *Notifier) enqueue(v Notice)bool{
 select{case n.queue<-v:return true;default:n.mu.Lock();n.dropped++;n.mu.Unlock();return false}
}
func (n *Notifier) loop(){
 client:=&http.Client{Timeout:10*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
 for v:=range n.queue{
  b,_:=json.Marshal(noticePayload(n.format,v))
  ok:=false;status:=0
  // Retry only transient network/server errors, never redirect or leak endpoint.
  for i:=0;i<2;i++{
   if i>0{time.Sleep(2*time.Second)}
   req,e:=http.NewRequest("POST",n.endpoint,bytes.NewReader(b));if e!=nil{break}
   req.Header.Set("Content-Type","application/json")
   resp,e:=client.Do(req)
   if e!=nil{continue}
   status=resp.StatusCode
   var result struct{ErrCode *int `json:"errcode"`;Code *int `json:"code"`;StatusCode *int `json:"StatusCode"`}
   if status>=200&&status<300{
    if n.format=="json"{ok=true}else{
     e=json.NewDecoder(http.MaxBytesReader(nil,resp.Body,64<<10)).Decode(&result)
     if e==nil{if n.format=="dingtalk"{ok=result.ErrCode!=nil&&*result.ErrCode==0}else{ok=(result.Code!=nil&&*result.Code==0)||(result.StatusCode!=nil&&*result.StatusCode==0)}}
    }
   }
   resp.Body.Close()
   if ok||status<500&&status!=429{break}
  }
  n.mu.Lock();if ok{n.sent++}else{n.failed++};n.mu.Unlock()
  detail:="failed";if ok{detail="sent"}
  n.a.event("webhook_result",v.Service,status,0,detail)
 }
}
func (a *App) notifyTransition(id string,before monitorEntry,exists bool,next monitorEntry){
 if a.notifier==nil{return}
 state:=probeState(next.Result)
 old:=probeState(before.Result)
 bad:=func(s string)bool{return s=="degraded"||s=="unreachable"}
 if exists&&before.Target==next.Target&&old==state{return}
 if !bad(state)&&!(exists&&before.Target==next.Target&&bad(old)&&state=="reachable"){return}
 a.notifier.enqueue(Notice{id,state,next.Result.Status,time.Now().UTC().Format(time.RFC3339)})
}
func (a *App) notificationSummary()map[string]any{
 if a.notifier==nil{return map[string]any{"enabled":false}}
 n:=a.notifier;n.mu.Lock();defer n.mu.Unlock()
 return map[string]any{"enabled":true,"format":n.format,"queued":len(n.queue),"sent":n.sent,"failed":n.failed,"dropped":n.dropped}
}
func (a *App) testNotification(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 if a.notifier==nil{http.Error(w,"Webhook not configured",409);return}
 if !a.notifier.enqueue(Notice{"homehub","test",0,time.Now().UTC().Format(time.RFC3339)}){http.Error(w,"Webhook queue full",429);return}
 w.Header().Set("Content-Type","application/json");w.WriteHeader(202);fmt.Fprintln(w,"{\"queued\":true}")
}
