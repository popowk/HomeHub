package main

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAutomaticHTTPSIngressLoginAndProxyWithoutRelaxingOtherOrigins(t *testing.T) {
	const ext = "https://hub.example:8443"
	a := &App{origin: "http://192.168.2.1:8098", key: []byte("fixture"), password: sha256.Sum256([]byte("secret"))}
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
		{"203.0.113.88:32100", "https", "hub.example:8443", ext, "proxy_transport_invalid"},
		{"192.168.2.50:32100", "http", "hub.example:8443", ext, "origin_mismatch"},
		{"192.168.2.50:32100", "https,http", "hub.example:8443", ext, "proxy_protocol_invalid"},
		{"192.168.2.50:32100", "https", "hub.example", ext, "origin_mismatch"},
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

func TestAutomaticOriginPerRequest(t *testing.T) {
	a := &App{origin: "http://192.168.2.3:8098"}
	for _, tc := range []struct{ host, forwarded, peer, want string }{
		{"first.example", "first.example", "127.0.0.1:4567", "https://first.example"},
		{"second.example:9443", "", "192.168.1.49:1000", "https://second.example:9443"},
		{"first.example:443", "FIRST.EXAMPLE", "[::1]:5678", "https://first.example"},
		{"first.example", "second.example", "127.0.0.1:4567", ""},
		{"bad.example:99999", "", "127.0.0.1:4567", ""},
		{"first.example", "evil.example/", "127.0.0.1:4567", ""},
		{"first.example", "first.example,evil.example", "127.0.0.1:4567", ""},
	} {
		r := httptest.NewRequest("GET", "http://localhost/", nil)
		r.Host = tc.host
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Forwarded-Proto", "https")
		if tc.forwarded != "" {
			r.Header.Set("X-Forwarded-Host", tc.forwarded)
		}
		got, reason := a.publicOrigin(r)
		if got != tc.want || (reason == "") != (tc.want != "") {
			t.Errorf("%+v got %q %q", tc, got, reason)
		}
	}
}

func TestBuiltinEntrySharesLANAndHTTPS(t *testing.T) {
	const local = "http://192.168.2.3:8098"
	a := &App{origin: local, key: []byte("fixture"), password: sha256.Sum256([]byte("secret"))}
	if _, err := a.builtinEntry(); err == nil {
		t.Fatal("missing LAN policy")
	}
	a.lanRelay = configureLANHTTPRelay(strings.Repeat("ab", 32), "192.168.2.0/24", "192.168.2.1", local, true, true, true)
	srv, err := a.builtinEntry()
	if err != nil || srv.Addr != "192.168.2.3:8098" {
		t.Fatal(srv, err)
	}
	for _, tc := range []struct {
		peer, host, proto, origin, path string
		code                            int
	}{
		{"192.168.2.3", "go.example", "https", "https://go.example", "/login", 303},
		{"192.168.2.3", "next.example", "https", "https://next.example", "/login", 303},
		{"192.168.2.3", "go.example", "https", "https://other.example", "/login", 403},
		{"192.168.2.3", "go.example", "https", "", "/hub", 303},
		{"192.168.2.3", "go.example", "https", "", "/api/config", 401},
		{"192.168.2.3", "go.example", "http", "", "/login", 403},
		{"192.168.2.7", "192.168.2.3:8098", "", local, "/login", 303},
		{"192.168.2.7", "go.example", "https", "https://go.example", "/login", 403},
		{"192.168.2.1", "192.168.2.3:8098", "", local, "/login", 403},
		{"192.168.3.7", "192.168.2.3:8098", "", local, "/login", 403},
	} {
		method := "GET"
		if tc.origin != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://"+tc.host+tc.path, strings.NewReader("password=secret"))
		r.RemoteAddr = tc.peer + ":4455"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.proto)
			r.Header.Set("X-Forwarded-Host", tc.host)
		}
		w := httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%+v got %d", tc, w.Code)
		}
		if method == "POST" && tc.code == 303 {
			cs := w.Result().Cookies()
			if len(cs) != 1 || cs[0].Secure != (tc.proto == "https") {
				t.Errorf("cookie policy %+v", tc)
			}
		}
	}
}
