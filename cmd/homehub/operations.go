package main

import (
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "net/netip"
 "os"
 "path/filepath"
 "strings"
 "sync"
 "time"
)

type monitorEntry struct {
 Target Service
 Result Probe
 CheckedAt string
}
type serviceState struct {
 ID string `json:"id"`
 State string `json:"state"`
 Probe Probe `json:"probe"`
 CheckedAt string `json:"checked_at,omitempty"`
}
func probeState(p Probe)string{
 if p.Error!=""{return "unreachable"}
 if p.Status>=500||p.Status==429{return "degraded"}
 if p.Status>=400{return "restricted"}
 if p.Status>=200&&p.Status<400{return "reachable"}
 return "unknown"
}
func (a *App) monitorSnapshot() []serviceState{
 ss:=a.serviceSnapshot()
 return a.statusForServices(ss)
}
func (a *App) statusForServices(ss []Service) []serviceState{
 enabled:=a.getRuntimeConfig().MonitorEnabled
 a.monitorMu.RLock();defer a.monitorMu.RUnlock()
 out:=make([]serviceState,0,len(ss))
 for _,s:=range ss{
  x:=serviceState{ID:s.ID,State:"unknown",Probe:Probe{Service:s.ID}}
  if !enabled{x.State="disabled";out=append(out,x);continue}
  if m,ok:=a.monitor[s.ID];ok&&m.Target==s{
   x.State=probeState(m.Result);x.Probe=m.Result;x.CheckedAt=m.CheckedAt
  }
  out=append(out,x)
 }
 return out
}
func (a *App) wakeMonitor(){
 a.monitorMu.Lock();a.monitorGeneration++;a.monitorMu.Unlock()
 select{case a.monitorWake<-struct{}{}:default:}
}
func (a *App) monitorRound(ctx context.Context){
 a.mu.RLock();ss:=append([]Service(nil),a.services...)
 a.monitorMu.RLock();gen:=a.monitorGeneration;a.monitorMu.RUnlock()
 a.mu.RUnlock()
 next:=make(map[string]monitorEntry,len(ss))
 sources:=make(map[string]netip.Addr,len(ss))
 jobs:=make(chan Service)
 var mu sync.Mutex;var wg sync.WaitGroup
 for i:=0;i<4;i++{
  wg.Add(1);go func(){defer wg.Done()
   for s:=range jobs{
    if ctx.Err()!=nil{return}
    observed:=&probeSource{}
    p:=runProbeObserved(ctx,s,false,a.devicePageTLS(s),observed)
    mu.Lock()
    if obs:=observed.Load();obs!=nil && obs.src.IsValid() && !obs.src.IsUnspecified(){sources[s.ID]=obs.src}
    next[s.ID]=monitorEntry{s,p,time.Now().UTC().Format(time.RFC3339)};mu.Unlock()
   }
  }()
 }
 func(){defer close(jobs);for _,s:=range ss{select{case jobs<-s:case <-ctx.Done():return}}}()
 wg.Wait()
 if ctx.Err()!=nil{return}
 a.monitorMu.Lock();if gen!=a.monitorGeneration{a.monitorMu.Unlock();return};old:=a.monitor
 summarizeTCPPaths(next,old,sources)
 a.monitor=next;a.monitorMu.Unlock()
 a.notifyRound(next)
 for id,m:=range next{
  before,ok:=old[id]
  if !ok||before.Target!=m.Target||probeState(before.Result)!=probeState(m.Result)||before.Result.Error!=m.Result.Error||before.Result.Status!=m.Result.Status{
   detail:=probeState(m.Result)+":"+m.Result.Error
   if m.Result.ErrorStage!=""{detail+=";stage="+m.Result.ErrorStage}
   if m.Result.TCPResult!=""{detail+=";tcp="+m.Result.TCPResult}
   a.event("monitor_state",id,m.Result.Status,time.Duration(m.Result.DurationMS)*time.Millisecond,detail+m.Result.TCPConnect.logDetail())
  }else if detail:=m.Result.TCPConnect.logDetail();detail!=""&&detail!=before.Result.TCPConnect.logDetail(){
   a.event("monitor_tcp_evidence",id,0,time.Duration(m.Result.DurationMS)*time.Millisecond,"timeout"+detail)
  }
 }
}
func (a *App) monitorLoop(){
 for{
  // Max 4 concurrent requests; no overlapping rounds. Large configurations may
  // take longer than one minute; the interval starts after each round.
  config:=a.getRuntimeConfig()
  if config.MonitorEnabled{ctx,cancel:=context.WithTimeout(context.Background(),150*time.Second);a.monitorRound(ctx);cancel()}
  // An explicit configuration change wakes the loop without periodic
  // five-second polling. A buffered signal also survives an active round.
  timer:=time.NewTimer(time.Duration(a.getRuntimeConfig().MonitorSeconds)*time.Second)
  select{case <-timer.C:case <-a.monitorWake:timer.Stop()}
 }
}
func (a *App) serviceStatus(w http.ResponseWriter,r *http.Request){
 if !requireGet(w,r){return}
 w.Header().Set("Content-Type","application/json")
 if r.Header.Get("X-HomeHub-View")!="hub"{
  w.Header().Add("Vary","X-HomeHub-View")
  _=json.NewEncoder(w).Encode(a.monitorSnapshot())
  return
 }
 a.mu.RLock()
 snapshot:=map[string]any{"device_status":a.statusForServices(a.services),"device_metrics":a.metricsSnapshotLocked()}
 a.mu.RUnlock()
 data,err:=json.Marshal(snapshot)
 if err!=nil{http.Error(w,"状态生成失败",500);return}
 // The same snapshot can be sent as JSON or gzip. Check it before compressing.
 tag:="W/\""+contentRevision(data)+"\""
 w.Header().Set("ETag",tag)
 if r.Header.Get("If-None-Match")==tag{
  w.Header().Add("Vary","Accept-Encoding, X-HomeHub-View")
  w.WriteHeader(http.StatusNotModified)
  return
 }
 writeHubResponse(w,r,append(data,'\n'))
}
func (a *App) backupDir()string{return a.dataPath("backups")}
func (a *App) backupCount()int{
 if a.file==""{return 0}
 rows,_:=a.snapshots("global")
 return len(rows)
}
func (a *App) exportConfig(w http.ResponseWriter,r *http.Request){
 if !requireGet(w,r){return}
 a.mu.RLock();defer a.mu.RUnlock()
 w.Header().Set("Content-Type","application/json")
 w.Header().Set("Content-Disposition","attachment; filename=homehub-services.json")
 enc:=json.NewEncoder(w);enc.SetIndent("","  ");_=enc.Encode(a.services)
}
func (a *App) manualUpdateSupported()bool{
 if a.file==""{return false}
 b,e:=os.ReadFile(filepath.Join(a.dataPath("update"), "manual-capable"));return e==nil&&strings.TrimSpace(string(b))=="1"
}
func (a *App) requestUpdate(w http.ResponseWriter,r *http.Request){
 if !a.requirePost(w,r){return}
 if !a.manualUpdateSupported(){http.Error(w,"Online updater unavailable",409);return}
 dir:=a.dataPath("update")
 f,e:=os.OpenFile(filepath.Join(dir,"request"),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if e==nil{e=f.Close()}else if errors.Is(e,os.ErrExist){e=nil}
 if e!=nil{http.Error(w,"Unable to queue update",500);return}
 a.event("update_requested","",202,0,"manual")
 w.Header().Set("Content-Type","application/json");w.WriteHeader(202);fmt.Fprintln(w,"{\"queued\":true}")
}
