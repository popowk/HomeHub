//go:build homehub_native_canary

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/html"
)

type portalCanaryRig struct {
	t                      *testing.T
	p                      *nativeCanary
	home                   *httptest.Server
	client                 *http.Client
	j                      *nativeJFFixture
	qStarts, qReads, qEnds atomic.Int32
	block                  atomic.Bool
	entered                chan struct{}
	once                   sync.Once
}

func portalFixtureRoots(s *httptest.Server) *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(s.Certificate())
	return p
}
func newPortalRig(t *testing.T, pass string) *portalCanaryRig {
	t.Helper()
	f := &portalCanaryRig{t: t, entered: make(chan struct{})}
	var mu sync.Mutex
	sids := map[string]bool{}
	qs := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Header.Get("Authorization") != "" || r.Header.Get("Origin") != "https://"+r.Host || r.Header.Get("X-Leak-Me") != "" {
			t.Error("unexpected qBit boundary")
			w.WriteHeader(403)
			return
		}
		if r.URL.RequestURI() == qbitROLogin && r.Method == "POST" {
			if len(r.Cookies()) != 0 || r.FormValue("username") != "preview-user" || r.FormValue("password") != "demo-only" {
				w.WriteHeader(403)
				return
			}
			id := "fixture-q-" + strconv.Itoa(int(f.qStarts.Add(1)))
			mu.Lock()
			sids[id] = true
			mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: id, Path: "/", HttpOnly: true, Secure: true})
			fmt.Fprint(w, "Ok.")
			return
		}
		cs := r.Cookies()
		if len(cs) != 1 || cs[0].Name != "SID" {
			w.WriteHeader(401)
			return
		}
		sid := cs[0].Value
		mu.Lock()
		ok := sids[sid]
		mu.Unlock()
		if !ok {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET " + qbitROTasks:
			f.qReads.Add(1)
			if f.block.Load() {
				f.once.Do(func() { close(f.entered) })
				<-r.Context().Done()
				return
			}
			qbitROTestJSON(w, qbitROFixtureRows)
		case "GET " + qbitRORates:
			qbitROTestJSON(w, qbitROFixtureRates)
		case "POST " + qbitROLogout:
			mu.Lock()
			delete(sids, sid)
			mu.Unlock()
			f.qEnds.Add(1)
			w.WriteHeader(204)
		default:
			t.Error("unexpected qBit operation")
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(qs.Close)
	f.j = jfFake(t)
	f.j.ready.Store(true)
	f.home = httptest.NewUnstartedServer(nil)
	host := netip.MustParseAddrPort(f.home.Listener.Addr().String())
	a := &App{origin: "http://" + host.String(), password: sha256.Sum256([]byte(pass)), key: make([]byte, 32)}
	if _, e := rand.Read(a.key); e != nil {
		t.Fatal(e)
	}
	var e error
	f.p, e = newNativeCanary(a, host, netip.MustParseAddrPort(qs.Listener.Addr().String()), netip.MustParseAddrPort(f.j.s.Listener.Addr().String()), portalFixtureRoots(qs), portalFixtureRoots(f.j.s))
	if e != nil {
		t.Fatal(e)
	}
	f.home.Config.Handler = f.p
	f.home.Start()
	f.client = &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(func() { f.home.Close(); f.p.close(); f.client.CloseIdleConnections() })
	return f
}

type nativePageReply struct {
	status  int
	header  http.Header
	body    string
	cookies []*http.Cookie
}

