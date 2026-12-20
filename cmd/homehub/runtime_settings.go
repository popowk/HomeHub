package main

import (
 "encoding/json"
 "errors"
 "io"
 "net/http"
 "os"
 "path/filepath"
 "runtime"
 "strconv"
 "strings"
 "syscall"
 "time"
)

type RuntimeConfig struct {
 MonitorEnabled bool `json:"monitor_enabled"`
 MonitorSeconds int `json:"monitor_seconds"`
 VerboseProxy bool `json:"verbose_proxy"`
 LogDays int `json:"log_days"`
}
func defaultRuntime()RuntimeConfig{return RuntimeConfig{MonitorEnabled:true,MonitorSeconds:60,LogDays:7}}
func (c RuntimeConfig) valid()bool{return c.MonitorSeconds>=30&&c.MonitorSeconds<=3600&&c.LogDays>=1&&c.LogDays<=30}
func (a *App) getRuntimeConfig()RuntimeConfig{
 a.runtimeMu.RLock();defer a.runtimeMu.RUnlock()
 if !a.runtimeReady{return defaultRuntime()}
 return a.runtimeConfig
}
func (a *App) runtimePath()string{return filepath.Join(filepath.Dir(a.file),"runtime.json")}
func (a *App) loadRuntime()error{
 b,e:=os.ReadFile(a.runtimePath())
 if os.IsNotExist(e){return nil}
 if e!=nil{return e}
 c:=RuntimeConfig{LogDays:defaultRuntime().LogDays}
 if e=json.Unmarshal(b,&c);e!=nil||!c.valid(){return errors.New("invalid runtime settings")}
 a.runtimeMu.Lock();a.runtimeConfig=c;a.runtimeReady=true;a.runtimeMu.Unlock();return nil
}
func (a *App) saveRuntime(c RuntimeConfig)error{
 if !c.valid(){return errors.New("invalid monitor interval or log retention")}
 a.runtimeMu.Lock();defer a.runtimeMu.Unlock()
 return a.saveRuntimeLocked(c)
}
func (a *App) saveRuntimeLocked(c RuntimeConfig)error{
 next,err:=json.Marshal(c);if err!=nil{return err}
 if err=a.beforeChange("runtime",next);err!=nil{return err}
 f,e:=os.CreateTemp(filepath.Dir(a.file),".runtime-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if e=json.NewEncoder(f).Encode(c);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e}
 if e=f.Close();e!=nil{return e}
 if e=os.Rename(f.Name(),a.runtimePath());e!=nil{return e}
 changed:=!a.runtimeReady||a.runtimeConfig.MonitorEnabled!=c.MonitorEnabled||a.runtimeConfig.MonitorSeconds!=c.MonitorSeconds
 a.runtimeConfig=c;a.runtimeReady=true;if changed{a.wakeMonitor()};return nil
}
func (a *App) runtimeSettings(w http.ResponseWriter,r *http.Request){
 w.Header().Set("Content-Type","application/json")
 if r.Method=="GET"{_=json.NewEncoder(w).Encode(a.getRuntimeConfig());return}
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 r.Body=http.MaxBytesReader(w,r.Body,4096)
 d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
 previous:=a.getRuntimeConfig().LogDays
 c:=RuntimeConfig{LogDays:previous}
 if d.Decode(&c)!=nil||!c.valid(){http.Error(w,"Invalid settings",400);return}
 var trailing any;if d.Decode(&trailing)!=io.EOF{http.Error(w,"Invalid settings",400);return}
 if e:=a.saveRuntime(c);e!=nil{http.Error(w,"Unable to save settings",500);return}
 if c.LogDays<previous{a.pruneDiagnostics(time.Now())}
 a.event("runtime_settings_saved","",200,0,"")
 _=json.NewEncoder(w).Encode(c)
}
type ProxyCounter struct{
 Requests uint64 `json:"requests"`
 HTTP4xx uint64 `json:"http_4xx"`
 HTTP5xx uint64 `json:"http_5xx"`
 TransportErrors uint64 `json:"transport_errors"`
 LastStatus int `json:"last_status"`
 LastDurationMS int64 `json:"last_duration_ms"`
 LastAt string `json:"last_at"`
}
func (a *App) recordProxy(id string,status int,d time.Duration,transport bool){
 a.proxyMu.Lock();defer a.proxyMu.Unlock()
 if a.proxyStats==nil{a.proxyStats=make(map[string]ProxyCounter)}
 if _,ok:=a.proxyStats[id];!ok&&len(a.proxyStats)>=128{return}
 x:=a.proxyStats[id];x.Requests++
 if status>=400&&status<500{x.HTTP4xx++}
 if status>=500{x.HTTP5xx++}
 if transport{x.TransportErrors++}
 x.LastStatus=status;x.LastDurationMS=d.Milliseconds();x.LastAt=time.Now().UTC().Format(time.RFC3339)
 a.proxyStats[id]=x
}
func (a *App) proxySnapshot()map[string]ProxyCounter{
 a.mu.RLock();ss:=append([]Service(nil),a.services...);a.mu.RUnlock()
 a.proxyMu.Lock();defer a.proxyMu.Unlock()
 out:=make(map[string]ProxyCounter,len(ss))
 for _,s:=range ss{if x,ok:=a.proxyStats[s.ID];ok{out[s.ID]=x}}
 return out
}
func readUintFile(path string)(uint64,bool){
 b,e:=os.ReadFile(path);if e!=nil||len(b)>128{return 0,false}
 n,e:=strconv.ParseUint(strings.TrimSpace(string(b)),10,64);return n,e==nil
}
func parseRSS(s string)(uint64,bool){
 for _,line:=range strings.Split(s,"\n"){
  fields:=strings.Fields(line)
  if len(fields)==3&&fields[0]=="VmRSS:"&&fields[2]=="kB"{
   n,e:=strconv.ParseUint(fields[1],10,64);if e==nil{return n*1024,true}
  }
 }
 return 0,false
}
func (a *App) resourceSnapshot()map[string]any{
 var m runtime.MemStats;runtime.ReadMemStats(&m)
 out:=map[string]any{"scope":"homehub_container","uptime_seconds":int64(time.Since(startedAt).Seconds()),"heap_bytes":m.HeapAlloc,"go_memory_bytes":m.Sys,"goroutines":runtime.NumGoroutine(),"logical_cpu_available":runtime.NumCPU()}
 var usage syscall.Rusage
 if syscall.Getrusage(syscall.RUSAGE_SELF,&usage)==nil{out["process_cpu_seconds"]=float64(usage.Utime.Sec+usage.Stime.Sec)+float64(usage.Utime.Usec+usage.Stime.Usec)/1e6}
 if b,e:=os.ReadFile("/proc/self/status");e==nil{if n,ok:=parseRSS(string(b));ok{out["process_rss_bytes"]=n}}
 if n,ok:=readUintFile("/sys/fs/cgroup/memory.current");ok{out["container_memory_bytes"]=n}else if n,ok:=readUintFile("/sys/fs/cgroup/memory/memory.usage_in_bytes");ok{out["container_memory_bytes"]=n}
 if n,ok:=readUintFile("/sys/fs/cgroup/memory.max");ok{out["container_memory_limit_bytes"]=n}else if n,ok:=readUintFile("/sys/fs/cgroup/memory/memory.limit_in_bytes");ok&&n<1<<60{out["container_memory_limit_bytes"]=n}
 if a.file!=""{var fs syscall.Statfs_t;if syscall.Statfs(filepath.Dir(a.file),&fs)==nil{out["data_filesystem_total_bytes"]=uint64(fs.Blocks)*uint64(fs.Bsize);out["data_filesystem_free_bytes"]=uint64(fs.Bavail)*uint64(fs.Bsize)}}
 return out
}
func (a *App) resources(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 w.Header().Set("Content-Type","application/json")
 _=json.NewEncoder(w).Encode(a.resourceSnapshot())
}
