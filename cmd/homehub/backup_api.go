package main

import (
 "encoding/json"
 "io"
 "net/http"
 "os"
 "path/filepath"
 "regexp"
 "sort"
 "strings"
 "time"
)

var backupNameRE=regexp.MustCompile("^\\d{8}T\\d{6}\\.\\d{9}-services\\.json$")
type backupInfo struct {
 ID string `json:"id"`
 CreatedAt string `json:"created_at"`
 Size int64 `json:"size"`
}
func (a *App) listBackups(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 a.mu.RLock();defer a.mu.RUnlock()
 entries,e:=os.ReadDir(a.backupDir())
 if e!=nil&&!os.IsNotExist(e){http.Error(w,"Unable to list backups",500);return}
 out:=make([]backupInfo,0,5)
 for _,entry:=range entries{
  name:=entry.Name()
  if !backupNameRE.MatchString(name)||!entry.Type().IsRegular(){continue}
  info,e:=entry.Info();if e!=nil||info.Size()>128<<10{continue}
  ts,e:=time.Parse("20060102T150405.000000000",strings.TrimSuffix(name,"-services.json"));if e!=nil{continue}
  out=append(out,backupInfo{name,ts.UTC().Format(time.RFC3339Nano),info.Size()})
 }
 sort.Slice(out,func(i,j int)bool{return out[i].ID>out[j].ID})
 if len(out)>5{out=out[:5]}
 w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(out)
}
func (a *App) readBackup(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"{http.Error(w,"Method not allowed",405);return}
 id:=r.URL.Query().Get("id")
 if !backupNameRE.MatchString(id){http.Error(w,"Invalid backup ID",400);return}
 a.mu.RLock();defer a.mu.RUnlock()
 name:=filepath.Join(a.backupDir(),id)
 info,e:=os.Lstat(name)
 if e!=nil||!info.Mode().IsRegular()||info.Size()>128<<10{http.NotFound(w,r);return}
 f,e:=os.Open(name);if e!=nil{http.NotFound(w,r);return};defer f.Close()
 d:=json.NewDecoder(io.LimitReader(f,128<<10))
 var ss []Service
 if d.Decode(&ss)!=nil||ss==nil||validate(ss)!=nil{http.Error(w,"Invalid backup",422);return}
 var trailing any;if d.Decode(&trailing)!=io.EOF{http.Error(w,"Invalid backup",422);return}
 w.Header().Set("Content-Type","application/json");_ = json.NewEncoder(w).Encode(ss)
}
