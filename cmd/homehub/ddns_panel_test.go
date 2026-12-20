package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type ddnsTransport func(*http.Request) (*http.Response, error)

func (f ddnsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDDNSPanelBoundary(t *testing.T) {
	const origin = "http://192.168.2.3:8098"
	key := strings.Repeat("ab", 32)
	a := &App{origin: origin, key: []byte("fixture"), lanRelay: configureLANHTTPRelay(key, "192.168.2.0/24", "192.168.2.1", origin, true, true, true)}
	request := func(method, path, ref string) *http.Request {
		r := httptest.NewRequest(method, origin+path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:2077"
		r.Header.Set(lanRelayKeyHeader, key)
		r.Header.Set(lanRelayIPHeader, "192.168.2.12")
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Referer", origin+ref)
		r.Header.Set("Origin", origin)
		return r
	}
	r := request("GET", "/ddns/", "/hub")
	t.Setenv("HOMEHUB_DDNS_GO", "")
	if a.ddnsEnabled(r) {
		t.Fatal("enabled by default")
	}
	t.Setenv("HOMEHUB_DDNS_GO", "1")
	if !a.ddnsEnabled(r) {
		t.Fatal("valid LAN")
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	r.Header.Del(lanRelayKeyHeader)
	if a.ddnsEnabled(r) {
		t.Fatal("unverified relay")
	}
	for _, c := range []struct {
		method, path, ref string
		ok                bool
	}{
		{"GET", "/ddns/", "/hub", true}, {"GET", "/ddns/login", "/hub", true}, {"GET", "/ddns/static/utils.js", "/ddns/login", true},
		{"POST", "/ddns/loginFunc", "/ddns/login", true}, {"GET", "/ddns/logs", "/ddns/", true}, {"POST", "/ddns/save", "/ddns/", true},
		{"GET", "/ddns/save", "/ddns/", false}, {"POST", "/ddns/save", "/p/ikuai/", false}, {"GET", "/ddns/static/../save", "/ddns/", false},
		{"GET", "/ddns/logs", "/p/router/", false}, {"GET", "/ddns/", "/p/router/", false}, {"GET", "/ddns/http://example.com", "/ddns/", false},
	} {
		if (a.ddnsRoute(request(c.method, c.path, c.ref)) != "") != c.ok {
			t.Error(c)
		}
	}
	for _, tc := range []struct {
		dest, ref string
		ok        bool
	}{
		{"iframe", "/hub", true}, {"iframe", "/?device=nas", true}, {"iframe", "/p/box/", false}, {"iframe", "/?hh=other", false}, {"document", "/hub", false}, {"empty", "/hub", false}, {"iframe", "", false},
	} {
		req := request("GET", "/ddns/", tc.ref)
		req.Header.Set("Sec-Fetch-Dest", tc.dest)
		if (a.ddnsRoute(req) != "") != tc.ok {
			t.Error(tc)
		}
	}
	r = request("POST", "/ddns/loginFunc", "/ddns/login")
	r.Header.Set("Authorization", "Bearer fixture")
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "fake"})
	w = httptest.NewRecorder()
	a.serveDDNS(w, r, "/loginFunc", ddnsTransport(func(o *http.Request) (*http.Response, error) {
		if o.URL.String() != ddnsOrigin+"/loginFunc" || o.Header.Get("Cookie") != "" || o.Header.Get("Authorization") != "" || o.Header.Get(lanRelayKeyHeader) != "" {
			t.Fatal("unscoped upstream")
		}
		return &http.Response{Body: io.NopCloser(strings.NewReader("{}")), StatusCode: 200, Header: http.Header{"Set-Cookie": {"token=example; Path=/", "homehub_session=invalid"}}}, nil
	}))
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Path != "/ddns/" || !cookies[0].HttpOnly || cookies[0].Name == cookieName {
		t.Fatal("unscoped cookie")
	}
	s := Service{ID: "service-1", Name: "Home Assistant", Mode: "auto", URL: "http://192.168.2.4/"}
	r = request("GET", "/p/service-1/", "/hub")
	if !a.assistantLaunch(r, s) {
		t.Fatal("HA local navigation")
	}
	r.Header.Set("Sec-Fetch-Dest", "iframe")
	if a.assistantLaunch(r, s) {
		t.Fatal("HA iframe redirect")
	}
	r.Header.Del("Sec-Fetch-Dest")
	r.Header.Del(lanRelayKeyHeader)
	if a.assistantLaunch(r, s) {
		t.Fatal("HA external redirect")
	}
}
