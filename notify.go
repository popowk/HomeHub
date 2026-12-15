package main

import (
 "bytes"
 "encoding/json"
 "fmt"
 "net/http"
 "net/url"
 "os"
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
 spoolDir string
 wake chan struct{}
 spoolMu sync.Mutex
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
 if !n.initSpool(){a.event("webhook_config_error","",0,0,"spool_unavailable");return nil}
 go n.loop();return n
}
func noticePayload(format string,v Notice)any{
 msg:=fmt.Sprintf("HomeHub | %s | %s | HTTP %d | %s",v.Service,v.State,v.Status,v.Time)
 switch format{case "dingtalk":return map[string]any{"msgtype":"text","text":map[string]string{"content":msg}}
 case "feishu":return map[string]any{"msg_type":"text","content":map[string]string{"text":msg}}}
 return v
}
func (n *Notifier) enqueue(v Notice)bool{
 if n.spoolDir!=""{return n.enqueueDurable(v)}
 select{case n.queue<-v:return true;default:n.mu.Lock();n.dropped++;n.mu.Unlock();return false}
}
func (n *Notifier) loop(){
 client:=&http.Client{Timeout:10*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
 if n.spoolDir!=""{n.durableLoop(client);return}
 for v:=range n.queue{
  ok,status,_:=n.deliver(client,v)
  n.recordDelivery(v,status,ok,"failed")
 }
}
func (n *Notifier) deliver(client *http.Client,v Notice)(bool,int,bool){
 b,_:=json.Marshal(noticePayload(n.format,v))
 req,e:=http.NewRequest("POST",n.endpoint,bytes.NewReader(b));if e!=nil{return false,0,false}
 req.Header.Set("Content-Type","application/json")
 resp,e:=client.Do(req);if e!=nil{return false,0,true}
 defer resp.Body.Close()
 status:=resp.StatusCode
 if status>=200&&status<300{
  if n.format=="json"{return true,status,false}
  var result struct{ErrCode *int `json:"errcode"`;Code *int `json:"code"`;StatusCode *int `json:"StatusCode"`}
  e=json.NewDecoder(http.MaxBytesReader(nil,resp.Body,64<<10)).Decode(&result)
  if e==nil{
   if n.format=="dingtalk"{return result.ErrCode!=nil&&*result.ErrCode==0,status,false}
   return (result.Code!=nil&&*result.Code==0)||(result.StatusCode!=nil&&*result.StatusCode==0),status,false
  }
  return false,status,false
 }
 return false,status,status==429||status>=500
}
func (n *Notifier) recordDelivery(v Notice,status int,ok bool,detail string){
 n.mu.Lock();if ok{n.sent++;detail="sent"}else{n.failed++};n.mu.Unlock()
 n.a.event("webhook_result",v.Service,status,0,detail)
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
 n:=a.notifier;pending:=n.pendingCount();n.mu.Lock();defer n.mu.Unlock()
 return map[string]any{"enabled":true,"format":n.format,"queued":pending,"sent":n.sent,"failed":n.failed,"dropped":n.dropped,"durable":n.spoolDir!=""}
}
func (a *App) testNotification(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 if a.notifier==nil{http.Error(w,"Webhook not configured",409);return}
 if !a.notifier.enqueue(Notice{"homehub","test",0,time.Now().UTC().Format(time.RFC3339)}){http.Error(w,"Webhook queue full",429);return}
 w.Header().Set("Content-Type","application/json");w.WriteHeader(202);fmt.Fprintln(w,"{\"queued\":true}")
}
