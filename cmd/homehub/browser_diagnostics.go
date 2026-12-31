package main

import (
 "encoding/json"
 "io"
 "net/http"
 "strings"
 "time"
)

type BrowserEvent struct {
 Kind string `json:"kind"`
 Service string `json:"service"`
 Detail string `json:"detail"`
 Status int `json:"status"`
 Area string `json:"area,omitempty"`
}
var browserDetails=map[string]map[string]bool{
 "select":{"direct":true,"proxy":true},
 "frame_start":{"direct":true,"proxy":true},
 "frame_load":{"direct":true,"proxy":true},
 "frame_error":{"direct":true,"proxy":true},
 "frame_timeout":{"direct":true,"proxy":true},
 "frame_visibility":{"cross_origin_or_blocked":true,"same_origin_document":true},
 "javascript":{"type_error":true,"reference_error":true,"syntax_error":true,"network_error":true,"security_error":true,"other":true},
 "promise":{"type_error":true,"reference_error":true,"syntax_error":true,"network_error":true,"security_error":true,"other":true},
 "resource_error":{"script":true,"link":true,"img":true,"iframe":true,"other":true},
 "csp":{"frame-src":true,"frame-ancestors":true,"script-src":true,"connect-src":true,"style-src":true,"other":true},
 "api_error":{"http":true,"timeout":true,"network":true,"invalid_response":true},
 "connectivity":{"online":true,"offline":true},
 "capture":{"enabled":true},
}
// Classify API failures without accepting a path, query or identifier.
func validBrowserArea(e BrowserEvent) bool {
 if e.Area==""{return true}
 if e.Kind!="api_error"{return false}
 switch e.Area{
 case "config","status","bookmarks","trends","network","weather","subscriptions","history","runtime","diagnostics","security","notify","update","resources","device","settings","other":return true
 }
 return false
}
func(a *App) browserDiagnostics(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"{http.Error(w,"Method not allowed",405);return}
 if !a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 if !a.getRuntimeConfig().VerboseProxy{http.Error(w,"Detailed diagnostics disabled",409);return}
 r.Body=http.MaxBytesReader(w,r.Body,8192)
 d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
 var es []BrowserEvent
 if d.Decode(&es)!=nil||len(es)==0||len(es)>24{http.Error(w,"Invalid events",400);return}
 var trailing any;if d.Decode(&trailing)!=io.EOF{http.Error(w,"Invalid events",400);return}
 a.mu.RLock();ids:=map[string]bool{"":true};for _,s:=range a.services{ids[s.ID]=true};a.mu.RUnlock()
 for _,e:=range es{
  if !validBrowserArea(e)||!browserDetails[e.Kind][e.Detail]||!ids[e.Service]||e.Status<0||e.Status>599||(e.Status!=0&&e.Kind!="api_error"){http.Error(w,"Invalid event",400);return}
 }
 // Global cap prevents an authenticated page from flooding disk.
 a.browserMu.Lock()
 now:=time.Now()
 if now.Sub(a.browserWindow)>=time.Minute{a.browserWindow=now;a.browserCount=0}
 if a.browserCount+len(es)>180{a.browserMu.Unlock();http.Error(w,"Too many events",429);return}
 a.browserCount+=len(es);a.browserMu.Unlock()
 for _,e:=range es{
  if e.Area!=""{e.Detail+=";area="+e.Area}
  a.event("browser_"+e.Kind,e.Service,e.Status,0,e.Detail)
 }
 w.Header().Set("Content-Type","application/json");w.Write([]byte("{}"))
}

// Classify the rejection without storing request paths, query strings, origins,
// user agents, headers, cookies, or arbitrary browser error messages.
func(a *App) authRequestDiagnostic(r *http.Request,reason string){
 scope:="other";service:=""
 switch{
 case r.URL.Path=="/login":scope="login"
 case r.URL.Path=="/":scope="home"
 case strings.HasPrefix(r.URL.Path,"/api/"):scope="api"
 case strings.HasPrefix(r.URL.Path,"/p/"):
  scope="proxy"
  id:=strings.SplitN(strings.TrimPrefix(r.URL.Path,"/p/"),"/",2)[0]
  service=a.serviceByID(id).ID
 }
 method:="other";switch r.Method{case "GET","POST","PUT","PATCH","DELETE","HEAD","OPTIONS":method=r.Method}
 site:="unknown";switch s:=r.Header.Get("Sec-Fetch-Site");s{case "same-origin","same-site","cross-site","none":site=s}
 dest:="other";switch s:=r.Header.Get("Sec-Fetch-Dest");s{case "document","iframe","empty","script","style","image":dest=s}
 detail:=reason+";scope="+scope+";method="+method+";site="+site+";dest="+dest
 if reason=="origin_mismatch"&&scope=="login"{
  // Fixed classifications only, no hostname, header value, or IP in exports.
  observed,expected:=strings.SplitN(normalizedOrigin(r.Header.Get("Origin"),false),"://",2),strings.SplitN(a.expectedOrigin(r),"://",2)
  difference:="unavailable"
  if len(observed)==2&&len(expected)==2{
   switch{
   case observed[0]!=expected[0]&&observed[1]!=expected[1]:difference="scheme_and_authority"
   case observed[0]!=expected[0]:difference="scheme"
   case observed[1]!=expected[1]:difference="authority"
   }
  }
  detail+=";origin_difference="+difference
 }
 // One bounded contextual event per rejection. Avoid duplicating each denial.
 key:="request:"+reason+":"+scope+":"+method+":"+site+":"+dest
 if !a.allowDiagnostic(key,5*time.Second){return}
 a.event("auth_request_rejected",service,403,0,detail)
}

func (a *App) allowDiagnostic(key string, interval time.Duration) bool {
	a.authDiagMu.Lock()
	defer a.authDiagMu.Unlock()
	if a.authDiag == nil {
		a.authDiag = make(map[string]time.Time)
	}
	now := time.Now()
	if len(a.authDiag) > 1024 && strings.HasPrefix(key, "request:") {
		for k, t := range a.authDiag {
			if strings.HasPrefix(k, "request:") && now.Sub(t) > time.Minute {
				delete(a.authDiag, k)
			}
		}
		if len(a.authDiag) > 1024 {
			return false
		}
	}
	if now.Sub(a.authDiag[key]) < interval {
		return false
	}
	a.authDiag[key] = now
	return true
}
