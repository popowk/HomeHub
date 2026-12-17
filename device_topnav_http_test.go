package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPNavWithoutFetchMetadata(t *testing.T) {
	const origin = "http://192.168.2.1:8098"
	const csp = "script-src 'none'; frame-ancestors 'none'"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Frame-Options", "DENY")
		fmt.Fprint(w, "<html><body>Device</body></html>")
	}))
	defer upstream.Close()
	a := &App{origin: origin, key: []byte("fixture"), services: []Service{{ID: "fixture", Name: "Test", URL: upstream.URL, Mode: adaptiveMode, TopNav: "on"}}}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("test", until)
	token := until.Format(time.RFC3339) + ".test"
	request := func(path string, auth bool, key, value string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", origin+path, nil)
		r.RemoteAddr = "192.168.2.10:43210"
		r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		r.Header.Set("Upgrade-Insecure-Requests", "1")
		r.Header.Set("Referer", origin+"/")
		if key != "" {
			r.Header.Set(key, value)
		}
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	const doc = "/p/fixture/"
	if request(doc, true, "", "").Code != 403 || request(deviceTopNavJSPath, true, "", "").Code != 404 {
		t.Fatal("nav granted HTTP proxy access")
	}
	if err := a.setAppLAN(lanHTTPSettings{Origin: origin, Subnet: "192.168.2.0/24"}, false); err != nil {
		t.Fatal(err)
	}
	if request(doc, false, "", "").Code != 401 || request(deviceTopNavJSPath, false, "", "").Code != 401 {
		t.Fatal("no login required")
	}
	w := request(doc, true, "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `<template data-homehub-top-nav><link`) ||
		!strings.Contains(w.Body.String(), `</nav></template><script defer src="`+origin+deviceTopNavJSPath+`"></script>`) ||
		w.Header().Get("Content-Security-Policy") != csp || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	if js := request(deviceTopNavJSPath, true, "", ""); js.Code != 200 || js.Body.String() != deviceTopNavJS || js.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatal("missing guarded activation script")
	}
	for _, tc := range []struct{ k, v string }{{"Sec-Fetch-Dest", "iframe"}, {"Sec-Fetch-Mode", "cors"}, {"Sec-Fetch-Site", "same-site"}, {"X-Requested-With", "XMLHttpRequest"}, {"Accept", "*/*"}, {"Upgrade-Insecure-Requests", ""}, {"Purpose", "prefetch"}, {"Referer", "http://other.invalid/"}} {
		if w := request(doc, true, tc.k, tc.v); w.Code != 200 || strings.Contains(w.Body.String(), "homehub-top-nav") || strings.Contains(w.Body.String(), deviceTopNavJSPath) || strings.Contains(w.Body.String(), "homehub-device-top-nav") {
			t.Fatalf("unexpected transform for %s: %d %s", tc.k, w.Code, w.Body.String())
		}
	}
	if request(doc, true, "Forwarded", "for=192.168.2.10").Code != 403 || request(deviceTopNavJSPath, true, "Via", "proxy").Code != 404 {
		t.Fatal("untrusted request accepted")
	}
}
