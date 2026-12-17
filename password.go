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
func (a *App) webPasswordSupported()bool{
 if a.file==""{return false}
 b,e:=os.ReadFile(filepath.Join(filepath.Dir(a.file),"update","password-capable"))
 return e==nil&&strings.TrimSpace(string(b))=="1"
}
func (a *App) persistPassword(password string)error{
 var salt [32]byte;if _,e:=rand.Read(salt[:]);e!=nil{return e}
 p:=PasswordRecord{1,base64.RawStdEncoding.EncodeToString(salt[:]),base64.RawStdEncoding.EncodeToString(derivePassword(password,salt[:],passwordRounds))}
 f,e:=os.CreateTemp(filepath.Dir(a.file),".password-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if e=json.NewEncoder(f).Encode(p);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e}
 if e=f.Close();e!=nil{return e}
 if e=os.Rename(f.Name(),a.passwordPath());e!=nil{return e}
 a.storedPassword=&p;return nil
}
func (a *App) changePassword(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"||!a.sameOrigin(r){http.Error(w,"Forbidden",403);return}
 if !a.webPasswordSupported(){http.Error(w,"Update container supervisor before changing password",409);return}
 r.Body=http.MaxBytesReader(w,r.Body,8192)
 d:=json.NewDecoder(r.Body);d.DisallowUnknownFields()
 var req struct{Current string `json:"current"`;Next string `json:"next"`;OTP string `json:"otp"`}
 if d.Decode(&req)!=nil||req.Next==""{http.Error(w,"New password must not be empty",400);return}
 var trailing any;if d.Decode(&trailing)!=io.EOF{http.Error(w,"Invalid request",400);return}
 a.attempts.Lock();defer a.attempts.Unlock()
 // Re-check after acquiring the lock: another password change may have revoked this session.
 if !a.authenticated(r){http.Error(w,"Login required",401);return}
 if time.Now().After(a.reset){a.failures=0;a.reset=time.Now().Add(time.Minute)}
 if a.failures>=10{http.Error(w,"Too many attempts",429);return}
 if !a.verifyPassword(req.Current)||(len(a.totpSecret)>0&&!a.consumeTOTP(req.OTP,time.Now())){
  a.failures++;a.event("password_change_failed","",401,0,"invalid_credentials");http.Error(w,"Wrong credentials",401);return
 }
 if e:=a.persistPassword(req.Next);e!=nil{http.Error(w,"Unable to save password",500);return}
 a.failures=0
 a.authMu.Lock()
 if a.durableSessions{a.sessionBinding=a.credentialBinding(a.sessionRoot)}
 for id:=range a.sessionStreams{a.cancelSessionLocked(id)}
 a.sessions=make(map[string]time.Time)
 e:=a.persistRevocationLocked();a.authMu.Unlock()
 a.expireCookie(w,r);if e!=nil{http.Error(w,"密码已修改，当前会话已注销，但会话文件保存失败。",500);return};a.event("password_changed","",200,0,"")
 w.Header().Set("Content-Type","application/json");_,_=w.Write([]byte("{}"))
}