func (f *portalCanaryRig) hit(c *http.Cookie, method, path string, form url.Values, fn func(*http.Request)) nativePageReply {
	f.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r, e := http.NewRequest(method, f.home.URL+path, body)
	if e != nil {
		f.t.Fatal(e)
	}
	if c != nil {
		r.AddCookie(c)
	}
	if method == "POST" {
		r.Header.Set("Origin", f.home.URL)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if fn != nil {
		fn(r)
	}
	res, e := f.client.Do(r)
	if e != nil {
		f.t.Fatal(e)
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, 1<<18))
	if e != nil {
		f.t.Fatal(e)
	}
	return nativePageReply{res.StatusCode, res.Header, string(b), res.Cookies()}
}
func portalWant(t *testing.T, r nativePageReply, status int, term string) {
	t.Helper()
	if r.status != status || !strings.Contains(r.body, term) {
		t.Fatalf("unexpected response: got %d want %d and selected view marker %q", r.status, status, term)
	}
	if r.header.Get("Cache-Control") != "no-store" || r.header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing privacy headers")
	}
}
func (f *portalCanaryRig) login(pass string) *http.Cookie {
	f.t.Helper()
	res := f.hit(nil, "POST", "/login", url.Values{"password": {pass}}, nil)
	if res.status != 303 || res.header.Get("Location") != "/" || len(res.cookies) != 1 || !res.cookies[0].HttpOnly || res.cookies[0].SameSite != http.SameSiteStrictMode || res.cookies[0].Name != f.p.cookie {
		f.t.Fatal("HomeHub signed login failed", res.status)
	}
	return res.cookies[0]
}

