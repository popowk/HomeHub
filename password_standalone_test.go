package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const passwordFixtureBootstrap = "setup password"
const passwordFixtureNext = "新&change=+% pass!"

func passwordFixture(t *testing.T, dir string, standalone bool, origin string) *App {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	a := &App{file: filepath.Join(dir, "services.json"), origin: origin, key: k, password: sha256.Sum256([]byte(passwordFixtureBootstrap)), standaloneWebPassword: standalone, secure: strings.HasPrefix(origin, "https://")}
	if err := a.loadPassword(); err != nil {
		t.Fatal(err)
	}
	if err := a.initSessionState(); err != nil {
		t.Fatal(err)
	}
	return a
}
func passwordFixtureHTTP(a *App, method, path, origin string, cookie *http.Cookie, typ string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, a.origin+path, body)
	r.Header.Set("Origin", origin)
	if typ != "" {
		r.Header.Set("Content-Type", typ)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}
func passwordFixtureLogin(a *App, pw, otp string) *httptest.ResponseRecorder {
	f := url.Values{"password": {pw}}
	if otp != "" {
		f.Set("otp", otp)
	}
	return passwordFixtureHTTP(a, "POST", "/login", a.origin, nil, "application/x-www-form-urlencoded", strings.NewReader(f.Encode()))
}
func passwordFixtureCookie(t *testing.T, a *App, pw, otp string) *http.Cookie {
	t.Helper()
	w := passwordFixtureLogin(a, pw, otp)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 || w.Header().Get("Location") != "/" {
		t.Fatalf("login did not issue session: status=%d", w.Code)
	}
	return w.Result().Cookies()[0]
}
func passwordFixtureChange(a *App, c *http.Cookie, origin, current, next, otp string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"current": current, "next": next, "otp": otp})
	return passwordFixtureHTTP(a, "POST", "/api/security/password", origin, c, "application/json", bytes.NewReader(body))
}
func passwordFixtureSession(t *testing.T, a *App, c *http.Cookie, want int) {
	t.Helper()
	if w := passwordFixtureHTTP(a, "GET", "/api/security", a.origin, c, "", nil); w.Code != want {
		t.Fatalf("session status=%d want=%d", w.Code, want)
	}
}
func TestStandalonePasswordCapabilityIsExplicit(t *testing.T) {
	for _, tt := range []struct {
		standalone, loopback string
		want                 bool
	}{{"", "", false}, {"1", "", false}, {"", "1", false}, {"0", "1", false}, {"1", "true", false}, {"1", "1", true}} {
		if got := standalonePasswordEnabled(tt.standalone, tt.loopback); got != tt.want {
			t.Errorf("%q/%q = %t", tt.standalone, tt.loopback, got)
		}
	}
	dir := t.TempDir()
	a := passwordFixture(t, dir, false, "http://hub.local:8098")
	c := passwordFixtureCookie(t, a, passwordFixtureBootstrap, "")
	read := func() bool {
		t.Helper()
		w := passwordFixtureHTTP(a, "GET", "/api/security", a.origin, c, "", nil)
		var d struct {
			Supported *bool `json:"web_password_supported"`
		}
		if w.Code != 200 || json.NewDecoder(w.Body).Decode(&d) != nil || d.Supported == nil {
			t.Fatal("no capability in security status")
		}
		return *d.Supported
	}
	if read() {
		t.Fatal("bare legacy deployment must not advertise password capability")
	}
	if w := passwordFixtureChange(a, c, a.origin, passwordFixtureBootstrap, passwordFixtureNext, ""); w.Code != 409 {
		t.Fatalf("legacy write status=%d", w.Code)
	}
	a.standaloneWebPassword = true
	if !read() {
		t.Fatal("standalone capability hidden")
	}
	if a.manualUpdateSupported() || a.durableSessions {
		t.Fatal("independent install did not opt in to unrelated supervisor capabilities")
	}
	a.standaloneWebPassword = false
	if err := os.MkdirAll(filepath.Join(dir, "update"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update", "password-capable"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !read() {
		t.Fatal("supported container lost its independent capability")
	}
}
func TestStandalonePasswordPortalRoundTrip(t *testing.T) {
	t.Setenv("HOMEHUB_PERSIST_SESSIONS", "1")
	dir := t.TempDir()
	a := passwordFixture(t, dir, true, "http://hub.local:8098")
	first := passwordFixtureCookie(t, a, passwordFixtureBootstrap, "")
	other := passwordFixtureCookie(t, a, passwordFixtureBootstrap, "")
	if w := passwordFixtureChange(a, nil, a.origin, passwordFixtureBootstrap, passwordFixtureNext, ""); w.Code != 401 {
		t.Fatalf("missing session=%d", w.Code)
	}
	if w := passwordFixtureChange(a, first, "http://other.local", passwordFixtureBootstrap, passwordFixtureNext, ""); w.Code != 403 {
		t.Fatalf("wrong origin=%d", w.Code)
	}
	if w := passwordFixtureChange(a, first, a.origin, "wrong", passwordFixtureNext, ""); w.Code != 401 || w.Header().Get("X-HomeHub-Password-Reason") != "invalid_credentials" {
		t.Fatalf("wrong password=%d", w.Code)
	}
	if w := passwordFixtureChange(a, first, a.origin, passwordFixtureBootstrap, "", ""); w.Code != 400 {
		t.Fatalf("empty new password=%d", w.Code)
	}
	if w := passwordFixtureChange(a, first, a.origin, passwordFixtureBootstrap, strings.Repeat("%", 3000), ""); w.Code != 400 {
		t.Fatalf("unsubmittable new password=%d", w.Code)
	}
	passwordFixtureSession(t, a, other, 200)
	// This is the real browser-facing route and the same HTTP mode as Baota, not
	// a direct call to verifyPassword or persistPassword.
	w := passwordFixtureChange(a, first, a.origin, passwordFixtureBootstrap, passwordFixtureNext, "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatalf("save status=%d", w.Code)
	}
	cc := w.Result().Cookies()
	if len(cc) != 1 || cc[0].Name != first.Name || cc[0].MaxAge != -1 || !cc[0].HttpOnly || cc[0].SameSite != http.SameSiteStrictMode || cc[0].Secure {
		t.Fatal("wrong HTTP expiry cookie")
	}
	passwordFixtureSession(t, a, first, 401)
	passwordFixtureSession(t, a, other, 401)
	if passwordFixtureLogin(a, passwordFixtureBootstrap, "").Code != 401 {
		t.Fatal("bootstrap password still worked after rotation")
	}
	current := passwordFixtureCookie(t, a, passwordFixtureNext, "")
	passwordFixtureSession(t, a, current, 200)
	restarted := passwordFixture(t, dir, true, a.origin)
	passwordFixtureSession(t, restarted, first, 401)
	passwordFixtureSession(t, restarted, other, 401)
	if passwordFixtureLogin(restarted, passwordFixtureBootstrap, "").Code != 401 {
		t.Fatal("restart restored the bootstrap password")
	}
	current = passwordFixtureCookie(t, restarted, passwordFixtureNext, "")
	passwordFixtureSession(t, restarted, current, 200)
	raw, err := os.ReadFile(a.passwordPath())
	if err != nil {
		t.Fatal(err)
	}
	var v PasswordRecord
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := v.decode(); !ok {
		t.Fatal("invalid verifier")
	}
	if bytes.Contains(raw, []byte(passwordFixtureNext)) || bytes.Contains(raw, []byte(passwordFixtureBootstrap)) {
		t.Fatal("plaintext saved")
	}
	if i, err := os.Stat(a.passwordPath()); err != nil || i.Mode().Perm() != 0600 {
		t.Fatal("password file must be private")
	}
}
func TestPasswordRotationFailuresDoNotSilentlyCommit(t *testing.T) {
	a := passwordFixture(t, t.TempDir(), true, "https://hub.local")
	c := passwordFixtureCookie(t, a, passwordFixtureBootstrap, "")
	// A conflicting directory prevents the file rename; no credential was saved.
	if err := os.Mkdir(a.passwordPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if w := passwordFixtureChange(a, c, a.origin, passwordFixtureBootstrap, passwordFixtureNext, ""); w.Code != 500 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("pre-rename write failure=%d", w.Code)
	}
	if a.storedPassword != nil {
		t.Fatal("write failure changed verifier in memory")
	}
	passwordFixtureSession(t, a, c, 200)
	if err := os.Remove(a.passwordPath()); err != nil {
		t.Fatal(err)
	}
	if paths, err := filepath.Glob(filepath.Join(filepath.Dir(a.file), ".password-*")); err != nil || len(paths) != 0 {
		t.Fatal("dangling password temp file")
	}
	// Unlike a pre-rename write failure, successful rotation with a failed
	// session-store update has already changed the password and must revoke logins.
	a.durableSessions = true
	a.sessionRoot = []byte("test-only-session-binding-key")
	if err := os.Mkdir(a.sessionPath(), 0700); err != nil {
		t.Fatal(err)
	}
	w := passwordFixtureChange(a, c, a.origin, passwordFixtureBootstrap, passwordFixtureNext, "")
	if w.Code != 500 || w.Header().Get("X-HomeHub-Password-Reason") != "changed_storage_warning" || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("missing committed-rotation warning")
	}
	passwordFixtureSession(t, a, c, 401)
	if !a.verifyPassword(passwordFixtureNext) || a.verifyPassword(passwordFixtureBootstrap) {
		t.Fatal("partially committed state must use new password")
	}
}
func TestPasswordRotationUsesFreshOTPAndRateLimit(t *testing.T) {
	a := passwordFixture(t, t.TempDir(), true, "https://hub.local")
	c := passwordFixtureCookie(t, a, passwordFixtureBootstrap, "")
	a.totpSecret = []byte("test-only-otp-material")
	if w := passwordFixtureChange(a, c, a.origin, passwordFixtureBootstrap, passwordFixtureNext, "invalid"); w.Code != 401 {
		t.Fatalf("invalid OTP=%d", w.Code)
	}
	// Existing sessions cannot reuse a code consumed during login.
	step := time.Now().Unix() / 30
	a.lastTOTPStep = step
	if w := passwordFixtureChange(a, c, a.origin, passwordFixtureBootstrap, passwordFixtureNext, totpCode(a.totpSecret, step)); w.Code != 401 {
		t.Fatalf("reused OTP=%d", w.Code)
	}
	passwordFixtureSession(t, a, c, 200)
	a.failures = 10
	a.reset = time.Now().Add(time.Minute)
	if w := passwordFixtureChange(a, c, a.origin, passwordFixtureBootstrap, passwordFixtureNext, totpCode(a.totpSecret, step+1)); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("shared rate limit not enforced")
	}
	a.failures = 0
	if w := passwordFixtureChange(a, c, a.origin, passwordFixtureBootstrap, passwordFixtureNext, totpCode(a.totpSecret, step+1)); w.Code != 200 {
		t.Fatalf("fresh OTP=%d", w.Code)
	}
}

