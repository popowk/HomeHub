package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTopNavConfigAppliesToAuthenticatedPagesAndPersists(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "192.168.2.2" {
			t.Errorf("wrong upstream: %s", r.Host)
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><head><base href="https://elsewhere.invalid/"></head><body>device</body>`)
	}))
	defer upstream.Close()
	const origin = "https://hub.test"
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), origin: origin, secure: true, key: []byte("fixture-key")}
	// Keep normal private IP config checks. Dial only the isolated fixture.
	a.upstreamTransport().DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "192.168.2.2:80" {
			return nil, fmt.Errorf("unknown target")
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	request := func(path, raw, source string, auth bool) *httptest.ResponseRecorder {
		method := "GET"
		if raw != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, origin+path, strings.NewReader(raw))
		if source != "" {
			r.Header.Set("Origin", source)
		}
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	const config = "/api/config"
	const mode = `[{"id":"openwrt","name":"OpenWrt","url":"http://192.168.2.2","mode":"adapt"`
	const on = mode + `,"top_nav":"on"}]`
	const off = mode + `,"top_nav":"off"}]`
	const inherited = mode + `}]`
	const nav = `id="homehub-device-top-nav"`
	if w := request(config, on, origin, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request(config, on, "https://elsewhere.invalid", true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request(config, on, "", true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := request(config, on, origin, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(config, "", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"top_nav":"on"`) || !strings.Contains(w.Body.String(), `"origin_ready":true`) {
		t.Fatal(w.Body.String())
	}
	if w := request("/p/openwrt/", "", "", true); w.Code != 200 || strings.Count(w.Body.String(), nav) != 1 || !strings.Contains(w.Body.String(), `href="https://hub.test/p/openwrt/"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(deviceTopNavCSSPath, "", "", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, bad := range []string{mode + `,"top_nav":"yes"}]`, mode + `,"top_nav":true}]`, strings.Replace(on, "adapt", "direct", 1), on + ` []`} {
		if w := request(config, bad, origin, true); w.Code != 400 {
			t.Fatal("bad setting accepted", w.Code, bad)
		}
	}
	b, e := os.ReadFile(a.file)
	var restored []Service
	if e != nil || json.Unmarshal(b, &restored) != nil || validate(restored) != nil || len(restored) != 1 || restored[0].TopNav != "on" {
		t.Fatal("choice not durable")
	}
	if w := request("/api/config/export", "", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "top_nav") {
		t.Fatal("choice missing from export")
	}
	a.origin = ""
	if w := request("/p/openwrt/", "", "", true); w.Code != 200 || strings.Contains(w.Body.String(), nav) {
		t.Fatal("unconfigured Host trusted", w.Code)
	}
	a.origin = origin
	a.disableSharedProxy = true
	if w := request("/p/openwrt/", "", "", true); w.Code != 403 {
		t.Fatal("shared proxy disabled", w.Code)
	}
	a.disableSharedProxy = false
	a.secure = false
	if w := request("/p/openwrt/", "", "", true); w.Code != 403 {
		t.Fatal("nav must not grant LAN proxy access", w.Code)
	}
	a.secure = true
	a.deviceTopNav = map[string]bool{"openwrt": true}
	if w := request(config, off, origin, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := request("/p/openwrt/", "", "", true); w.Code != 200 || strings.Contains(w.Body.String(), nav) {
		t.Fatal("explicit off ignored", w.Code)
	}
	if w := request(deviceTopNavCSSPath, "", "", true); w.Code != 404 {
		t.Fatal("stylesheet still active", w.Code)
	}
	if w := request(config, inherited, origin, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := request("/p/openwrt/", "", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), nav) {
		t.Fatal("environment default lost", w.Code)
	}
	if w := request(config, "", "", true); !strings.Contains(w.Body.String(), `"defaults":["openwrt"]`) {
		t.Fatal("missing default preview")
	}
}

func TestTopNavIncludesNinthInheritedDeviceAndRejectsStaleResponse(t *testing.T) {
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), origin: "https://hub.test", secure: true}
	r := httptest.NewRequest("GET", "https://hub.test/p/d0/", nil)
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	var services []Service
	for i := 0; i < 9; i++ {
		services = append(services, Service{ID: fmt.Sprintf("d%d", i), Name: "Fixture", URL: "http://192.168.1.1", Mode: adaptiveMode, TopNav: "on"})
	}
	if err := a.save(services); err != nil {
		t.Fatal(err)
	}
	services[8].TopNav = ""
	if err := a.save(services); err != nil {
		t.Fatal(err)
	}
	if n := a.buildDeviceTopNav(r, services[0]); n == nil || strings.Count(n.markup, `/p/d`) != 8 {
		t.Fatal("expected eight links")
	}
	stale := services[0]
	stale.URL = "http://192.168.1.2"
	if a.buildDeviceTopNav(r, stale) != nil {
		t.Fatal("stale navigation shown")
	}
	a.deviceTopNav = map[string]bool{"d8": true}
	if n := a.buildDeviceTopNav(r, services[0]); n == nil || strings.Count(n.markup, "/p/d") != 9 || !a.deviceTopNavStyleAvailable(r) {
		t.Fatal("missing ninth link")
	}
	if err := a.save(services); err != nil {
		t.Fatal(err)
	}
}

func TestTopNavUsesOnlyVerifiedEntry(t *testing.T) {
	const endpoint = "http://192.168.2.1:8098"
	s := Service{ID: "openwrt", Name: "OpenWrt", Mode: adaptiveMode, URL: "http://192.168.2.2", TopNav: "on"}
	a := &App{services: []Service{s}}
	r := httptest.NewRequest("GET", endpoint+"/p/openwrt/", nil)
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.RemoteAddr = "192.168.2.8:1234"
	if a.buildDeviceTopNav(r, s) != nil {
		t.Fatal("request host became a trusted origin")
	}
	if err := a.setAppLAN(lanHTTPSettings{Origin: endpoint, Subnet: "192.168.2.0/24"}, false); err != nil {
		t.Fatal(err)
	}
	if n := a.buildDeviceTopNav(r, s); n == nil || !strings.Contains(n.markup, endpoint+"/p/openwrt/") || !a.deviceTopNavStyleAvailable(r) {
		t.Fatal("saved LAN origin not used")
	}
	r.Header.Set("Forwarded", "for=192.168.2.8")
	if a.buildDeviceTopNav(r, s) != nil || a.deviceTopNavStyleAvailable(r) {
		t.Fatal("forwarded client trusted")
	}
	r.Header.Del("Forwarded")
	r.Host = "192.168.2.9:8098"
	if a.buildDeviceTopNav(r, s) != nil || a.deviceTopNavStyleAvailable(r) {
		t.Fatal("changed Host trusted")
	}
	a.origin = endpoint
	if err := a.putExternalEntry(externalEntry{Origin: "https://hub.test", Peer: "192.168.2.10"}, false); err != nil {
		t.Fatal(err)
	}
	r.Host = "hub.test"
	r.Header.Set("X-Forwarded-Proto", "https")
	if a.buildDeviceTopNav(r, s) != nil {
		t.Fatal("untrusted proxy accepted")
	}
	r.RemoteAddr = "192.168.2.10:1234"
	if n := a.buildDeviceTopNav(r, s); n == nil || strings.Contains(n.markup, endpoint) || !strings.Contains(n.markup, "https://hub.test/p/openwrt/") {
		t.Fatal("wrong external origin")
	}
}
