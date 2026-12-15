package main
import("testing";"path/filepath";"strings";"encoding/json";"net/http/httptest")
func TestUpdateNetworkConfig(t *testing.T){
 for _,c:=range []UpdateNetwork{{"http://192.168.2.2:7890",""},{"socks5h://192.168.2.2:1080","https://mirror.example/path"},{"",""}}{if !c.valid(){t.Fatal("valid config rejected",c)}}
 for _,c:=range []UpdateNetwork{{"ftp://proxy",""},{"http://u:secret@proxy",""},{"http://proxy/?token=secret",""},{"","http://mirror.example"},{"","https://user@mirror.example"},{"","https://mirror.example/../a"}}{if c.valid(){t.Fatal("invalid config accepted")}}
 dir:=t.TempDir();t.Setenv("HOMEHUB_UPDATE_PROXY","http://proxy.example:7890")
 if c,e:=readUpdateNetwork(dir);e!=nil||c.Proxy==""{t.Fatal(c,e)}
 c:=UpdateNetwork{"socks5h://192.168.2.2:1080","https://mirror.example/prefix"}
 if e:=writeUpdateNetwork(dir,c);e!=nil{t.Fatal(e)}
 if got,e:=readUpdateNetwork(dir);e!=nil||got!=c{t.Fatal(got,e)}
 a:=&App{file:filepath.Join(dir,"services.json")}
 b,_:=json.Marshal(a.diagnosticReport())
 if strings.Contains(string(b),"192.168.2.2")||strings.Contains(string(b),"mirror.example"){t.Fatal("network endpoint leaked")}
 w:=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub/api/update/network",nil));if w.Code!=401{t.Fatal(w.Code)}
 if e:=writeUpdateNetwork(dir,UpdateNetwork{});e!=nil{t.Fatal(e)}
 if got,e:=readUpdateNetwork(dir);e!=nil||got.Proxy!=""||got.Mirror!=""{t.Fatal("clear must override env",got,e)}
}

func TestUpdateMetadataValidation(t *testing.T){
 for _,raw:=range []string{`<html>cached error</html>`,`{"tag_name":"v0.1.32"}`,`{"tag_name":"v0.1.32","draft":true,"prerelease":false}`,`{"tag_name":"evil","draft":false,"prerelease":false}`}{if validUpdateMetadata([]byte(raw)){t.Fatal("invalid metadata accepted")}}
 if !validUpdateMetadata([]byte(`{"tag_name":"v0.1.32","draft":false,"prerelease":false}`)){t.Fatal("valid release rejected")}
}
