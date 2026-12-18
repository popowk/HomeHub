package main
import("crypto/sha256";"encoding/hex";"os";"path/filepath";"testing";"net/http";"net/http/httptest";"strings")
func TestPasswordPBKDF2(t *testing.T){
 got:=hex.EncodeToString(derivePassword("password",[]byte("salt"),1))
 if got!="120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"{t.Fatal(got)}
}
func TestWebPasswordChange(t *testing.T){
 dir:=t.TempDir()
 a:=&App{file:filepath.Join(dir,"services.json"),password:sha256.Sum256([]byte("a-long-test-password")),key:[]byte("test-key"),origin:"https://hub.local",secure:true}
 if e:=os.MkdirAll(filepath.Join(dir,"update"),0700);e!=nil{t.Fatal(e)}
 if e:=os.WriteFile(filepath.Join(dir,"update","password-capable"),[]byte("1\n"),0600);e!=nil{t.Fatal(e)}
 w:=loginTestRequest(a,"");if w.Code!=303{t.Fatal(w.Code)}
 c:=w.Result().Cookies()[0]
 r:=httptest.NewRequest("POST","https://hub.local/api/security/password",strings.NewReader("{\"current\":\"a-long-test-password\",\"next\":\"2\"}"))
 r.Header.Set("Origin","https://hub.local");r.AddCookie(c)
 w=httptest.NewRecorder();a.ServeHTTP(w,r);if w.Code!=200{t.Fatal(w.Code,w.Body.String())}
 if w=securityRequest(a,"GET","/api/config",c);w.Code!=401{t.Fatal("old session valid")}
 if w=loginTestRequest(a,"");w.Code!=401{t.Fatal("old password valid")}
 b:=&App{file:a.file,password:a.password};if e:=b.loadPassword();e!=nil{t.Fatal(e)}
 if !b.verifyPassword("2")||b.verifyPassword("a-long-test-password"){t.Fatal("password persistence")}
 raw,e:=os.ReadFile(a.passwordPath());if e!=nil||strings.Contains(string(raw),"a-long-test-password"){t.Fatal("plaintext password")}
 if w=securityRequest(a,http.MethodGet,"/api/security/password",nil);w.Code!=401{t.Fatal(w.Code)}
}