// A small form driver follows controls that actually exist in the HTML. It uses
// the normal HTTP wire path, not an injected JS fake or a server-side browser.
func portalForm(t *testing.T, body, op string) url.Values {
	t.Helper()
	root, e := html.Parse(strings.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	attr := func(n *html.Node, k string) string {
		for _, a := range n.Attr {
			if a.Key == k {
				return a.Val
			}
		}
		return ""
	}
	var out url.Values
	var visit func(*html.Node, url.Values)
	visit = func(n *html.Node, f url.Values) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "iframe", "object", "embed", "base":
				t.Fatal("unexpected active or nested HTML")
			case "form":
				if attr(n, "action") != "/" || strings.ToLower(attr(n, "method")) != "post" {
					t.Fatal("non-root form")
				}
				f = make(url.Values)
			case "input":
				if f != nil {
					f.Add(attr(n, "name"), attr(n, "value"))
				}
			case "button":
				if f != nil && attr(n, "name") == "op" && attr(n, "value") == op && out == nil {
					out = f
					out.Set("op", op)
				}
			}
		}
		for v := n.FirstChild; v != nil; v = v.NextSibling {
			visit(v, f)
		}
	}
	visit(root, nil)
	if len(out.Get("csrf")) < 32 {
		t.Fatalf("missing control or CSRF for %q", op)
	}
	return out
}
func (f *portalCanaryRig) form(c *http.Cookie, page nativePageReply, op string, edit func(url.Values)) nativePageReply {
	f.t.Helper()
	v := portalForm(f.t, page.body, op)
	if edit != nil {
		edit(v)
	}
	return f.hit(c, "POST", "/", v, nil)
}
func (f *portalCanaryRig) qlogin(c *http.Cookie, page nativePageReply) nativePageReply {
	f.t.Helper()
	p := f.form(c, page, "q.open", nil)
	portalWant(f.t, p, 200, "连接模拟设备")
	p = f.form(c, p, "q.login", func(v url.Values) { v.Set("password", "demo-only") })
	portalWant(f.t, p, 200, "已连接 qBittorrent")
	return p
}
func TestNativePortalCanaryWireFlow(t *testing.T) {
	f := newPortalRig(t, "hub-fixture")
	red := f.hit(nil, "GET", "/", nil, nil)
	if red.status != 303 || red.header.Get("Location") != "/login" {
		t.Fatal("anonymous root did not lead to trusted login")
	}
	portalWant(t, f.hit(nil, "GET", "/login", nil, nil), 200, "管理密码")
	portalWant(t, f.hit(nil, "POST", "/login", url.Values{"password": {"incorrect"}}, nil), 401, "管理密码错误")
	a := f.login("hub-fixture")
	b := f.login("hub-fixture")
	home := f.hit(a, "GET", "/", nil, nil)
	portalWant(t, home, 200, "选择设备")
	qa := f.qlogin(a, home)
	qa = f.form(a, qa, "q.read", nil)
	portalWant(t, qa, 200, "测试 &lt;sample&gt;")
	if !strings.Contains(qa.body, "下载 42 B/s") || len(qa.cookies) != 0 {
		t.Fatal("wrong transfer data or device cookie escaped")
	}
	homeB := f.hit(b, "GET", "/", nil, nil)
	qb := f.form(b, homeB, "q.open", nil)
	portalWant(t, f.form(b, qb, "q.read", nil), 409, "请先连接设备")
	j := f.form(a, qa, "j.open", nil)
	j = f.form(a, j, "j.pair", nil)
	portalWant(t, j, 200, "912345")
	j = f.form(a, j, "j.poll", nil)
	portalWant(t, j, 200, "正在等待配对确认")
	if f.j.count("/QuickConnect/Connect") != 0 {
		t.Fatal("early poll hit upstream")
	}
	time.Sleep(nativeJFPollDelay + 25*time.Millisecond)
	j = f.form(a, j, "j.poll", nil)
	portalWant(t, j, 200, "已连接 Jellyfin")
	j = f.form(a, j, "j.libraries", nil)
	portalWant(t, j, 200, "家庭影院")
	j = f.form(a, j, "j.titles", nil)
	portalWant(t, j, 200, "Movie")
	jb := f.form(b, homeB, "j.open", nil)
	portalWant(t, f.form(b, jb, "j.libraries", nil), 409, "请先连接设备")
	for _, page := range []nativePageReply{home, qa, j} {
		for _, secret := range []string{a.Value, "fixture-q-", jfSecret, jfAccess, "secret-tracker", "secret-fixture", "leaked/path"} {
			if strings.Contains(page.body, secret) {
				t.Fatal("private material reached HTML")
			}
		}
	}
	reply := f.form(a, j, "hub.logout", nil)
	if reply.status != 303 || len(reply.cookies) != 1 || reply.cookies[0].MaxAge >= 0 || reply.header.Get("Location") != "/login" {
		t.Fatal("logout did not expire portal cookie")
	}
	if f.qEnds.Load() != 1 || f.j.count("/Sessions/Logout") != 1 {
		t.Fatal("did not revoke both device sessions")
	}
	portalWant(t, f.hit(a, "POST", "/", portalForm(t, qa.body, "q.read"), nil), 401, "请登录")
	portalWant(t, f.hit(b, "GET", "/", nil, nil), 200, "选择设备")
}
func TestNativePortalCanaryBoundaries(t *testing.T) {
	f := newPortalRig(t, "pass")
	a := f.login("pass")
	b := f.login("pass")
	home := f.hit(a, "GET", "/", nil, nil)
	nav := portalForm(t, home.body, "q.open")
	for _, p := range []string{"/p/device/", "/api/v1/native/jellyfin/pair", "/api/config", "/api/security/logout-all", "/logout", "/%2e", "/?next=other", "/?"} {
		res := f.hit(a, "GET", p, nil, nil)
		if res.status != 404 {
			t.Fatal("non-root or ambiguous path was accepted", p, res.status)
		}
	}
	for _, hd := range []func(*http.Request){
		func(r *http.Request) { r.Host = "other.invalid" },
		func(r *http.Request) { r.Header.Set("X-Forwarded-For", "127.0.0.1") },
		func(r *http.Request) { r.Header.Set("Origin", "null") },
		func(r *http.Request) { r.Header.Del("Origin") },
		func(r *http.Request) { r.Header.Add("Origin", f.home.URL) },
		func(r *http.Request) { r.Header.Set("Origin", "http://other.invalid") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		res := f.hit(a, "POST", "/", nav, hd)
		if res.status != 403 {
			t.Fatal("origin/host boundary", res.status)
		}
	}
	portalWant(t, f.hit(a, "POST", "/", nav, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }), 415, "表单格式无效")
	portalWant(t, f.hit(b, "POST", "/", nav, nil), 403, "表单已失效")
	portalWant(t, f.hit(nil, "POST", "/", nav, nil), 401, "请登录")
	bad := *a
	bad.Value += "x"
	portalWant(t, f.hit(&bad, "POST", "/", nav, nil), 401, "请登录")
	portalWant(t, f.hit(a, "POST", "/", nav, func(r *http.Request) { r.AddCookie(a) }), 401, "会话无效")
	alias := *a
	alias.Name = cookieName
	portalWant(t, f.hit(&alias, "POST", "/", nav, nil), 401, "请登录")
	if res := f.hit(a, "GET", "/", nil, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookieName, Value: "unrelated-cookie"}) }); res.status != 200 {
		t.Fatal("unrelated cookies hijacked canary")
	}
	for _, v := range []url.Values{{"op": {"q.read", "j.open"}, "csrf": {nav.Get("csrf")}}, {"op": {"q.read"}, "csrf": {nav.Get("csrf")}, "url": {"https://elsewhere.invalid"}}, {"op": {"not-an-operation"}, "csrf": {nav.Get("csrf")}}} {
		if res := f.hit(a, "POST", "/", v, nil); res.status != 400 {
			t.Fatal("unknown/ambiguous operation accepted")
		}
	}
	if f.qStarts.Load() != 0 || f.qReads.Load() != 0 || f.j.count("/QuickConnect/Initiate") != 0 {
		t.Fatal("denied requests performed device I/O")
	}
}
func TestNativePortalCanaryRevocationCancelsIO(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(fmt.Sprintf("all=%t", all), func(t *testing.T) {
			f := newPortalRig(t, "pass")
			a := f.login("pass")
			home := f.hit(a, "GET", "/", nil, nil)
			q := f.qlogin(a, home)
			read := portalForm(t, q.body, "q.read")
			f.block.Store(true)
			done := make(chan int, 1)
			go func() { done <- f.hit(a, "POST", "/", read, nil).status }()
			select {
			case <-f.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("fixture not reached")
			}
			if all {
				if e := f.p.hub.revokeAllSessions(); e != nil {
					t.Fatal(e)
				}
			} else {
				if res := f.form(a, q, "hub.logout", nil); res.status != 303 {
					t.Fatal("parallel logout failed")
				}
			}
			select {
			case status := <-done:
				if status != 401 {
					t.Fatal("revoked in-flight response served", status)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("revocation did not cancel I/O")
			}
			until := time.Now().Add(3 * time.Second)
			for f.qEnds.Load() != 1 && time.Now().Before(until) {
				time.Sleep(5 * time.Millisecond)
			}
			if f.qEnds.Load() != 1 {
				t.Fatal("device state retained after revocation")
			}
			portalWant(t, f.hit(a, "POST", "/", read, nil), 401, "请登录")
		})
	}
}
func TestNativePortalCanaryDisabledAndLoopbackOnly(t *testing.T) {
	f := newPortalRig(t, "pass")
	r := httptest.NewRequest("GET", f.home.URL+"/", nil)
	w := httptest.NewRecorder()
	f.p.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("handler accepted missing local socket metadata")
	}
	r.RemoteAddr = "192.0.2.1:12345"
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, f.home.Listener.Addr()))
	w = httptest.NewRecorder()
	f.p.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("accepted non-loopback peer")
	}
	wrong := netip.MustParseAddrPort("192.0.2.1:444")
	local := f.p.front
	if _, e := newNativeCanary(f.p.hub, local, wrong, wrong, x509.NewCertPool(), x509.NewCertPool()); e == nil {
		t.Fatal("registered non-loopback target")
	}
	w = httptest.NewRecorder()
	f.p.hub.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1/api/v1/native/jellyfin/pair", nil))
	if strings.Contains(w.Body.String(), "本机模拟体验") {
		t.Fatal("accidentally exposed fixture through normal app")
	}
}
func TestNativePortalPreview(t *testing.T) {
	if os.Getenv("HOMEHUB_NATIVE_PREVIEW") != "1" {
		t.Skip("manual local synthetic preview only")
	}
	pw := os.Getenv("HOMEHUB_NATIVE_PREVIEW_PASSWORD")
	if len(pw) < 12 {
		t.Fatal("set a disposable demo-only password (at least 12 characters)")
	}
	f := newPortalRig(t, pw)
	t.Log("Open the synthetic preview in a disposable profile on this computer:", f.home.URL)
	select {
	case <-time.After(2 * time.Minute):
	case <-t.Context().Done():
	}
}
