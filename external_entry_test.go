package main

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfiguredHTTPSIngressLoginAndProxyWithoutRelaxingOtherOrigins(t *testing.T) {
	const ext = "https://hub.example:8443"
	a := &App{origin: "http://192.168.2.1:8098", key: []byte("fixture"), password: sha256.Sum256([]byte("secret"))}
	if err := a.putExternalEntry(externalEntry{ext, "192.168.2.50"}, false); err != nil {
		t.Fatal(err)
	}
	perform := func(peer, wrapper, host, origin string) (*httptest.ResponseRecorder, *http.Request) {
		r := httptest.NewRequest("POST", "http://192.168.2.1:8098/login", strings.NewReader("password=secret"))
		r.RemoteAddr = peer
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if wrapper != "" {
			r.Header.Set("X-Forwarded-Proto", wrapper)
		}
		if host != "" {
			r.Header.Set("X-Forwarded-Host", host)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w, r
	}
	for _, tc := range []struct{ peer, proto, host, origin, want string }{
		{"192.168.2.88:32100", "https", "hub.example:8443", ext, "external_proxy_untrusted"},
		{"192.168.2.50:32100", "http", "hub.example:8443", ext, "external_https_required"},
		{"192.168.2.50:32100", "https,http", "hub.example:8443", ext, "external_https_required"},
		{"192.168.2.50:32100", "https", "hub.example", ext, "external_host_mismatch"},
		{"192.168.2.50:32100", "https", "hub.example:8443", "https://other.example", "origin_mismatch"},
	} {
		w, _ := perform(tc.peer, tc.proto, tc.host, tc.origin)
		if w.Code != 403 || w.Header().Get("X-HomeHub-Auth-Reason") != tc.want {
			t.Fatalf("wanted %s: %d %s", tc.want, w.Code, w.Header().Get("X-HomeHub-Auth-Reason"))
		}
	}
	w, r := perform("192.168.2.50:32100", "https", "hub.example:8443", ext)
	if w.Code != 303 || len(w.Result().Cookies()) != 1 || !w.Result().Cookies()[0].Secure {
		t.Fatalf("secure proxy login: %d %s", w.Code, w.Header())
	}
	if a.adaptiveProxyStatus(r) != "ready" {
		t.Fatal("verified HTTPS did not allow configured proxy")
	}
	w, _ = perform("192.168.2.88:32100", "", "", "http://192.168.2.1:8098")
	if w.Code != 303 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].Secure {
		t.Fatalf("LAN login changed: %d", w.Code)
	}
}
func TestExternalEntryRequiresReauthAndPersistsWithoutOriginEnvChange(t *testing.T) {
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), origin: "http://192.168.2.1:8098", key: []byte("fixture"), password: sha256.Sum256([]byte("secret"))}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	post := func(c string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", a.origin+"/api/external-entry", strings.NewReader(c))
		r.Header.Set("Origin", a.origin)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	for _, invalid := range []externalEntry{
		{"http://hub.example", "192.168.2.10"},
		{"https://evil.example/path", "192.168.2.10"},
		{"https://*.hub.example", "192.168.2.10"},
		{"https://hub.example", "0.0.0.0"},
		{"https://hub.example", "198.51.100.11"},
	} {
		if invalid.valid() {
			t.Fatal(invalid)
		}
	}
	const req = `{"settings":{"origin":"https://hub.example:8443","proxy_ip":"192.168.2.50"},"password":"secret"}`
	if w := post(strings.Replace(req, "secret", "wrong", 1)); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := post(req); w.Code != 200 || !strings.Contains(w.Body.String(), "true") {
		t.Fatal(w.Code, w.Body.String())
	}
	if a.origin != "http://192.168.2.1:8098" {
		t.Fatal("original origin changed")
	}
	b := &App{file: a.file}
	if e := b.loadExternalEntry(); e != nil || b.externalEntryConfig().Origin != "https://hub.example:8443" {
		t.Fatal(e, b.externalEntryConfig())
	}
	if w := post(req); w.Code != 401 {
		t.Fatal("old session not revoked", w.Code)
	}
}

func TestDirectHTTPSLoginDetectsTransportWithoutForwardedTrust(t *testing.T) {
	a := &App{key: []byte("fixture"), password: sha256.Sum256([]byte("secret"))}
	for _, tc := range []struct {
		target, origin, site string
		code                 int
	}{
		{"https://hub.example:8443", "https://hub.example:8443", "same-origin", 303},
		{"https://hub.example:8443", "https://other.example:8443", "", 403},
		{"https://hub.example:8443", "https://hub.example:8443", "cross-site", 403},
		{"http://hub.example:8443", "https://hub.example:8443", "same-origin", 403},
	} {
		r := httptest.NewRequest("POST", tc.target+"/login", strings.NewReader("password=secret"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		if r.TLS == nil {
			r.Header.Set("X-Forwarded-Proto", "https")
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("%+v: got %d", tc, w.Code)
		}
		if tc.code == 303 {
			cs := w.Result().Cookies()
			if len(cs) != 1 || !cs[0].Secure || cs[0].SameSite != http.SameSiteStrictMode {
				t.Fatal("direct HTTPS must set a secure, strict login cookie")
			}
		}
	}
}
