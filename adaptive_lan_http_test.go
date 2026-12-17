package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLANHTTPClientListDefaultsOffAndRejectsInvalidEntries(t *testing.T) {
	for _, raw := range []string{"", "   "} {
		clients, err := parseLANHTTPClients(raw)
		if err != nil || len(clients) != 0 {
			t.Fatalf("empty allowlist must be disabled: %v", err)
		}
	}
	for _, raw := range []string{
		"127.0.0.1", "::1", "::ffff:192.168.2.10", "198.51.100.10", "169.254.1.10",
		"192.168.2.0/24", "*", "192.168.2.10,", "192.168.2.10, 2001:db8::10", "100.64.1.10",
		strings.Repeat("192.168.2.10,", 16) + "192.168.2.11",
	} {
		clients, err := parseLANHTTPClients(raw)
		if err == nil || len(clients) != 0 {
			t.Fatalf("invalid list should fail as a whole: %q", raw)
		}
	}
	clients, err := parseLANHTTPClients(" 192.168.2.10 , 10.0.0.9, 172.16.10.3 ")
	if err != nil || len(clients) != 3 {
		t.Fatal(clients, err)
	}
}

func TestAdaptiveLANHTTPOnlyAllowsAuthenticatedDirectListedClients(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected edge credential")
		}
		if _, err := r.Cookie(cookieName); err == nil {
			t.Error("portal session was forwarded")
		}
		w.Write([]byte("fixture"))
	}))
	defer upstream.Close()
	clients, err := parseLANHTTPClients("192.168.2.10")
	if err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		name, origin, host, peer, originHeader, forwardingHeader string
		signedIn                                                 bool
		wantConfig                                               string
		wantCode                                                 int
	}{
		{"direct approved client", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.10:20341", "", "", true, "lan_http_ready", 200},
		{"no portal session", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.10:20341", "", "", false, "", 401},
		{"different LAN peer", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.11:20341", "", "", true, "lan_http_unavailable", 403},
		{"public peer", "http://192.168.2.1:8098", "192.168.2.1:8098", "198.51.100.10:20341", "", "", true, "lan_http_unavailable", 403},
		{"loopback proxy peer", "http://192.168.2.1:8098", "192.168.2.1:8098", "127.0.0.1:20341", "", "", true, "lan_http_unavailable", 403},
		{"IPv6 mapped peer", "http://192.168.2.1:8098", "192.168.2.1:8098", "[::ffff:192.168.2.10]:20341", "", "", true, "lan_http_unavailable", 403},
		{"different host", "http://192.168.2.1:8098", "home.example.test:8098", "192.168.2.10:20341", "", "", true, "lan_http_unavailable", 403},
		{"different port", "http://192.168.2.1:8098", "192.168.2.1:8080", "192.168.2.10:20341", "", "", true, "lan_http_unavailable", 403},
		{"no explicit LAN origin", "", "192.168.2.1:8098", "192.168.2.10:20341", "", "", true, "lan_http_unavailable", 403},
		{"public-style origin refused", "http://home.example.test", "home.example.test", "192.168.2.10:20341", "", "", true, "lan_http_unavailable", 403},
		{"forwarded metadata", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.10:20341", "", "Forwarded", true, "lan_http_unavailable", 403},
		{"via metadata", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.10:20341", "", "Via", true, "lan_http_unavailable", 403},
		{"forwarding metadata ignored as identity", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.11:20341", "", "X-Forwarded-For", true, "lan_http_unavailable", 403},
		{"real IP metadata", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.10:20341", "", "X-Real-IP", true, "lan_http_unavailable", 403},
		{"keep origin validation", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.10:20341", "https://other.example.test", "", true, "", 403},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			a := &App{services: []Service{{ID: "nas", Name: "Fixture", URL: upstream.URL, Mode: adaptiveMode}}, key: []byte("fixture-key"), origin: fixture.origin, lanHTTPAdaptClients: clients}
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			a.addSession("fixture", until)
			token := until.Format(time.RFC3339) + ".fixture"
			get := func(path string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("GET", "http://"+fixture.host+path, nil)
				r.RemoteAddr = fixture.peer
				if fixture.forwardingHeader != "" {
					r.Header.Set(fixture.forwardingHeader, "192.168.2.10")
				}
				if fixture.originHeader != "" {
					r.Header.Set("Origin", fixture.originHeader)
				}
				if fixture.signedIn {
					r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
				}
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				return w
			}
			before := requests.Load()
			if fixture.wantConfig != "" {
				result := get("/api/config")
				var cfg struct {
					Status string `json:"adaptive_proxy_status"`
				}
				if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &cfg) != nil || cfg.Status != fixture.wantConfig {
					t.Fatalf("unexpected readiness: %d %s", result.Code, result.Body.String())
				}
			}
			result := get("/p/nas/")
			if result.Code != fixture.wantCode {
				t.Fatal(result.Code, result.Body.String())
			}
			if fixture.wantCode == 200 {
				if requests.Load() != before+1 || result.Body.String() != "fixture" {
					t.Fatal("approved route did not reach its upstream")
				}
			} else if requests.Load() != before {
				t.Fatal("failed request attempted upstream")
			}
		})
	}
}
