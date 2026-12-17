package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeviceModeLANEntryRequiresDirectLocalRequest(t *testing.T) {
	for _, c := range []struct {
		name, origin, host, peer, forwarded string
		want                                bool
	}{
		{"private LAN", "http://192.168.2.1:8098", "", "192.168.2.25:1234", "", true},
		{"private ULA", "https://[fd01::1]", "", "[fd01::2]:1234", "", true},
		{"public domain", "https://hub.test", "", "192.168.2.3:1234", "", false},
		{"public browser", "http://192.168.2.1:8098", "", "198.51.100.5:1234", "", false},
		{"forwarded", "http://192.168.2.1:8098", "", "192.168.2.3:1234", "X-Forwarded-Host", false},
		{"proxy metadata", "http://192.168.2.1:8098", "", "192.168.2.3:1234", "Forwarded", false},
		{"wrong port", "http://192.168.2.1:8098", "192.168.2.1:9090", "192.168.2.25:1234", "", false},
		{"invalid peer", "http://192.168.2.1", "", "unknown", "", false},
		{"listener peer", "http://192.168.2.1", "", "192.168.2.1:1234", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &App{origin: c.origin, secure: strings.HasPrefix(c.origin, "https:"), key: []byte("fixture")}
			r := httptest.NewRequest("GET", c.origin+"/api/config", nil)
			if c.host != "" {
				r.Host = c.host
			}
			r.RemoteAddr = c.peer
			if c.forwarded != "" {
				r.Header.Set(c.forwarded, "hub.test")
			}
			if got := a.localDeviceEntry(r); got != c.want {
				t.Fatalf("got LAN entry %v, want %v", got, c.want)
			}
			if c.host != "" {
				return
			}
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			a.addSession("fixture", until)
			token := until.Format(time.RFC3339) + ".fixture"
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			var config struct {
				LANEntry *bool `json:"lan_entry"`
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &config) != nil || config.LANEntry == nil || *config.LANEntry != c.want {
				t.Fatalf("unexpected config: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAutoProxyRequiresReadinessAndAdaptsDeviceLogin(t *testing.T) {
	var requests atomic.Int32
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if _, err := r.Cookie(cookieName); err == nil {
			t.Error("HomeHub credential reached device")
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<body><form method="post" action="/login"><img src="/logo.png"></form></body>`)
		case "/login":
			if r.Method != "POST" || r.Header.Get("Origin") != "http://"+r.Host {
				t.Error("wrong device login request")
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "fixture", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/home", 303)
		case "/home":
			if c, err := r.Cookie("sid"); err != nil || c.Value != "fixture" {
				t.Error("device cookie not restored")
			}
			io.WriteString(w, "device home")
		default:
			http.NotFound(w, r)
		}
	}))
	defer device.Close()
	for _, c := range []struct {
		name, origin         string
		trustedLAN, disabled bool
		want                 int
	}{
		{"secure ingress", "https://hub.test", false, false, 200},
		{"LAN HTTP authorized", "http://192.168.2.1:8098", true, false, 200},
		{"LAN HTTP not configured", "http://192.168.2.1:8098", false, false, 403},
		{"disabled", "https://hub.test", false, true, 403},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &App{origin: c.origin, secure: strings.HasPrefix(c.origin, "https:"), disableSharedProxy: c.disabled,
				services: []Service{{ID: "nas", Name: "NAS", URL: device.URL, Mode: "auto"}, {ID: "local", Name: "Local NAS", URL: device.URL, Mode: "direct"}}, key: []byte("fixture")}
			if c.trustedLAN {
				a.lanHTTPAdaptSubnet, _ = parseLANHTTPSubnet("192.168.2.0/24")
			}
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			a.addSession("fixture", until)
			token := until.Format(time.RFC3339) + ".fixture"
			session := &http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)}
			invoke := func(method, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, c.origin+path, nil)
				r.RemoteAddr = "192.168.2.25:1234"
				if method == "POST" {
					r.Header.Set("Origin", c.origin)
				}
				for _, ck := range cookies {
					r.AddCookie(ck)
				}
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				return w
			}
			before := requests.Load()
			if invoke("GET", "/p/nas/").Code != 401 {
				t.Fatal("unauthenticated access")
			}
			if w := invoke("GET", "/p/local/", session); w.Code != 404 && w.Code != 403 {
				t.Fatal("direct-only device proxied")
			}
			start := invoke("GET", "/p/nas/", session)
			if start.Code != c.want {
				t.Fatalf("GET: %d %s", start.Code, start.Body.String())
			}
			if c.want != 200 {
				if requests.Load() != before {
					t.Fatal("blocked route reached device")
				}
				return
			}
			if !strings.Contains(start.Body.String(), `action="/p/nas/login"`) || !strings.Contains(start.Body.String(), `src="/p/nas/logo.png"`) || start.Header().Get("X-Frame-Options") != "DENY" {
				t.Fatal(start.Body.String())
			}
			if invoke("GET", "/p/nas/../home", session).Code != 400 {
				t.Fatal("unsafe path accepted")
			}
			login := invoke("POST", "/p/nas/login", session)
			cookies := login.Result().Cookies()
			if login.Code != 303 || login.Header().Get("Location") != "/p/nas/home" || len(cookies) != 1 || cookies[0].Path != "/p/nas/" || cookies[0].Secure != a.secure {
				t.Fatal(login.Code, login.Header())
			}
			if w := invoke("GET", "/p/nas/home", session, cookies[0]); w.Code != 200 || w.Body.String() != "device home" {
				t.Fatal(w.Code, w.Body.String())
			}
			if requests.Load() != before+3 {
				t.Fatal("unexpected device request count")
			}
		})
	}
}
