package main

import (
 "io"
 "mime"
 "net/http"
 "net/url"
 "regexp"
 "strings"
 "time"
)

type CompatibilityReport struct{
 Level string `json:"level"`
 Issues []string `json:"issues"`
 Recommendation string `json:"recommendation"`
 RootReferences int `json:"root_references"`
 ExternalReferences int `json:"external_references"`
 HTMLSampled bool `json:"html_sampled"`
 SampleTruncated bool `json:"sample_truncated"`
 SampleIncomplete bool `json:"sample_incomplete,omitempty"`
 CheckedAt string `json:"checked_at"`
}
type compatibilityEntry struct{Target Service;Report CompatibilityReport}
var htmlRefRE=regexp.MustCompile("(?i)\\b(?:src|href|action)\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)'|([^\\s>]+))")
func inspectHTMLSample(b []byte,target *url.URL)(root,external int){
 for _,m:=range htmlRefRE.FindAllSubmatch(b,1024){
  raw:="";for _,v:=range m[1:]{if len(v)>0{raw=string(v);break}}
  if strings.HasPrefix(raw,"//")||strings.HasPrefix(strings.ToLower(raw),"http://")||strings.HasPrefix(strings.ToLower(raw),"https://"){
   u,e:=url.Parse(raw);if e==nil{if strings.EqualFold(u.Host,target.Host){root++}else{external++}}
  }else if strings.HasPrefix(raw,"/"){root++}
 }
 return
}
func analyzeCompatibility(s Service,p Probe,resp *http.Response)*CompatibilityReport{
 c:=&CompatibilityReport{Level:"unknown",Issues:[]string{},Recommendation:"manual_test",CheckedAt:time.Now().UTC().Format(time.RFC3339)}
 target,_:=url.Parse(s.URL)
 media,_,_:=mime.ParseMediaType(resp.Header.Get("Content-Type"))
 if media=="text/html"||media=="application/xhtml+xml"{
  b,e:=io.ReadAll(io.LimitReader(resp.Body,(128<<10)+1))
  if e==nil&&target!=nil{
   c.HTMLSampled=true;c.SampleTruncated=len(b)>128<<10
   if c.SampleTruncated{b=b[:128<<10]}
   c.RootReferences,c.ExternalReferences=inspectHTMLSample(b,target)
  }else{c.SampleIncomplete=true}
 }
 add:=func(v string){c.Issues=append(c.Issues,v)}
 if !adaptiveDeviceMode(s.Mode)&&p.FrameOptions=="deny"{add("frame_denied")}
 if p.FrameOptions=="sameorigin"&&s.Mode=="direct"{add("frame_sameorigin")}
 if !adaptiveDeviceMode(s.Mode)&&p.CSPFrameAncestors{add("csp_frame_ancestors")}
 if p.AuthChallenge{add("http_auth_challenge")}
 if p.Redirect=="other_host"||p.Redirect=="invalid"{add("external_or_invalid_redirect")}
 if c.RootReferences>0&&s.Mode!="direct"&&s.Mode!="prefix"{add("absolute_resource_paths")}
 if p.Status>=400{add("http_error")}
 if len(c.Issues)>0{c.Level="review";c.Recommendation="direct_vpn_or_remote_browser";if adaptiveDeviceMode(s.Mode){c.Recommendation="manual_login_test"}}else if p.Status>=200&&p.Status<400{c.Level="no_known_header_issue";c.Recommendation="manual_login_test"}
 return c
}
func (a *App) rememberCompatibility(s Service,c CompatibilityReport){
 a.compatibilityMu.Lock();defer a.compatibilityMu.Unlock()
 if a.compatibility==nil{a.compatibility=map[string]compatibilityEntry{}}
 if len(a.compatibility)>=128{a.compatibility=map[string]compatibilityEntry{}}
 a.compatibility[s.ID]=compatibilityEntry{s,c}
}
func (a *App) compatibilitySnapshot()map[string]CompatibilityReport{
 a.mu.RLock();ss:=append([]Service(nil),a.services...);a.mu.RUnlock()
 a.compatibilityMu.Lock();defer a.compatibilityMu.Unlock()
 out:=map[string]CompatibilityReport{}
 for _,s:=range ss{if c,ok:=a.compatibility[s.ID];ok&&c.Target==s{out[s.ID]=c.Report}}
 return out
}
