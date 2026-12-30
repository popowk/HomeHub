package main
import("net/http/httptest";"strings";"path/filepath";"testing")
func TestBrowserDiagnostics(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json"),runtimeReady:true,runtimeConfig:RuntimeConfig{MonitorEnabled:true,MonitorSeconds:60,VerboseProxy:true,LogDays:7},services:[]Service{{ID: "nas", Name: "NAS", URL: "http://192.168.2.5", Mode: "direct"}}}
 send:=func(body string)*httptest.ResponseRecorder{r:=httptest.NewRequest("POST","http://hub/api/diagnostics/browser",strings.NewReader(body));r.Header.Set("Origin","http://hub");w:=httptest.NewRecorder();a.browserDiagnostics(w,r);return w}
 if w:=send(`[{"kind":"frame_load","service":"nas","detail":"direct","status":0}]`);w.Code!=200{t.Fatal(w.Code,w.Body.String())}
 for _,body:=range []string{`[{"kind":"javascript","service":"nas","detail":"password=secret","status":0}]`,`[{"kind":"frame_load","service":"unknown","detail":"direct","status":0}]`,`[{"kind":"frame_load","service":"nas","detail":"direct","status":0,"url":"http://secret"}]`}{if w:=send(body);w.Code!=400{t.Fatal(w.Code)}}
 if es:=a.recentEvents();len(es)!=1||es[0].Kind!="browser_frame_load"{t.Fatal(es)}
 if w:=send(`[{"kind":"api_error","detail":"http","status":503,"area":"weather"}]`);w.Code!=200{t.Fatal(w.Code)}
 if es:=a.recentEvents();len(es)!=2||es[1].Detail!="http;area=weather"{t.Fatal(es)}
 for _,body:=range []string{`[{"kind":"api_error","detail":"network","area":"?token=secret"}]`,`[{"kind":"capture","detail":"enabled","area":"weather"}]`}{if w:=send(body);w.Code!=400{t.Fatal("area",w.Code)}}
 a.runtimeConfig.VerboseProxy=false
 if w:=send(`[{"kind":"frame_load","service":"nas","detail":"direct","status":0}]`);w.Code!=409{t.Fatal(w.Code)}
 w:=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("POST","http://hub/api/diagnostics/browser",nil));if w.Code!=403&&w.Code!=401{t.Fatal(w.Code)}
 r:=httptest.NewRequest("POST","http://hub/p/nas/login?token=secret",nil);r.Header.Set("Origin","null");a.authRequestDiagnostic(r,"origin_null")
 es:=a.recentEvents();last:=es[len(es)-1];if last.Kind!="auth_request_rejected"||last.Service!="nas"||!strings.Contains(last.Detail,"scope=proxy")||strings.Contains(last.Detail,"secret"){t.Fatal(last)}
}

func TestImageRejectionLoggedOnce(t *testing.T) {
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), origin: "http://hub"}
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest("GET", "http://hub/private-icon?token=hidden", nil)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Sec-Fetch-Dest", "image")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("image block lost", w.Code)
		}
	}
	events := a.recentEvents()
	if len(events) != 1 || events[0].Kind != "auth_request_rejected" || events[0].Detail != "cross_site;scope=other;method=GET;site=cross-site;dest=image" {
		t.Fatal(events)
	}
}
