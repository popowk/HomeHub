package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeviceTopNavigationOnlyOnOptedInTopLevelPages(t *testing.T) {
	const csp = "default-src 'self'; frame-ancestors 'none'"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(cookieName); err == nil {
			t.Error("HomeHub session reached upstream")
		}
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Frame-Options", "DENY")
		switch r.URL.Path {
		case "/api":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true}`)
		case "/download":
			w.Header().Set("Content-Disposition", "attachment")
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<body>download</body>")
		case "/login":
			if r.Method != "POST" {
				t.Error("upstream received unexpected method")
			}
			http.SetCookie(w, &http.Cookie{Name: "desk", Value: "signed", HttpOnly: true, Path: "/"})
			http.Redirect(w, r, "/subpage", http.StatusSeeOther)
		case "/", "/subpage", "/plain":
			if r.URL.Path == "/plain" {
				w.Header().Set("Cache-Control", "private, no-transform")
			}
			if r.URL.Path == "/subpage" {
				if c, e := r.Cookie("desk"); e != nil || c.Value != "signed" {
					t.Error("device cookie lost")
				}
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<!doctype html><head><template><body>ignore</body></template></head><body class="device"><form action="/login"><input name="pw"></form><a href="/subpage">more</a></body>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	a := &App{origin: "https://hub.test", secure: true, key: []byte("fixture-key"), services: []Service{{ID: "openwrt", Name: `Router < & "`, URL: upstream.URL, Mode: adaptiveMode}, {ID: "nas", Name: "NAS", URL: upstream.URL, Mode: adaptiveMode}}}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	invoke := func(method, path, dest string, auth bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://hub.test"+path, nil)
		if dest != "" {
			r.Header.Set("Sec-Fetch-Dest", dest)
			r.Header.Set("Sec-Fetch-Mode", "navigate")
		}
		if method == "POST" {
			r.Header.Set("Origin", "https://hub.test")
		}
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	const navID = `id="homehub-device-top-nav"`
	if w := invoke("GET", "/p/openwrt/", "document", true); w.Code != 200 || strings.Contains(w.Body.String(), navID) {
		t.Fatal("nav enabled by default")
	}
	a.deviceTopNav = map[string]bool{"openwrt": true}
	if w := invoke("GET", "/p/openwrt/", "document", false); w.Code != 401 || strings.Contains(w.Body.String(), navID) {
		t.Fatal("unauthenticated proxy response")
	}
	for _, route := range []struct{ path, dest string }{{"/p/openwrt/", "iframe"}, {"/p/openwrt/", ""}, {"/p/openwrt/api", "document"}, {"/p/openwrt/plain", "document"}, {"/p/openwrt/download", "document"}, {"/p/nas/", "document"}} {
		if w := invoke("GET", route.path, route.dest, true); w.Code != 200 || strings.Contains(w.Body.String(), navID) {
			t.Fatalf("should not add nav for %s %s: %d", route.path, route.dest, w.Code)
		}
	}
	start := invoke("GET", "/p/openwrt/", "document", true)
	startBody := start.Body.String()
	if strings.Count(startBody, navID) != 1 || strings.Contains(startBody, `<body><link`) || !strings.Contains(startBody, `<body class="device"><link`) || !strings.Contains(startBody, `https://hub.test/.homehub/device-top-nav.css`) || !strings.Contains(startBody, "Router &lt; &amp; &#34;") || strings.Contains(startBody, `https://hub.test/p/nas/`) {
		t.Fatal("bad navigation:", startBody)
	}
	login := invoke("POST", "/p/openwrt/login", "document", true)
	if login.Code != 303 || login.Header().Get("Location") != "/p/openwrt/subpage" || strings.Contains(login.Body.String(), navID) {
		t.Fatal(login.Code, login.Header())
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Path != "/p/openwrt/" {
		t.Fatal("upstream cookie not scoped")
	}
	for i := 0; i < 2; i++ {
		w := invoke("GET", "/p/openwrt/subpage", "document", true, cookies...)
		if w.Code != 200 || strings.Count(w.Body.String(), navID) != 1 || w.Header().Get("Content-Security-Policy") != csp || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatal("subpage navigation or policy did not survive")
		}
	}
	if w := invoke("GET", deviceTopNavCSSPath, "style", false); w.Code != 401 {
		t.Fatal("unauthenticated stylesheet")
	}
	if w := invoke("GET", deviceTopNavCSSPath, "style", true); w.Code != 200 || !strings.Contains(w.Body.String(), "position:sticky") {
		t.Fatal("stylesheet unavailable")
	}
}

func TestParseDeviceTopNav(t *testing.T) {
	if enabled, ok := parseDeviceTopNav(""); !ok || len(enabled) != 0 {
		t.Fatal("default enabled")
	}
	if enabled, ok := parseDeviceTopNav("openwrt, nas"); !ok || !enabled["openwrt"] || !enabled["nas"] {
		t.Fatal("valid allowlist rejected")
	}
	for _, in := range []string{"*", "openwrt,", "openwrt,openwrt", "../../p", "<script>", strings.Repeat("a,",64)+"z"} {
		if enabled, ok := parseDeviceTopNav(in); ok || len(enabled) != 0 {
			t.Errorf("invalid list accepted: %s", in)
		}
	}
}
