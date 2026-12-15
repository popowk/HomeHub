package main

import (
 "context"
 "bytes"
 "encoding/json"
 "errors"
 "io"
 "net/http"
 "net/url"
 "os"
 "path/filepath"
 "strings"
 "time"
)

type UpdateNetwork struct {
 Proxy string `json:"proxy"`
 Mirror string `json:"mirror"`
}
func validNetworkURL(raw string,proxy bool)bool{
 if raw==""{return true}
 if len(raw)>1024||strings.ContainsAny(raw,"\r\n\t\\ "){return false}
 u,e:=url.Parse(raw)
 if e!=nil||u.Hostname()==""||u.User!=nil||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""||u.Opaque!=""{return false}
 if proxy{
  if u.Scheme!="http"&&u.Scheme!="https"&&u.Scheme!="socks5"&&u.Scheme!="socks5h"{return false}
  return u.Path==""||u.Path=="/"
 }
 return u.Scheme=="https"&&!strings.Contains(u.Path,"..")
}
func (c UpdateNetwork) valid()bool{return validNetworkURL(c.Proxy,true)&&validNetworkURL(c.Mirror,false)}
func readUpdateNetwork(dir string)(UpdateNetwork,error){
 c:=UpdateNetwork{os.Getenv("HOMEHUB_UPDATE_PROXY"),os.Getenv("HOMEHUB_UPDATE_MIRROR")}
 f,e:=os.Open(filepath.Join(dir,"update-network.json"))
 if e==nil{
  defer f.Close()
  d:=json.NewDecoder(io.LimitReader(f,4097));d.DisallowUnknownFields()
  if e=d.Decode(&c);e!=nil{return UpdateNetwork{},errors.New("invalid update network config")}
  var trailing any;if d.Decode(&trailing)!=io.EOF{return UpdateNetwork{},errors.New("invalid update network config")}
 }else if !os.IsNotExist(e){return UpdateNetwork{},errors.New("cannot read update network config")}
 if !c.valid(){return UpdateNetwork{},errors.New("invalid update network config")}
 c.Mirror=strings.TrimRight(c.Mirror,"/")
 return c,nil
}
func writeUpdateNetwork(dir string,c UpdateNetwork)error{
 if !c.valid(){return errors.New("invalid update network config")}
 f,e:=os.CreateTemp(dir,".update-network-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if e=json.NewEncoder(f).Encode(c);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e}
 if e=f.Close();e!=nil{return e}
 return os.Rename(f.Name(),filepath.Join(dir,"update-network.json"))
}
func (a *App) updateNetworkSupported()bool{
 if a.file==""{return false}
 b,e:=os.ReadFile(filepath.Join(filepath.Dir(a.file),"update","network-capable"))
 return e==nil&&strings.TrimSpace(string(b))=="1"
}
func (a *App) updateNetworkSettings(w http.ResponseWriter,r *http.Request){
 dir:=filepath.Dir(a.file)
 w.Header().Set("Content-Type","application/json")
 if r.Method=="GET"{
  c,e:=readUpdateNetwork(dir)
  _=json.NewEncoder(w).Encode(map[string]any{"proxy":c.Proxy,"mirror":c.Mirror,"supervisor_supported":a.updateNetworkSupported(),"invalid":e!=nil});return
 }
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 r.Body=http.MaxBytesReader(w,r.Body,4096)
 d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
 var c UpdateNetwork
 if d.Decode(&c)!=nil||!c.valid(){http.Error(w,"Invalid proxy or mirror URL",400);return}
 var trailing any;if d.Decode(&trailing)!=io.EOF{http.Error(w,"Invalid settings",400);return}
 if e:=writeUpdateNetwork(dir,c);e!=nil{http.Error(w,"Unable to save settings",500);return}
 a.event("update_network_saved","",200,0,"")
 _=json.NewEncoder(w).Encode(map[string]any{"saved":true,"supervisor_supported":a.updateNetworkSupported()})
}
func (a *App) updateNetworkSummary()map[string]any{
 c,e:=readUpdateNetwork(filepath.Dir(a.file))
 out:=map[string]any{"proxy_configured":c.Proxy!="","mirror_configured":c.Mirror!="","supervisor_supported":a.updateNetworkSupported(),"config_invalid":e!=nil}
 if a.file!=""{
  b,e:=os.ReadFile(filepath.Join(filepath.Dir(a.file),"update","network-status.json"))
  if e==nil&&len(b)<2048{
   var x struct{Route string;State string;Time string}
   if json.Unmarshal(b,&x)==nil{
    switch x.Route{case "proxy","official","mirror":out["last_route"]=x.Route}
    switch x.State{case "ok","failed","checksum_failed","invalid_config","invalid_response","downloading":out["last_network_state"]=x.State}
    if t,e:=time.Parse(time.RFC3339,x.Time);e==nil{out["last_network_time"]=t.UTC().Format(time.RFC3339)}
   }
  }
 }
 return out
}
// Proxy configuration is only used for GitHub update requests, never device traffic.
// Each route has its own bounded timeout. No redirects on the metadata endpoint.
func updateMetadata(parent context.Context,c UpdateNetwork)(*http.Response,string,error){
 routes:=[]string{""}
 if c.Proxy!=""{routes=[]string{c.Proxy,""}}
 var last error
 for _,route:=range routes{
  tr:=http.DefaultTransport.(*http.Transport).Clone()
  tr.Proxy=nil
  tr.DisableKeepAlives=true
  name:="official"
  if route!=""{u,e:=url.Parse(route);if e!=nil{continue};tr.Proxy=http.ProxyURL(u);name="proxy"}
  client:=&http.Client{Transport:tr,Timeout:12*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
  req,e:=http.NewRequestWithContext(parent,"GET","https://api.github.com/repos/popowk/HomeHub/releases/latest",nil)
  if e!=nil{return nil,name,e}
  req.Header.Set("Accept","application/vnd.github+json")
  req.Header.Set("User-Agent","HomeHub")
  req.Header.Set("Cache-Control","no-cache, no-store")
  req.Header.Set("Pragma","no-cache")
  resp,e:=client.Do(req)
  if e==nil&&resp.StatusCode==200{
   b,readErr:=io.ReadAll(io.LimitReader(resp.Body,(1<<20)+1));resp.Body.Close()
   if readErr==nil&&len(b)<=1<<20&&validUpdateMetadata(b){resp.Body=io.NopCloser(bytes.NewReader(b));tr.CloseIdleConnections();return resp,name,nil}
   e=errors.New("invalid release metadata")
  }
  if resp!=nil{resp.Body.Close()}
  tr.CloseIdleConnections()
  last=e
  if last==nil{last=errors.New("release metadata unavailable")}
 }
 if last==nil{last=errors.New("release metadata unavailable")}
 return nil,"official",last
}

func validUpdateMetadata(b []byte)bool{
 var v struct{
  Tag string `json:"tag_name"`
  Draft *bool `json:"draft"`
  Prerelease *bool `json:"prerelease"`
 }
 return json.Unmarshal(b,&v)==nil&&v.Draft!=nil&&v.Prerelease!=nil&&!*v.Draft&&!*v.Prerelease&&validRelease(v.Tag)
}
