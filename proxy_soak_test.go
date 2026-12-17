package main
import("net/http";"net/http/httptest";"testing";"time";"sync")
func TestProxyRepeatedRequests(t *testing.T){
 upstream:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(200);_,_=w.Write([]byte("ok"))}));defer upstream.Close()
 a:=&App{services:[]Service{{ID: "nas", Name: "NAS", URL: upstream.URL, Mode: "strip"}},key:[]byte("test-key"),origin:"http://hub"}
 until:=time.Now().Add(time.Hour).UTC().Truncate(time.Second);a.addSession("soak",until)
 token:=until.Format(time.RFC3339)+".soak"
 c:=&http.Cookie{Name:cookieName,Value:token+"."+a.sign(token)}
 var wg sync.WaitGroup
 for i:=0;i<8;i++{wg.Add(1);go func(){defer wg.Done();for j:=0;j<125;j++{
  r:=httptest.NewRequest("GET","http://hub/p/nas/",nil);r.AddCookie(c);w:=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=200{t.Errorf("proxy status %d",w.Code);return}
 }}()}
 wg.Wait()
 if x:=a.proxySnapshot()["nas"];x.Requests!=1000||x.TransportErrors!=0{t.Fatal(x)}
 a.revokeAllSessions()
 a.upstreamTransport().CloseIdleConnections()
}
