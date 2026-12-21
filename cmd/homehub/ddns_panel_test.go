package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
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

func TestManagedDDNS(t *testing.T) {
	t.Setenv("HOMEHUB_DDNS_GO", "managed")
	a, c := navFixture(t)
	req := func(method, path, data string) *http.Request {
		r := httptest.NewRequest(method, a.origin+"/ddns"+path, strings.NewReader(data))
		r.AddCookie(c)
		r.Header.Set("Origin", a.origin)
		r.Header.Set("Referer", a.origin+"/ddns/")
		r.Header.Set("Accept", "text/html")
		return r
	}
	for _, path := range []string{"/login", "/loginFunc", "/logout"} {
		r := req("GET", path, "")
		if path == "/loginFunc" {
			r.Method = "POST"
			r.Header.Set("Referer", a.origin+"/ddns/login")
		}
		if a.ddnsRoute(r) != "" {
			t.Fatal("unwanted route", path)
		}
	}
	var logins, saves int
	var secret, token string
	var mu sync.Mutex
	tr := ddnsTransport(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		w := httptest.NewRecorder()
		if r.URL.Host != "127.0.0.1:9876" || r.Header.Get("Authorization") != "" || strings.Contains(r.Header.Get("Cookie"), c.Value) {
			t.Error("unexpected upstream")
		}
		switch r.URL.Path {
		case "/login":
			if logins != 0 {
				t.Error("duplicate setup")
			}
			io.WriteString(w, `<button data-i18n="LoginInit">`)
		case "/loginFunc":
			var in struct{ Username, Password string }
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Username != "homehub" || len(in.Password) < 32 || logins > 0 && in.Password != secret {
				t.Error("invalid login")
			}
			secret = in.Password
			logins++
			token = fmt.Sprintf("test-token-%d", logins)
			http.SetCookie(w, &http.Cookie{Name: "token", Value: token})
			io.WriteString(w, token)
		default:
			if r.Header.Get("Cookie") != "token="+token {
				http.Redirect(w, r, "./login", 307)
				return w.Result(), nil
			}
			if r.URL.Path == "/save" {
				var in struct {
					Username, Password, Lang string
					NotAllowWanAccess        bool
				}
				if json.NewDecoder(r.Body).Decode(&in) != nil || in.Username != "homehub" || in.Password != "" || !in.NotAllowWanAccess || in.Lang != "zh-cn" {
					t.Error("unsafe save")
				}
				saves++
			}
			http.SetCookie(w, &http.Cookie{Name: "token", Value: token})
			io.WriteString(w, "providers")
		}
		return w.Result(), nil
	})
	run := func(app *App, method, path, data string) {
		w := httptest.NewRecorder()
		app.serveDDNS(w, req(method, path, data), path, tr)
		if w.Code != 200 || w.Body.String() != "providers" || len(w.Result().Cookies()) != 0 {
			t.Error("panel not isolated", w.Code)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { run(a, "GET", "/", "") })
	}
	wg.Wait()
	if logins != 1 {
		t.Fatal("concurrent login", logins)
	}
	token = "expired"
	run(a, "POST", "/save", `{"USERNAME":"x","pAssWord":"changed","NotAllowWanAccess":false,"Lang":"zh-cn","DnsConf":[]}`)
	if logins != 2 || saves != 1 {
		t.Fatal(logins, saves)
	}
	run(&App{file: a.file}, "GET", "/", "")
	if logins != 3 {
		t.Fatal("restart")
	}
	sealed, e := os.ReadFile(a.dataPath("ddns-account.bin"))
	if e != nil || strings.Contains(string(sealed), secret) {
		t.Fatal("invalid stored account")
	}
}
func TestManagedDDNSPreservesExistingAccount(t *testing.T) {
	a, _ := navFixture(t)
	_, e := a.ddnsPassword(t.Context(), ddnsTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Fatal("unexpected login")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`<button data-i18n="Login">`))}, nil
	}))
	if e == nil {
		t.Fatal("configured account")
	}
	if _, e = os.Stat(a.dataPath("ddns-account.bin")); !os.IsNotExist(e) {
		t.Fatal("credential created")
	}
}

func TestDDNSPortalDomain(t *testing.T) {
	t.Setenv("HOMEHUB_DDNS_GO", "managed")
	a := &App{origin: "http://192.168.2.3:8098", key: []byte("unit")}
	r := httptest.NewRequest("GET", "http://hub.example/ddns/", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Referer", "https://hub.example/hub")
	r.Header.Set("Accept", "text/html")
	r.Header.Set("Sec-Fetch-Dest", "iframe")
	if !a.ddnsEnabled(r) || a.ddnsRoute(r) != "/" {
		t.Fatal("missing panel behind HTTPS proxy")
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("anonymous panel", w.Code)
	}
	r.Header.Set("Referer", "https://other.example/hub")
	if a.ddnsRoute(r) != "" {
		t.Fatal("foreign frame")
	}
	r.RemoteAddr = "203.0.113.8:12345"
	if a.ddnsEnabled(r) {
		t.Fatal("untrusted forwarding")
	}
	r.Header.Del("X-Forwarded-Proto")
	if a.ddnsEnabled(r) {
		t.Fatal("public HTTP")
	}
}
