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

func TestAppLANHTTPSettingsRequireExplicitTrustedEntryAndPassword(t *testing.T) {
	const endpoint = "http://192.168.2.1:8098"
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), key: []byte("fixture"), password: sha256.Sum256([]byte("fixture-password"))}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	makeRequest := func(path string, body string, peer string, signed bool) *http.Request {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, endpoint+path, strings.NewReader(body))
		r.RemoteAddr = peer
		if method == "POST" {
			r.Header.Set("Origin", endpoint)
		}
		if signed {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		return r
	}
	call := func(r *http.Request) int { w := httptest.NewRecorder(); a.ServeHTTP(w, r); return w.Code }
	proposal := `{"settings":{"origin":"http://192.168.2.1:8098","subnet":"192.168.2.0/24"},"password":"fixture-password","lan_only":true}`
	if got := a.adaptiveProxyStatus(makeRequest("/", "", "192.168.2.25:1234", true)); got != "secure_cookie_disabled" {
		t.Fatal(got)
	}
	if got := call(makeRequest("/api/lan-http", proposal, "192.168.2.25:1234", false)); got != 401 {
		t.Fatal(got)
	}
	if got := call(makeRequest("/api/lan-http", strings.Replace(proposal, `"lan_only":true`, `"lan_only":false`, 1), "192.168.2.25:1234", true)); got != 400 {
		t.Fatal(got)
	}
	if got := call(makeRequest("/api/lan-http", strings.Replace(proposal, "fixture-password", "wrong", 1), "192.168.2.25:1234", true)); got != 401 {
		t.Fatal(got)
	}
	if got := call(makeRequest("/api/lan-http", proposal, "192.168.2.25:1234", true)); got != 200 {
		t.Fatal(got)
	}
	b := &App{file: a.file}
	if err := b.loadAppLAN(); err != nil {
		t.Fatal(err)
	}
	for _, peer := range []string{"192.168.2.25:1234", "192.168.2.250:1234"} {
		r := makeRequest("/", "", peer, true)
		if b.trustedLANHTTPOrigin(r) != endpoint || b.adaptiveProxyStatus(r) != "lan_http_ready" {
			t.Fatal(peer)
		}
		r.Header.Set("X-Forwarded-For", "192.168.2.25")
		if b.allowLANHTTPAdapt(r) {
			t.Fatal("forwarded peer accepted")
		}
	}
	for _, peer := range []string{"192.168.3.25:1234", "203.0.113.2:1234", "192.168.2.1:1234"} {
		if b.allowLANHTTPAdapt(makeRequest("/", "", peer, true)) {
			t.Fatal(peer)
		}
	}
	b.origin = "https://homehub.example"
	if b.allowLANHTTPAdapt(makeRequest("/", "", "192.168.2.25:1234", true)) {
		t.Fatal("existing origin overridden")
	}
	if got := call(makeRequest("/api/lan-http", `{"settings":{},"password":"fixture-password"}`, "192.168.2.25:1234", true)); got != 200 {
		t.Fatal(got)
	}
	if a.allowLANHTTPAdapt(makeRequest("/", "", "192.168.2.25:1234", true)) {
		t.Fatal("still enabled")
	}
}
