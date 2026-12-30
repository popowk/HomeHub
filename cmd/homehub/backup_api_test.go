package main
import("crypto/sha256";"encoding/json";"net/http";"net/http/httptest";"os";"path/filepath";"strings";"testing")
func TestShortPassword(t *testing.T){
 a:=&App{password:sha256.Sum256([]byte("1")),key:[]byte("test-key"),origin:"http://hub"}
 r:=httptest.NewRequest("POST","http://hub/login",strings.NewReader("password=1"));r.Header.Set("Origin","http://hub");r.Header.Set("Content-Type","application/x-www-form-urlencoded")
 w:=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=303{t.Fatal(w.Code)}
 c:=w.Result().Cookies()[0];r=httptest.NewRequest("GET","http://hub/api/config",nil);r.AddCookie(c);w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=200{t.Fatal(w.Code)}
}
func TestBackupAPI(t *testing.T){
 a:=&App{file:filepath.Join(t.TempDir(),"services.json")}
 if err:=os.MkdirAll(a.backupDir(),0700);err!=nil{t.Fatal(err)}
 if err:=writePrivate(filepath.Join(a.backupDir(),"20261219T100000.000000000-services.json"),[]byte(`[{"id":"nas","name":"old","url":"http://192.168.2.5","mode":"direct"}]`));err!=nil{t.Fatal(err)}
 w:=httptest.NewRecorder();a.listBackups(w,httptest.NewRequest("GET","http://hub/api/config/backups",nil))
 var out []backupInfo;if e:=json.Unmarshal(w.Body.Bytes(),&out);e!=nil||len(out)!=1{t.Fatal(w.Body.String(),e)}
 w=httptest.NewRecorder();a.readBackup(w,httptest.NewRequest("GET","http://hub/api/config/backup?id="+out[0].ID,nil))
 var ss []Service;if e:=json.Unmarshal(w.Body.Bytes(),&ss);e!=nil||len(ss)!=1||ss[0].Name!="old"{t.Fatal(w.Body.String(),e)}
 for _,id:=range []string{"../services.json","%2e%2e%2fservices.json","/etc/passwd"}{w=httptest.NewRecorder();a.readBackup(w,httptest.NewRequest("GET","http://hub/api/config/backup?id="+id,nil));if w.Code!=400{t.Fatal(w.Code,id)}}
 for _,p:=range []string{"/api/config/backups","/api/config/backup"}{w=httptest.NewRecorder();a.ServeHTTP(w,httptest.NewRequest("GET","http://hub"+p,nil));if w.Code!=http.StatusUnauthorized{t.Fatal(w.Code)}}
}
