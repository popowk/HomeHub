package main

import (
 "bufio"
 "context"
 "encoding/json"
 "errors"
 "io"
 "math"
 "net"
 "net/http"
 "net/netip"
 "net/url"
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "sync"
 "time"
)

type DeviceMetric struct{
 ID string `json:"id"`
 State string `json:"state"`
 CheckedAt string `json:"checked_at,omitempty"`
 MemoryTotal *float64 `json:"memory_total_bytes,omitempty"`
 MemoryAvailable *float64 `json:"memory_available_bytes,omitempty"`
 RootSize *float64 `json:"root_size_bytes,omitempty"`
 RootAvailable *float64 `json:"root_available_bytes,omitempty"`
 Load1 *float64 `json:"load_1,omitempty"`
 CPUPercent *float64 `json:"cpu_percent,omitempty"`
 Uptime *float64 `json:"uptime_seconds,omitempty"`
}
type cpuSample struct{total,idle float64;cores int}
type DeviceMetrics struct{
 targets map[string]string
 a *App
 mu sync.RWMutex
 snapshot map[string]DeviceMetric
 previous map[string]cpuSample
 previousTargets map[string]string
 generation uint64
 wake chan struct{}
}
func parseMetricsTargets(raw string)(map[string]string,error){
 out:=map[string]string{}
 if raw==""{return out,nil}
 if len(raw)>16384||json.Unmarshal([]byte(raw),&out)!=nil||out==nil||len(out)>8{return nil,errors.New("invalid metrics targets")}
 for id,rawURL:=range out{
  u,e:=url.Parse(rawURL)
  if !idRE.MatchString(id)||len(rawURL)>1024||e!=nil||u.User!=nil||u.Fragment!=""||u.RawQuery!=""||u.ForceQuery||u.Path!="/metrics"||u.RawPath!=""||(u.Scheme!="http"&&u.Scheme!="https"){return nil,errors.New("invalid metrics target")}
  ip,e:=netip.ParseAddr(u.Hostname())
  if e!=nil||!ip.IsPrivate()||ip.Zone()!=""{return nil,errors.New("metrics target must be a private IP")}
 }
 return out,nil
}
func newDeviceMetrics(a *App)*DeviceMetrics{
 raw:=os.Getenv("HOMEHUB_METRICS_TARGETS")
 if a.file!=""{
  f,e:=os.Open(filepath.Join(filepath.Dir(a.file),"device-metrics.json"))
  if e==nil{b,err:=io.ReadAll(io.LimitReader(f,16385));f.Close();if err!=nil{raw="invalid"}else{raw=string(b)}}else if !os.IsNotExist(e){raw="invalid"}
 }
 targets,e:=parseMetricsTargets(raw)
 if e!=nil{a.event("device_metrics_config_error","",0,0,"invalid_config");targets=map[string]string{}}
 m:=&DeviceMetrics{targets:targets,a:a,snapshot:map[string]DeviceMetric{},previous:map[string]cpuSample{},previousTargets:map[string]string{},wake:make(chan struct{},1)}
 go m.loop();return m
}
func parseNodeMetrics(r io.Reader,id string,now time.Time)(DeviceMetric,cpuSample,error){
 v:=DeviceMetric{ID:id,State:"unsupported",CheckedAt:now.UTC().Format(time.RFC3339)}
 var sample cpuSample
 cores:=map[string]bool{}
 // Node exporter / Prometheus text format: only a fixed allowlist of numeric metrics.
 scanner:=bufio.NewScanner(io.LimitReader(r,1<<20))
 scanner.Buffer(make([]byte,4096),64<<10)
 for scanner.Scan(){
  line:=scanner.Text()
  if strings.HasPrefix(line,"#"){continue}
  // Standard exposition permits an optional timestamp after the value.
  // Find the separator after the label block, whose quoted labels can contain spaces.
  start:=0
  if i:=strings.LastIndexByte(line,'}');i>=0{start=i+1}
  pos:=strings.IndexAny(line[start:]," \t")
  if pos<0{continue}
  pos+=start
  name:=line[:pos];fields:=strings.Fields(line[pos:])
  if len(fields)<1||len(fields)>2{continue}
  n,e:=strconv.ParseFloat(fields[0],64)
  if e!=nil||math.IsNaN(n)||math.IsInf(n,0)||n<0{continue}
  switch name{
  case "node_memory_MemTotal_bytes":v.MemoryTotal=&n
  case "node_memory_MemAvailable_bytes":v.MemoryAvailable=&n
  case "node_load1":v.Load1=&n
  case "node_boot_time_seconds":u:=float64(now.Unix())-n;if u>=0{v.Uptime=&u}
  default:
   if strings.HasPrefix(name,"node_filesystem_size_bytes{")&&strings.Contains(name,"mountpoint=\"/\""){v.RootSize=&n}
   if strings.HasPrefix(name,"node_filesystem_avail_bytes{")&&strings.Contains(name,"mountpoint=\"/\""){v.RootAvailable=&n}
   if strings.HasPrefix(name,"node_cpu_seconds_total{"){
    // Exclude guest counters: included in user/nice by Linux.
    if strings.Contains(name,"mode=\"guest\"")||strings.Contains(name,"mode=\"guest_nice\""){continue}
    sample.total+=n
    if strings.Contains(name,"mode=\"idle\"")||strings.Contains(name,"mode=\"iowait\""){sample.idle+=n}
    if i:=strings.Index(name,"cpu=\"");i>=0{rest:=name[i+5:];if j:=strings.IndexByte(rest,'"');j>=0{cores[rest[:j]]=true}}
   }
  }
 }
 sample.cores=len(cores)
 if v.MemoryAvailable!=nil&&v.MemoryTotal!=nil&&*v.MemoryAvailable>*v.MemoryTotal{v.MemoryAvailable=nil}
 if v.RootAvailable!=nil&&v.RootSize!=nil&&*v.RootAvailable>*v.RootSize{v.RootAvailable=nil}
 if scanner.Err()!=nil{return v,sample,scanner.Err()}
 if v.MemoryTotal!=nil||v.RootSize!=nil||v.Load1!=nil||sample.cores>0||v.Uptime!=nil{v.State="ok"}
 return v,sample,nil
}
func cpuDelta(old,next cpuSample)*float64{
 if old.cores==0||old.cores!=next.cores||next.total<=old.total||next.idle<old.idle{return nil}
 total:=next.total-old.total;idle:=next.idle-old.idle
 if idle>total{return nil}
 v:=100*(total-idle)/total;return &v
}
func (m *DeviceMetrics) round(ctx context.Context){
 tr:=&http.Transport{Proxy:nil,DialContext:(&net.Dialer{Timeout:3*time.Second}).DialContext,TLSHandshakeTimeout:3*time.Second,DisableKeepAlives:true}
 defer tr.CloseIdleConnections()
 client:=&http.Client{Transport:tr,Timeout:5*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
 m.a.mu.RLock();services:=append([]Service(nil),m.a.services...);m.a.mu.RUnlock()
 m.mu.RLock();targets:=m.targets;gen:=m.generation;m.mu.RUnlock()
 if len(targets)==0{return}
 next:=map[string]DeviceMetric{}
 for id,endpoint:=range m.previousTargets{if targets[id]!=endpoint{delete(m.previous,id);delete(m.previousTargets,id)}}
 for _,s:=range services{
  endpoint,ok:=targets[s.ID];if !ok{continue}
  m.previousTargets[s.ID]=endpoint
  v:=DeviceMetric{ID:s.ID,State:"unreachable",CheckedAt:time.Now().UTC().Format(time.RFC3339)}
  // Trust is scoped to the exact HTTPS host and service ID.
  activeClient:=client
  if tlsConfig:=m.a.deviceTLS(s.ID,endpoint);tlsConfig!=nil{local:=tr.Clone();local.TLSClientConfig=tlsConfig;activeClient=&http.Client{Transport:local,Timeout:client.Timeout,CheckRedirect:client.CheckRedirect};defer local.CloseIdleConnections()}
  req,e:=http.NewRequestWithContext(ctx,"GET",endpoint,nil)
  if e==nil{
   resp,e:=activeClient.Do(req)
   if e==nil{
    if resp.StatusCode==200{
     parsed,cpu,e:=parseNodeMetrics(resp.Body,s.ID,time.Now())
     if e==nil{v=parsed;v.CPUPercent=cpuDelta(m.previous[s.ID],cpu);m.previous[s.ID]=cpu}
    }else{v.State="http_error"}
    resp.Body.Close()
   }
  }
  if v.State!="ok"{delete(m.previous,s.ID)}
  next[s.ID]=v
 }
 m.mu.Lock();if gen==m.generation{m.snapshot=next}else{m.previous=map[string]cpuSample{};m.previousTargets=map[string]string{}};m.mu.Unlock()
}
func (m *DeviceMetrics) loop(){
 for{m.round(context.Background());timer:=time.NewTimer(time.Minute);select{case <-timer.C:case <-m.wake:timer.Stop()}}
}
func (a *App) metricsSnapshot()map[string]DeviceMetric{
 out:=map[string]DeviceMetric{}
 if a.metrics==nil{return out}
 a.metrics.mu.RLock();defer a.metrics.mu.RUnlock()
 for k,v:=range a.metrics.snapshot{out[k]=v}
 return out
}
func (a *App) deviceMetrics(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 w.Header().Set("Content-Type","application/json")
 _=json.NewEncoder(w).Encode(a.metricsSnapshot())
}
