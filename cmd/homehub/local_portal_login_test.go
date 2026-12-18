package main

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalPortalAliasPreservesOriginAndProxyBoundaries(t *testing.T) {
	const lan = "http://192.168.2.1:8098"
	const local = "http://127.0.0.1:8098"
	a := &App{origin: lan, key: []byte("fixture"), password: sha256.Sum256([]byte("secret"))}
	for _, tc := range []struct{ target, origin, site, peer, forward, reason string }{
		{local, local, "same-origin", "172.17.0.1:9000", "", ""},
		{local, local, "same-origin", "127.0.0.1:9000", "", ""},
		{lan, lan, "", "192.168.2.20:9000", "", ""},
		{local, "null", "same-origin", "172.17.0.1:9000", "", "origin_null"},
		{local, local, "cross-site", "172.17.0.1:9000", "", "cross_site"},
		{local, "http://127.0.0.1:8099", "same-site", "172.17.0.1:9000", "", "origin_mismatch"},
		{local, local, "same-origin", "172.17.0.1:9000", "https", "origin_mismatch"},
		{local, local, "same-origin", "203.0.113.7:9000", "", "origin_mismatch"},
		{local, local, "", "172.17.0.1:9000", "", "origin_mismatch"},
		{"http://127.0.0.1:8099", "http://127.0.0.1:8099", "same-origin", "172.17.0.1:9000", "", "origin_mismatch"},
	} {
		r := httptest.NewRequest("POST", tc.target+"/login", strings.NewReader("password=secret"))
		r.RemoteAddr = tc.peer
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		if tc.forward != "" {
			r.Header.Set("X-Forwarded-Proto", tc.forward)
		}
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if tc.reason != "" {
			if w.Code != 403 || w.Header().Get("X-HomeHub-Auth-Reason") != tc.reason {
				t.Fatalf("%+v: %d %s", tc, w.Code, w.Header())
			}
			continue
		}
		if w.Code != 303 {
			t.Fatalf("%+v: %d", tc, w.Code)
		}
		if tc.target != local {
			continue
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
			t.Fatal("incorrect local login cookie attributes")
		}
		for _, step := range []struct {
			method, path string
			code         int
		}{{"GET", "/", 200}, {"GET", "/api/config", 200}, {"POST", "/p/device/", 403}, {"POST", "/logout", 303}} {
			q := httptest.NewRequest(step.method, local+step.path, nil)
			q.RemoteAddr = tc.peer
			q.Header.Set("Sec-Fetch-Site", "same-origin")
			if step.method == "POST" {
				q.Header.Set("Origin", local)
			}
			q.AddCookie(cookies[0])
			out := httptest.NewRecorder()
			a.ServeHTTP(out, q)
			if out.Code != step.code {
				t.Fatalf("%+v: %d", step, out.Code)
			}
			if step.path == "/api/config" && !strings.Contains(out.Body.String(), "\"loopback_lan_setup\":true") {
				t.Fatal("verified alias did not expose its setup help")
			}
		}
		if a.adaptiveProxyStatus(r) == "lan_http_ready" || a.requestUsesSecureCookies(r) {
			t.Fatal("local alias unexpectedly granted proxy trust")
		}
	}
}
