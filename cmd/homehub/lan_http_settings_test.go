package main

import (
	"crypto/sha256"
	"encoding/json"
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

func TestAppLANSuggestionOnlyForDirectEligiblePrivateRequest(t *testing.T) {
	const addr = "http://192.168.2.1:8098"
	for _, c := range []struct {
		name, host, peer, expected string
		change                     func(*App, *http.Request)
	}{
		{"narrow", addr, "192.168.2.25:1234", "192.168.2.0/27", nil},
		{"same /24", addr, "192.168.2.250:1234", "192.168.2.0/24", nil},
		{"different /24", addr, "192.168.3.25:1234", "", nil},
		{"private Docker peer", addr, "172.17.0.1:1234", "", nil},
		{"self", addr, "192.168.2.1:1234", "", nil},
		{"loopback", addr, "127.0.0.1:1234", "", nil},
		{"public", addr, "203.0.113.8:1234", "", nil},
		{"not literal", "http://portal.test", "192.168.2.25:1234", "", nil},
		{"TLS", "https://192.168.2.1:8098", "192.168.2.25:1234", "", nil},
		{"secure", addr, "192.168.2.25:1234", "", func(a *App, _ *http.Request) { a.secure = true }},
		{"disabled", addr, "192.168.2.25:1234", "", func(a *App, _ *http.Request) { a.disableSharedProxy = true }},
		{"invalid env", addr, "192.168.2.25:1234", "", func(a *App, _ *http.Request) { a.lanHTTPClientConfigInvalid = true }},
		{"managed", addr, "192.168.2.25:1234", "", func(a *App, _ *http.Request) { a.lanHTTPAdaptSubnet, _ = parseLANHTTPSubnet("192.168.2.0/24") }},
		{"different configured origin", addr, "192.168.2.25:1234", "", func(a *App, _ *http.Request) { a.origin = "http://192.168.2.1:9999" }},
		{"forwarded", addr, "192.168.2.25:1234", "", func(_ *App, r *http.Request) { r.Header.Set("X-Forwarded-For", "192.168.2.23") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &App{}
			r := httptest.NewRequest("GET", c.host+"/api/lan-http", nil)
			r.RemoteAddr = c.peer
			if c.change != nil {
				c.change(a, r)
			}
			got, _ := a.appLANSetup(r, lanHTTPSettings{})
			if c.expected == "" {
				if got != nil {
					t.Fatal("unsafe suggestion", got)
				}
			} else if got == nil || got.Origin != c.host || got.Subnet != c.expected {
				t.Fatalf("wrong suggested range: %+v", got)
			}
		})
	}
}

func TestAppLANSuggestionRequiresConfirmationAndActivatesSameTabProxy(t *testing.T) {
	const addr = "http://192.168.2.1:8098"
	const peer = "192.168.2.25:1234"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head></head><body>Fixture</body></html>"))
	}))
	defer upstream.Close()
	s := Service{ID: "openwrt", Name: "OpenWrt", URL: upstream.URL, Mode: "adapt", TopNav: "on"}
	a := &App{services: []Service{s}, file: filepath.Join(t.TempDir(), "services.json"), key: []byte("fixture-key"), password: sha256.Sum256([]byte("fixture-password"))}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("test", until)
	token := until.Format(time.RFC3339) + ".test"
	send := func(path, body, client string, signed bool) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, addr+path, strings.NewReader(body))
		r.RemoteAddr = client
		if signed {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		if method == "POST" {
			r.Header.Set("Origin", addr)
		}
		if path == "/p/openwrt/" {
			r.Header.Set("Sec-Fetch-Dest", "document")
			r.Header.Set("Sec-Fetch-Mode", "navigate")
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	if got := send("/api/lan-http", "", peer, false); got.Code != 401 || strings.Contains(got.Body.String(), "suggestion") {
		t.Fatal(got.Code)
	}
	get := func() *lanHTTPSettings {
		w := send("/api/lan-http", "", peer, true)
		var data struct {
			Suggestion *lanHTTPSettings `json:"suggestion"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return data.Suggestion
	}
	suggestion := get()
	if suggestion == nil || suggestion.Origin != addr || suggestion.Subnet != "192.168.2.0/27" || a.appLANSettings() != (lanHTTPSettings{}) {
		t.Fatal("invalid or applied proposal")
	}
	if w := send("/p/openwrt/", "", peer, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	save := func(password string, ack bool, client string) int {
		body, _ := json.Marshal(map[string]any{"settings": suggestion, "password": password, "lan_only": ack})
		return send("/api/lan-http", string(body), client, true).Code
	}
	if save("fixture-password", false, peer) != 400 || save("wrong", true, peer) != 401 || save("fixture-password", true, "192.168.2.45:1234") != 400 {
		t.Fatal("unconfirmed, invalid credential or changed peer accepted")
	}
	if w := send("/p/openwrt/", "", peer, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if save("fixture-password", true, peer) != 200 || get() != nil {
		t.Fatal("settings not saved or existing settings superseded")
	}
	if w := send("/api/config", "", peer, true); w.Code != 200 || !strings.Contains(w.Body.String(), `"adaptive_proxy_status":"lan_http_ready"`) || !strings.Contains(w.Body.String(), `"origin_ready":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := send("/p/openwrt/", "", peer, true); w.Code != 200 || !strings.Contains(w.Body.String(), "Fixture") || !strings.Contains(w.Body.String(), addr+"/p/openwrt/") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := send("/p/openwrt/", "", "192.168.2.45:1234", true); w.Code != 403 {
		t.Fatal("outside approved subnet", w.Code)
	}
}
