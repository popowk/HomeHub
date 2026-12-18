package main

import (
 "crypto/hmac"
 "crypto/rand"
 "crypto/sha256"
 "encoding/base64"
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

const passwordRounds=600000
type PasswordRecord struct{
 Version int `json:"version"`
 Salt string `json:"salt"`
 Hash string `json:"hash"`
}
// PBKDF2-HMAC-SHA256, one 32-byte derived key (RFC 8018).
func derivePassword(password string,salt []byte,rounds int)[]byte{
 h:=hmac.New(sha256.New,[]byte(password))
 h.Write(salt);h.Write([]byte{0,0,0,1})
 u:=h.Sum(nil);out:=append([]byte(nil),u...)
 for i:=1;i<rounds;i++{h.Reset();h.Write(u);u=h.Sum(u[:0]);for j:=range out{out[j]^=u[j]}}
 return out
}
func (a *App) passwordPath()string{return filepath.Join(filepath.Dir(a.file),"password.json")}
func (p PasswordRecord) decode()([]byte,[]byte,bool){
 salt,e:=base64.RawStdEncoding.DecodeString(p.Salt);sum,e2:=base64.RawStdEncoding.DecodeString(p.Hash)
 return salt,sum,p.Version==1&&e==nil&&e2==nil&&len(salt)==32&&len(sum)==32
}
func (a *App) loadPassword()error{
 f,e:=os.Open(a.passwordPath());if os.IsNotExist(e){return nil};if e!=nil{return e};defer f.Close()
 d:=json.NewDecoder(io.LimitReader(f,4096));d.DisallowUnknownFields()
 var p PasswordRecord
 if e=d.Decode(&p);e!=nil{return e}
 var trailing any;if d.Decode(&trailing)!=io.EOF{return errors.New("invalid password record")}
 if _,_,ok:=p.decode();!ok{return errors.New("invalid password record")}
 a.storedPassword=&p;return nil
}
// Login and password changes serialize under attempts, including session issue.
func (a *App) verifyPassword(password string)bool{
 if a.storedPassword==nil{h:=sha256.Sum256([]byte(password));return hmac.Equal(h[:],a.password[:])}
 salt,sum,ok:=a.storedPassword.decode();return ok&&hmac.Equal(derivePassword(password,salt,passwordRounds),sum)
}
// This explicit, operator-selected mode is for the direct systemd binary behind
// a local reverse proxy. A loopback bind alone is not evidence that a container
// supervisor can roll back safely. Neither property comes from the HTTP request.
func standalonePasswordEnabled(standalone, loopback string) bool {
 return standalone=="1" && loopback=="1"
}
func (a *App) webPasswordSupported()bool{
 if a.file==""{return false}
 if a.standaloneWebPassword{return true}
 b,e:=os.ReadFile(filepath.Join(filepath.Dir(a.file),"update","password-capable"))
 return e==nil&&strings.TrimSpace(string(b))=="1"
}
// The first result distinguishes a failed write from a successful rename whose
// directory sync failed. Once the new record is visible we must use it and
// invalidate every existing login, even if durability cannot be confirmed.
func (a *App) persistPassword(password string)(bool,error){
 var salt [32]byte;if _,e:=rand.Read(salt[:]);e!=nil{return false,e}
 p:=PasswordRecord{1,base64.RawStdEncoding.EncodeToString(salt[:]),base64.RawStdEncoding.EncodeToString(derivePassword(password,salt[:],passwordRounds))}
 dir:=filepath.Dir(a.file)
 df,e:=os.Open(dir);if e!=nil{return false,e};defer df.Close()
 f,e:=os.CreateTemp(dir,".password-");if e!=nil{return false,e}
 defer os.Remove(f.Name())
 if e=json.NewEncoder(f).Encode(p);e!=nil{f.Close();return false,e}
 if e=f.Sync();e!=nil{f.Close();return false,e}
 if e=f.Close();e!=nil{return false,e}
 if e=os.Rename(f.Name(),a.passwordPath());e!=nil{return false,e}
 a.storedPassword=&p;return true,df.Sync()
}
func (a *App) changePassword(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 if !a.webPasswordSupported(){http.Error(w,"Update container supervisor before changing password",409);return}
 r.Body=http.MaxBytesReader(w,r.Body,8192)
 d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
 var req struct{Current string `json:"current"`;Next string `json:"next"`;OTP string `json:"otp"`}
 if d.Decode(&req)!=nil||req.Next==""{http.Error(w,"New password must not be empty",400);return}
 var trailing any;if d.Decode(&trailing)!=io.EOF{http.Error(w,"Invalid request",400);return}
 // The browser submits credentials as a URL-encoded form, not JSON. Do not
 // accept a new value which the normal login page would then be unable to submit.
 form:=url.Values{"password":{req.Next}}
 if len(a.totpSecret)>0{form.Set("otp","000000")}
 if len(form.Encode())>maxLoginFormBytes{
  w.Header().Set("X-HomeHub-Password-Reason","new_password_too_long")
  http.Error(w,"新密码超过登录表单可提交的长度。",400);return
 }
 a.attempts.Lock();defer a.attempts.Unlock()
 // Re-check after acquiring the lock: another password change may have revoked this session.
 if !a.authenticated(r){http.Error(w,"Login required",401);return}
 if time.Now().After(a.reset){a.failures=0;a.reset=time.Now().Add(time.Minute)}
 if a.failures>=10{w.Header().Set("Retry-After","60");http.Error(w,"Too many attempts",429);return}
 if !a.verifyPassword(req.Current)||(len(a.totpSecret)>0&&!a.consumeTOTP(req.OTP,time.Now())){
  a.failures++;a.event("password_change_failed","",401,0,"invalid_credentials");w.Header().Set("X-HomeHub-Password-Reason","invalid_credentials");http.Error(w,"当前密码或动态验证码不正确",401);return
 }
 committed,writeErr:=a.persistPassword(req.Next)
 if !committed{a.event("password_store_error","",500,0,"write_failed");http.Error(w,"未能保存新密码，原密码未变。",500);return}
 a.failures=0
 a.authMu.Lock()
 if a.durableSessions{a.sessionBinding=a.credentialBinding(a.sessionRoot)}
 for id:=range a.sessionStreams{a.cancelSessionLocked(id)}
 a.sessions=make(map[string]time.Time)
 e:=a.persistRevocationLocked();a.authMu.Unlock()
 a.expireCookie(w,r)
 if writeErr!=nil||e!=nil{
  if writeErr!=nil{a.event("password_store_error","",500,0,"directory_sync_failed")}
  w.Header().Set("X-HomeHub-Password-Reason","changed_storage_warning")
  http.Error(w,"新密码已生效，所有会话已注销，但磁盘保存未获确认。请用新密码登录并检查存储。",500);return
 }
 a.event("password_changed","",200,0,"")
 w.Header().Set("Content-Type","application/json");_,_=w.Write([]byte("{}"))
}
