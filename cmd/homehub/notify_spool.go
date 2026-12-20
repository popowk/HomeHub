package main

import (
 "crypto/rand"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "io"
 "net/http"
 "os"
 "path/filepath"
 "regexp"
 "sort"
 "time"
)

const maxNotices=64
const maxNoticeAge=24*time.Hour
var noticeFileRE=regexp.MustCompile("^[0-9]{20}-[a-f0-9]{16}\\.json$")
type queuedNotice struct{
 Notice Notice `json:"notice"`
 Created int64 `json:"created"`
 Next int64 `json:"next"`
 Attempts int `json:"attempts"`
}
func (n *Notifier) initSpool()bool{
 if n.a.file==""{return false}
 // Bind queue to endpoint+format, so changing destination never sends old notices
 // to an unrelated webhook. Other old endpoint queues are not replayed.
 sum:=sha256.Sum256([]byte(n.format+"\x00"+n.endpoint))
 root:=filepath.Join(filepath.Dir(n.a.file),"webhook-queue")
 if e:=os.MkdirAll(root,0700);e!=nil{return false}
 n.spoolDir=filepath.Join(root,hex.EncodeToString(sum[:16]))
 if e:=os.MkdirAll(n.spoolDir,0700);e!=nil{n.spoolDir="";return false}
 n.wake=make(chan struct{},1)
 // Prune expired queues for inactive endpoints without sending their contents.
 if dirs,e:=os.ReadDir(root);e==nil{for _,d:=range dirs{if !d.IsDir()||d.Name()==filepath.Base(n.spoolDir){continue};dir:=filepath.Join(root,d.Name());if info,e:=d.Info();e==nil&&time.Since(info.ModTime())>maxNoticeAge{_ = os.RemoveAll(dir)}}}
 return true
}
func (n *Notifier) spoolFiles()[]string{
 entries,e:=os.ReadDir(n.spoolDir);if e!=nil{return nil}
 out:=[]string{}
 for _,v:=range entries{if v.Type().IsRegular()&&noticeFileRE.MatchString(v.Name()){out=append(out,filepath.Join(n.spoolDir,v.Name()))}}
 sort.Strings(out);return out
}
func (n *Notifier) pendingCount()int{
 if n.spoolDir==""{return len(n.queue)}
 n.spoolMu.Lock();defer n.spoolMu.Unlock()
 return len(n.spoolFiles())
}
func writeNotice(path string,v queuedNotice)error{
 f,e:=os.CreateTemp(filepath.Dir(path),".notice-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if e=json.NewEncoder(f).Encode(v);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e}
 if e=f.Close();e!=nil{return e}
 return os.Rename(f.Name(),path)
}
func readNotice(path string)(queuedNotice,error){
 var v queuedNotice
 f,e:=os.Open(path);if e!=nil{return v,e};defer f.Close()
 e=json.NewDecoder(io.LimitReader(f,4096)).Decode(&v)
 return v,e
}
func (n *Notifier) enqueueDurable(v Notice)bool{
 n.spoolMu.Lock();defer n.spoolMu.Unlock()
 var id [8]byte
 ok:=len(n.spoolFiles())<maxNotices
 if ok{_,e:=rand.Read(id[:]);ok=e==nil}
 if ok{
  now:=time.Now()
  name:=now.UTC().Format("20060102150405")+now.UTC().Format(".000000")[1:]+"-"+hex.EncodeToString(id[:])+".json"
  ok=writeNotice(filepath.Join(n.spoolDir,name),queuedNotice{v,now.Unix(),now.Unix(),0})==nil
 }
 if !ok{n.mu.Lock();n.dropped++;n.mu.Unlock();return false}
 select{case n.wake<-struct{}{}:default:}
 return true
}
func (n *Notifier) drain(client *http.Client){
 n.spoolMu.Lock();paths:=n.spoolFiles();n.spoolMu.Unlock()
 blocked:=map[string]bool{}
 for _,p:=range paths{
  select{case <-n.stop:return;default:}
  v,e:=readNotice(p);now:=time.Now()
  if e!=nil||v.Created<=0||v.Attempts<0||now.Unix()-v.Created>int64(maxNoticeAge/time.Second)||v.Attempts>=8{
   n.spoolMu.Lock();_=os.Remove(p);n.spoolMu.Unlock()
   n.mu.Lock();n.dropped++;n.mu.Unlock();continue
  }
  if blocked[v.Notice.Service]{continue}
  if v.Next>now.Unix(){blocked[v.Notice.Service]=true;continue}
  ok,status,retry:=n.deliver(client,v.Notice)
  v.Attempts++
  detail:="failed"
  n.spoolMu.Lock()
  if ok||!retry||v.Attempts>=8{
   if e=os.Remove(p);e!=nil&&!os.IsNotExist(e){detail="spool_remove_failed"}
  }else{
   blocked[v.Notice.Service]=true
   delay:=time.Duration(15*(1<<uint(v.Attempts-1)))*time.Second
   if delay>30*time.Minute{delay=30*time.Minute}
   v.Next=time.Now().Add(delay).Unix()
   if e=writeNotice(p,v);e==nil{detail="retry_scheduled"}else{detail="spool_write_failed"}
  }
  n.spoolMu.Unlock()
  n.recordDelivery(v.Notice,status,ok,detail)
 }
}
func (n *Notifier) durableLoop(client *http.Client){
 ticker:=time.NewTicker(15*time.Second);defer ticker.Stop()
 for{n.drain(client);select{case <-n.stop:return;case <-ticker.C:case <-n.wake:}}
}
