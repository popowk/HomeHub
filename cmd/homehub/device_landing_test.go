package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDeviceLandingValidation(t *testing.T) {
	const root = "http://192.168.2.5:9898"
	for _, mode := range []string{"auto", "adapt"} {
		for _, path := range []string{"", "/", "/dashboard", "/portal/v2/ui.html", "/foo-bar/~user/", "/Logo_1.svg"} {
			s := Service{ID: "peerban", Name: "PeerBanHelper", URL: root + path, Mode: mode}
			if err := validate([]Service{s}); err != nil {
				t.Fatalf("%s %s: %v", mode, path, err)
			}
			want := "/p/peerban" + path
			if path == "" {
				want += "/"
			}
			if got := deviceLaunchPath(s); got != want {
				t.Fatalf("launch for %s: got %q, want %q", path, got, want)
			}
		}
		for _, p := range []string{"/a?", "/a#", "/a?x=1", "/a#x", "/a//b", "//somewhere", "/a/../b", "/a/./b", "/%2e", "/a%2fb", "/%5c", "/a%b", "/a;b", "/a b", "/" + strings.Repeat("a", 512)} {
			if validate([]Service{{ID: "service", Name: "S", URL: root + p, Mode: mode}}) == nil {
				t.Errorf("%s accepted unsupported landing %q", mode, p)
			}
		}
	}
	for _, mode := range []string{"browser", "strip", "prefix"} {
		if validate([]Service{{ID: "service", Name: "S", URL: root + "/dashboard", Mode: mode}}) == nil {
			t.Fatal("legacy mode no longer requires root", mode)
		}
	}
}

func TestDeviceLandingStartsAtBookmarkDoesNotRebaseSubresources(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	observed := func() string { mu.Lock(); defer mu.Unlock(); return fmt.Sprint(seen) }
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		if _, err := r.Cookie(cookieName); err == nil {
			t.Error("upstream received hub cookie")
		}
		switch r.URL.Path {
		case "/dashboard":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Frame-Options", "DENY")
			io.WriteString(w, `<body><form method="post" action="/login"><img src="/favicon.svg"></form></body>`)
		case "/favicon.svg":
			io.WriteString(w, "svg")
		case "/login":
			if r.Method != http.MethodPost {
				t.Errorf("not a form POST")
			}
			http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		default:
			http.NotFound(w, r)
		}
	}))
	defer device.Close()
	const origin = "https://hub.test"
	s := Service{ID: "peerban", Name: "PeerBanHelper", URL: device.URL + "/dashboard", Mode: "adapt", TopNav: "on"}
	a := &App{services: []Service{s}, key: []byte("fixture"), origin: origin, secure: true}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	req := func(method, path string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+path, nil)
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		if method == http.MethodPost {
			r.Header.Set("Origin", origin)
		}
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	if w := req("GET", deviceLaunchPath(s), false); w.Code != 401 {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	if observed() != "[]" {
		t.Fatal("unauthenticated navigation reached device")
	}
	w := req("GET", deviceLaunchPath(s), true)
	if w.Code != 200 || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal(w.Code, w.Header())
	}
	for _, want := range []string{`href="https://hub.test/p/peerban/dashboard"`, `action="/p/peerban/login"`, `src="/p/peerban/favicon.svg"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %s in %s", want, w.Body.String())
		}
	}
	if w := req("GET", "/p/peerban/favicon.svg", true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := req("POST", "/p/peerban/login", true); w.Code != 303 || w.Header().Get("Location") != "/p/peerban/dashboard" {
		t.Fatal(w.Code, w.Header())
	}
	if got := observed(); got != "[GET /dashboard GET /favicon.svg POST /login]" {
		t.Fatal(got)
	}
}
