package main

import (
 "encoding/json"
 "io"
 "net/http"
 "os"
 "path/filepath"
)

func (m *DeviceMetrics) saveTargets(targets map[string]string)error{
 // Serialize disk writes and map replacement; the polling loop reads immutable maps.
 m.mu.Lock();defer m.mu.Unlock()
 f,e:=os.CreateTemp(filepath.Dir(m.a.file),".device-metrics-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if e=json.NewEncoder(f).Encode(targets);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e}
 if e=f.Close();e!=nil{return e}
 if e=os.Rename(f.Name(),filepath.Join(filepath.Dir(m.a.file),"device-metrics.json"));e!=nil{return e}
 m.targets=targets;m.generation++;m.snapshot=map[string]DeviceMetric{};m.snapshotServices=nil
 select{case m.wake<-struct{}{}:default:}
 return nil
}
func (a *App) deviceMetricsSettings(w http.ResponseWriter,r *http.Request){
 if a.metrics==nil{http.Error(w,"Metrics unavailable",503);return}
 m:=a.metrics
 w.Header().Set("Content-Type","application/json")
 if r.Method=="GET"{
  m.mu.RLock();defer m.mu.RUnlock()
  _=json.NewEncoder(w).Encode(m.targets);return
 }
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 r.Body=http.MaxBytesReader(w,r.Body,16384)
 raw,e:=io.ReadAll(r.Body);if e!=nil{http.Error(w,"Invalid metrics settings",400);return}
 targets,e:=parseMetricsTargets(string(raw));if e!=nil||len(raw)==0{http.Error(w,"Invalid metrics settings",400);return}
 a.mu.RLock()
 ids:=map[string]bool{}
 for _,s:=range a.services{ids[s.ID]=true}
 a.mu.RUnlock()
 for id:=range targets{if !ids[id]{http.Error(w,"Unknown service ID",400);return}}
 if e=m.saveTargets(targets);e!=nil{http.Error(w,"Unable to save metrics settings",500);return}
 a.event("metrics_settings_saved","",200,0,"")
 _=json.NewEncoder(w).Encode(targets)
}