func TestPasswordRotationCancelsStreamsAndBindsDurableSessions(t *testing.T) {
	t.Setenv("HOMEHUB_PERSIST_SESSIONS", "1")
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "update"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update", "session-capable"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := passwordFixture(t, dir, true, "https://hub.local")
	if !a.durableSessions {
		t.Fatal("durable fixture disabled")
	}
	first := passwordFixtureCookie(t, a, passwordFixtureBootstrap, "")
	other := passwordFixtureCookie(t, a, passwordFixtureBootstrap, "")
	before, err := os.ReadFile(a.sessionPath())
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", a.origin+"/p/openwrt/", nil)
	r.AddCookie(other)
	stream, end, ok := a.bindProxySession(r)
	defer end()
	if !ok {
		t.Fatal("valid initial session refused")
	}
	if w := passwordFixtureChange(a, first, a.origin, passwordFixtureBootstrap, passwordFixtureNext, ""); w.Code != 200 {
		t.Fatalf("rotation=%d", w.Code)
	}
	select {
	case <-stream.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("existing proxy session still streaming")
	}
	// A stale session-state file must not revive old sessions, even if recovered
	// after the successful credential change but before session revocation reached disk.
	if err := os.WriteFile(a.sessionPath(), before, 0600); err != nil {
		t.Fatal(err)
	}
	restarted := passwordFixture(t, dir, true, a.origin)
	passwordFixtureSession(t, restarted, first, 401)
	passwordFixtureSession(t, restarted, other, 401)
	fresh := passwordFixtureCookie(t, restarted, passwordFixtureNext, "")
	passwordFixtureSession(t, passwordFixture(t, dir, true, a.origin), fresh, 200)
}
