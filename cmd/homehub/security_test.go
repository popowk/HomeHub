package main
import("crypto/sha256";"net/http";"net/http/httptest";"net/url";"strings";"testing";"time")
func (a *App) addSession(id string,until time.Time)bool{return a.createSession(id,until)==nil}
func TestTOTPVector(t *testing.T){
 secret:=[]byte("12345678901234567890")
 if got:=totpCode(secret,1);got!="287082"{t.Fatal(got)}
 a:=&App{totpSecret:secret}
 now:=time.Unix(59,0)
 if !a.consumeTOTP("287082",now)||a.consumeTOTP("287082",now){t.Fatal("TOTP replay handling")}
 if a.consumeTOTP("xxxxxx",now){t.Fatal("invalid accepted")}
 if b,e:=parseTOTPSecret("");e!=nil||len(b)!=0{t.Fatal("optional default")}
 if _,e:=parseTOTPSecret("bad");e==nil{t.Fatal("weak secret")}
 if b,e:=parseTOTPSecret("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ");e!=nil||string(b)!=string(secret){t.Fatal("base32 parse",e)}
}
func loginTestRequest(a *App,otp string)*httptest.ResponseRecorder{
 data:=url.Values{"password":{"a-long-test-password"},"otp":{otp}}
 r:=httptest.NewRequest("POST","https://hub.local/login",strings.NewReader(data.Encode()))
 r.Header.Set("Content-Type","application/x-www-form-urlencoded");r.Header.Set("Origin","https://hub.local")
 w:=httptest.NewRecorder();a.ServeHTTP(w,r);return w
}
func securityRequest(a *App,method,path string,c *http.Cookie)*httptest.ResponseRecorder{
 r:=httptest.NewRequest(method,"https://hub.local"+path,nil);r.Header.Set("Origin","https://hub.local")
 if c!=nil{r.AddCookie(c)}
 w:=httptest.NewRecorder();a.ServeHTTP(w,r);return w
}
func TestOptionalOTPAndLogout(t *testing.T){
 a:=&App{password:sha256.Sum256([]byte("a-long-test-password")),key:[]byte("test-key"),origin:"https://hub.local",secure:true}
 if w:=securityRequest(a,"GET","/login",nil);strings.Contains(w.Body.String(),"name=otp"){t.Fatal("OTP must default off")}
 w:=loginTestRequest(a,"");if w.Code!=303{t.Fatal(w.Code)}
 c:=w.Result().Cookies()[0]
 w=securityRequest(a,"POST","/logout",c);if w.Code!=303{t.Fatal(w.Code)}
 if w=securityRequest(a,"GET","/api/config",c);w.Code!=401{t.Fatal("revoked cookie accepted",w.Code)}
 a.totpSecret=[]byte("12345678901234567890")
 if w=securityRequest(a,"GET","/login",nil);!strings.Contains(w.Body.String(),"name=otp"){t.Fatal("OTP prompt missing")}
 if w=loginTestRequest(a,"");w.Code!=401{t.Fatal("OTP bypass",w.Code)}
 w=loginTestRequest(a,totpCode(a.totpSecret,time.Now().Unix()/30));if w.Code!=303{t.Fatal(w.Code)}
 c=w.Result().Cookies()[0]
 if w=securityRequest(a,"POST","/api/security/logout-all",c);w.Code!=200{t.Fatal(w.Code)}
 if w=securityRequest(a,"GET","/api/security",c);w.Code!=401{t.Fatal("logout all failed")}
}
