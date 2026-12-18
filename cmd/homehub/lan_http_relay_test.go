package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDedicatedLoopbackLANRelay(t *testing.T) {
	const origin = "http://192.168.2.3:8098"
	key := strings.Repeat("ab", 32)
	config := func(k, scope, gateway, entry string, standalone, local, insecure bool) lanHTTPRelay {
		return configureLANHTTPRelay(k, scope, gateway, entry, standalone, local, insecure)
	}
	relay := config(key, "192.168.2.0/24", "192.168.2.1", origin, true, true, true)
	if !relay.enabled {
		t.Fatal("dedicated private relay configuration was rejected")
	}
	for _, bad := range []lanHTTPRelay{
		config(key, "0.0.0.0/0", "192.168.2.1", origin, true, true, true),
		config(key, "192.168.3.0/24", "192.168.2.1", origin, true, true, true),
		config(key, "192.168.2.0/24", "", origin, true, true, true),
		config(key, "192.168.2.0/24", "192.168.2.3", origin, true, true, true),
		config(key, "192.168.2.0/24", "192.168.2.1", origin, false, true, true),
		config(key, "192.168.2.0/24", "192.168.2.1", origin, true, false, true),
		config(key, "192.168.2.0/24", "192.168.2.1", origin, true, true, false),
		config(key, "192.168.2.0/24", "192.168.2.1", "http://other.example", true, true, true),
		config(key[:16], "192.168.2.0/24", "192.168.2.1", origin, true, true, true),
	} {
		if bad.enabled || !bad.invalid {
			t.Fatal("accepted overbroad or insufficient relay configuration")
		}
	}
	var hits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		for k := range r.Header {
			if isLANRelayHeader(k) {
				t.Error("local ingress assertion reached the upstream")
			}
		}
		if _, err := r.Cookie(cookieName); err == nil {
			t.Error("HomeHub cookie reached device")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Write([]byte("<!doctype html><body><a href=/status>status</a></body>"))
	}))
	defer upstream.Close()
	a := &App{origin: origin, lanRelay: relay, key: []byte("fixture"), services: []Service{
		{ID: "router", Name: "Router fixture", URL: upstream.URL, Mode: "auto", TopNav: "on"},
		{ID: "another", Name: "Another fixture", URL: "http://192.168.2.6", Mode: "auto", TopNav: "on"},
	}}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	raw := until.Format(time.RFC3339) + ".fixture"
	auth := &http.Cookie{Name: cookieName, Value: raw + "." + a.sign(raw)}
	req := func(fn func(*http.Request), loggedIn bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", origin+"/p/router/", nil)
		r.RemoteAddr = "127.0.0.1:39500"
		r.Header.Set(lanRelayKeyHeader, key)
		r.Header.Set(lanRelayIPHeader, "192.168.2.70")
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		if loggedIn {
			r.AddCookie(auth)
		}
		if fn != nil {
			fn(r)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	for label, f := range map[string]func(*http.Request){
		"direct client with key":  func(r *http.Request) { r.RemoteAddr = "192.168.2.66:50000" },
		"missing key":             func(r *http.Request) { r.Header.Del(lanRelayKeyHeader) },
		"bad key":                 func(r *http.Request) { r.Header.Set(lanRelayKeyHeader, strings.Repeat("cd", 32)) },
		"repeated key":            func(r *http.Request) { r.Header.Add(lanRelayKeyHeader, key) },
		"repeated client":         func(r *http.Request) { r.Header.Add(lanRelayIPHeader, "192.168.2.71") },
		"outside subnet":          func(r *http.Request) { r.Header.Set(lanRelayIPHeader, "192.168.3.1") },
		"router masquerade":       func(r *http.Request) { r.Header.Set(lanRelayIPHeader, "192.168.2.1") },
		"self":                    func(r *http.Request) { r.Header.Set(lanRelayIPHeader, "192.168.2.3") },
		"forged forwarding chain": func(r *http.Request) { r.Header.Set("X-Forwarded-For", "192.168.2.70") },
		"wrong authority":         func(r *http.Request) { r.Host = "192.168.2.3:8099" },
		"wrong origin":            func(r *http.Request) { r.Header.Set("Origin", "http://example.invalid") },
	} {
		t.Run(label, func(t *testing.T) {
			if got := req(f, true).Code; got != 403 {
				t.Fatalf("web proxy admitted untrusted request, status=%d", got)
			}
		})
	}
	if w := req(nil, false); w.Code != 401 {
		t.Fatalf("relay without session must fail, status=%d", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a blocked request reached the device")
	}
	w := req(nil, true)
	if w.Code != 200 || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" ||
		!strings.Contains(w.Body.String(), "/p/router/status") ||
		!strings.Contains(w.Body.String(), "/p/another/") ||
		!strings.Contains(w.Body.String(), "homehub-device-top-nav") || hits.Load() != 1 {
		t.Fatalf("authorized same-tab proxy failed: %d", w.Code)
	}
}
