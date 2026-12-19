package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeviceIsolationCanary(t *testing.T) {
	const upstreamCSP = "default-src 'self'; frame-ancestors 'self'"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", upstreamCSP)
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "no-transform")
		w.Write([]byte("<h1>Fixture</h1>"))
	}))
	defer upstream.Close()
	for _, enabled := range []bool{false, true} {
		a := &App{services: []Service{{ID: "fixture", URL: upstream.URL, Mode: "strip"}}, key: []byte("synthetic-key"), origin: "http://hub", isolateDevicePages: enabled}
		until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
		a.addSession("fixture", until)
		token := until.Format(time.RFC3339) + ".fixture"
		request := func(path string, origin string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("GET", "http://hub"+path, nil)
			req.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, req)
			return w
		}
		w := request("/p/fixture/", "")
		csp := w.Header().Values("Content-Security-Policy")
		if w.Code != 200 || len(csp) == 0 || csp[0] != upstreamCSP || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
			t.Fatal(w.Code, w.Header())
		}
		joined := strings.Join(csp, "; ")
		if strings.Contains(joined, "sandbox allow-scripts allow-forms") != enabled || strings.Contains(joined, "allow-same-origin") {
			t.Fatal(enabled, csp)
		}
		w = request("/api/config", "null")
		if w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal(w.Code, w.Header())
		}
		w = request("/api/config", "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), map[bool]string{true: `"device_pages_isolated":true`, false: `"device_pages_isolated":false`}[enabled]) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
