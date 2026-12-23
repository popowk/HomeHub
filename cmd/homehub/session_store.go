package main

import(
 "crypto/hmac"
 "crypto/rand"
 "crypto/sha256"
 "encoding/base64"
 "encoding/json"
 "errors"
 "io"
 "os"
 "path/filepath"
 "time"
)

var errSessionLimit=errors.New("too many sessions")
type diskSessions struct{
 Version int `json:"version"`
 Root string `json:"root"`
 Binding string `json:"binding"`
 Sessions map[string]time.Time `json:"sessions"`
 LastTOTP int64 `json:"last_totp"`
}
func(a *App) sessionPath()string{return filepath.Join(filepath.Dir(a.file),"session-state.json")}
func(a *App) credentialBinding(root []byte)string{
 h:=hmac.New(sha256.New,root);h.Write([]byte("homehub-session-credentials-v1"))
 if a.storedPassword!=nil{h.Write([]byte{1});h.Write([]byte(a.storedPassword.Salt));h.Write([]byte(a.storedPassword.Hash))}else{h.Write([]byte{0});h.Write(a.password[:])}
 h.Write([]byte{0});h.Write(a.totpSecret)
 h.Write([]byte{0});if a.secure{h.Write([]byte{1})}else{h.Write([]byte{2})}
 h.Write([]byte(a.origin))
 return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func(a *App) initSessionState()error{
 if a.file==""{return nil}
 if os.Getenv("HOMEHUB_PERSIST_SESSIONS")=="0"{if e:=os.Remove(a.sessionPath());e!=nil&&!os.IsNotExist(e){return e};return nil}
 // Old supervisors may run old binaries which cannot revoke persistent sessions.
 // Only enable when the supervisor explicitly handles this migration boundary.
 b,e:=os.ReadFile(filepath.Join(filepath.Dir(a.file),"update","session-capable"))
 if e!=nil||string(b)!="1\n"{if e:=os.Remove(a.sessionPath());e!=nil&&!os.IsNotExist(e){return e};return nil}
 a.durableSessions=true
 var d diskSessions
 f,e:=os.Open(a.sessionPath())
 if e==nil{
  info,err:=f.Stat()
  if err!=nil||!info.Mode().IsRegular()||info.Mode().Perm()&0077!=0{f.Close();return errors.New("unsafe session file")}
  dec:=json.NewDecoder(io.LimitReader(f,32769));dec.DisallowUnknownFields()
  e=dec.Decode(&d);var trailing any
  if e==nil&&dec.Decode(&trailing)!=io.EOF{e=errors.New("invalid session file")}
  f.Close()
  if e!=nil{return e}
 }else if !os.IsNotExist(e){return e}
 root,err:=base64.RawURLEncoding.DecodeString(d.Root)
 valid:=d.Version==1&&err==nil&&len(root)==32&&len(d.Sessions)<=maxSessions
 if valid&&hmac.Equal([]byte(d.Binding),[]byte(a.credentialBinding(root))){
  a.sessionRoot=root;a.key=root;a.sessionBinding=d.Binding;a.sessions=map[string]time.Time{}
  now:=time.Now()
  for id,until:=range d.Sessions{
   raw,e:=base64.RawURLEncoding.DecodeString(id)
   if e==nil&&len(raw)==24&&until.After(now)&&!until.After(now.Add(maxSessionHours*time.Hour)){a.sessions[id]=until}
  }
  a.lastTOTPStep=d.LastTOTP
 }else{
  root=make([]byte,32);if _,e:=rand.Read(root);e!=nil{return e}
  a.sessionRoot=root;a.key=root;a.sessionBinding=a.credentialBinding(root);a.sessions=map[string]time.Time{}
 }
 return a.saveSessionsLocked()
}
// authMu is held by all callers after startup.
func(a *App) saveSessionsLocked()error{
 if !a.durableSessions{return nil}
 d:=diskSessions{1,base64.RawURLEncoding.EncodeToString(a.sessionRoot),a.sessionBinding,a.sessions,a.lastTOTPStep}
 dir:=filepath.Dir(a.file)
 f,e:=os.CreateTemp(dir,".session-state-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if e=json.NewEncoder(f).Encode(d);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e}
 if e=f.Close();e!=nil{return e}
 if e=os.Rename(f.Name(),a.sessionPath());e!=nil{return e}
 // Sync directory entry on Linux as well.
 df,e:=os.Open(dir);if e!=nil{return e};defer df.Close();return df.Sync()
}
func(a *App) createSession(id string,until time.Time)error{
 a.authMu.Lock();defer a.authMu.Unlock()
 if a.sessions==nil{a.sessions=make(map[string]time.Time)}
 a.pruneSessions(time.Now())
 if len(a.sessions)>=maxSessions{return errSessionLimit}
 a.cancelSessionLocked(id);a.sessions[id]=until
 if e:=a.saveSessionsLocked();e!=nil{delete(a.sessions,id);return e}
 return nil
}
// If a revocation cannot be written, remove the persisted state entirely rather
// than permitting revoked sessions to reappear on restart. Report any failure.
func(a *App) persistRevocationLocked()error{
 if e:=a.saveSessionsLocked();e!=nil{
  if a.durableSessions{_ = os.Remove(a.sessionPath())}
  a.event("session_store_error","",500,0,"revocation_write_failed")
  return e
 }
 return nil
}
