package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExistingLANRegistrationIsExplicitAndPrivate(t *testing.T) {
	for _, f := range []string{
		`"address":"192.168.2.5:8095", "existing_http_address":"192.168.2.5:8095"`,
		`"address":"", "existing_http_address":"192.168.2.5:8095"`,
		`"tls_name":"", "existing_http_address":"192.168.2.5:8095"`,
		`"existing_http_address":"192.168.2.5:8095","existing_http_address":"192.168.2.5:8096"`,
		`"existing_http_address":null`, `"existing_http_address":""`,
	} {
		if _, e := decodeNativeLane(strings.NewReader(`{"listen":"127.0.0.1:4433","qbittorrent":{` + f + `}}`)); e == nil {
			t.Fatal("conflicting HTTP registration accepted")
		}
	}
	for _, s := range []string{"0.0.0.0:80", "127.0.0.1:80", "8.8.8.8:80", "100.64.1.2:80", "169.254.169.254:80", "192.168.1.1:0", "[::1]:80", "[fe80::1%eth0]:80", "[::ffff:192.168.1.1]:80"} {
		if c, e := newExistingLANClient(netip.MustParseAddrPort(s)); c != nil || e == nil {
			t.Fatalf("non-private or noncanonical address permitted: %s", s)
		}
	}
	for _, s := range []string{"10.1.2.3:80", "172.31.255.254:81", "192.168.19.6:8095", "[fd42::7]:8096"} {
		c, e := newExistingLANClient(netip.MustParseAddrPort(s))
		if e != nil {
			t.Fatal(e)
		}
		c.CloseIdleConnections()
	}
	d := t.TempDir()
	root, e := os.OpenRoot(d)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	front := netip.MustParseAddrPort("127.0.0.1:18443")
	for _, s := range []string{"http://192.168.2.5:8095", "example.test:8095", "192.168.2.5", "192.168.2.5:08095", "user@192.168.2.5:8095", "192.168.2.5:8095/status"} {
		if _, e := (&nativeLaneTarget{existingHTTPAddress: s}).backend(root, front, "test-ca.pem"); e == nil {
			t.Fatalf("URL/DNS accepted: %s", s)
		}
	}
	if _, e := (&nativeLaneTarget{address: "192.168.2.5:8095"}).backend(root, front, "test-ca.pem"); e == nil {
		t.Fatal("address missing a CA fell back to HTTP")
	}
	laneTestWrite(t, d, "test-ca.pem", []byte("existing registration"), 0600)
	if _, e := (&nativeLaneTarget{existingHTTPAddress: "192.168.2.5:8095"}).backend(root, front, "test-ca.pem"); e == nil {
		t.Fatal("explicit HTTP ignored an existing HTTPS trust file")
	}
}

// Replace only the OS dial function in the test instance; no synthetic HTTP
// test can dial a LAN/public address. Registration and the HTTP authority,
// origin/host checks, redirect refusal and real wire paths remain in use.
func existingLoopbackDial(t *testing.T, c *http.Client, authority, fixture string) {
	t.Helper()
	tr, ok := c.Transport.(*existingLANTransport)
	if !ok || tr.Proxy != nil || tr.authority != authority {
		t.Fatal("unscoped transport")
	}
	real := netip.MustParseAddrPort(fixture)
	if !real.Addr().IsLoopback() {
		t.Fatal("fixture is not loopback")
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" || addr != authority {
			return nil, errExistingLANHTTP
		}
		d := net.Dialer{}
		return d.DialContext(ctx, "tcp", fixture)
	}
}

func TestExistingLANDeniesRedirectsOtherAuthoritiesAndSecureCookies(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	var hits, other atomic.Int32
	unrelated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Add(1) }))
	defer unrelated.Close()
	var secure atomic.Bool
	var fixed = "192.168.43.1:8081"
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "POST" || r.URL.Path != qbitROLogin || r.Host != fixed || r.Header.Get("Origin") != "http://"+fixed {
			t.Error("unapproved HTTP request")
		}
		if secure.Load() {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "synthetic-https-only", Secure: true, Path: "/"})
			fmt.Fprint(w, "Ok.")
			return
		}
		http.Redirect(w, r, unrelated.URL, http.StatusTemporaryRedirect)
	}))
	defer f.Close()
	a := netip.MustParseAddrPort(fixed)
	c, e := newExistingLANClient(a)
	if e != nil {
		t.Fatal(e)
	}
	defer c.CloseIdleConnections()
	p := c.Transport.(*existingLANTransport)
	original := p.DialContext
	if conn, e := original(t.Context(), "tcp", "other.invalid:8095"); !errors.Is(e, errExistingLANHTTP) || conn != nil {
		t.Fatal("unregistered dial allowed")
	}
	existingLoopbackDial(t, c, fixed, f.Listener.Addr().String())
	for _, tc := range []struct{ url, host string }{{"https://" + fixed, ""}, {"http://localhost:8081", ""}, {"http://192.168.43.1:8082", ""}, {"http://user@test.invalid:8081", ""}, {"http://" + fixed, "other.invalid:8081"}} {
		req, _ := http.NewRequest("GET", tc.url, nil)
		if tc.host != "" {
			req.Host = tc.host
		}
		if _, e := c.Do(req); !errors.Is(e, errExistingLANHTTP) {
			t.Fatal("origin/host/scheme drift not blocked")
		}
	}
	q, e := (nativeLaneBackend{addr: a, plain: c}).qbit()
	if e != nil {
		t.Fatal(e)
	}
	if s, e := q.Login(t.Context(), "sample", "not-a-secret"); s != nil || e != errQBitROInvalid {
		t.Fatal("redirect accepted")
	}
	secure.Store(true)
	if s, e := q.Login(t.Context(), "sample", "not-a-secret"); s != nil || e != errQBitROAuth {
		t.Fatal("Secure cookie accepted from plain HTTP")
	}
	if hits.Load() != 2 || other.Load() != 0 {
		t.Fatal("credential replay or redirect followed")
	}
}

func TestExistingLANPortalWire(t *testing.T) {
	const qAddr = "192.168.84.12:8095"
	const jAddr = "192.168.84.12:8096"
	var qReads, qLogouts, jLogouts atomic.Int32
	q := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != qAddr || r.TLS != nil || r.Header.Get("Origin") != "http://"+qAddr || r.Header.Get("Authorization") != "" {
			t.Error("bad qBit origin")
			http.Error(w, "", 403)
			return
		}
		if r.Method == "POST" && r.URL.Path == qbitROLogin {
			if r.FormValue("username") != "local-fixture" || r.FormValue("password") != "test-pass-on-private-hop" || len(r.Cookies()) != 0 {
				http.Error(w, "", 401)
				return
			}
			qbitROTestLogin(w)
			return
		}
		c, e := r.Cookie("SID")
		if e != nil || c.Value != "only-a-fixture" || len(r.Cookies()) != 1 {
			http.Error(w, "", 401)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET " + qbitROTasks:
			qReads.Add(1)
			qbitROTestJSON(w, qbitROFixtureRows)
		case "GET " + qbitRORates:
			qbitROTestJSON(w, qbitROFixtureRates)
		case "POST " + qbitROLogout:
			qLogouts.Add(1)
			w.WriteHeader(204)
		default:
			t.Error("unexpected qBit operation")
			w.WriteHeader(404)
		}
	}))
	defer q.Close()
	j := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ah := r.Header.Get("Authorization")
		if r.Host != jAddr || r.TLS != nil || !strings.HasPrefix(ah, "MediaBrowser ") || len(r.Cookies()) != 0 {
			t.Error("bad Jellyfin origin")
			http.Error(w, "", 403)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /QuickConnect/Initiate":
			fmt.Fprintf(w, `{"Code":"912345","Secret":%q}`, jfSecret)
		case "GET /QuickConnect/Connect":
			if r.URL.Query().Get("secret") != jfSecret {
				t.Error("wrong pairing scope")
			}
			fmt.Fprint(w, `{"Authenticated":true}`)
		case "POST /Users/AuthenticateWithQuickConnect":
			fmt.Fprintf(w, `{"AccessToken":%q,"User":{"Id":%q}}`, jfAccess, jfOther)
		case "GET /UserViews":
			if !strings.Contains(ah, jfAccess) {
				t.Error("missing session")
			}
			fmt.Fprintf(w, `{"Items":[{"Id":%q,"Name":"HTTP Library"}],"TotalRecordCount":1}`, jfLib)
		case "POST /Sessions/Logout":
			if !strings.Contains(ah, jfAccess) {
				t.Error("logout without session")
			}
			jLogouts.Add(1)
			w.WriteHeader(204)
		default:
			t.Error("unexpected Jellyfin operation")
			w.WriteHeader(404)
		}
	}))
	defer j.Close()
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	front := ln.Addr().String()
	pem := laneFixturePEM(t, "", true)
	d := laneTestDirectory(t, front, pem)
	if e = os.Remove(filepath.Join(d, "qbittorrent-ca.pem")); e != nil {
		t.Fatal(e)
	}
	laneTestWrite(t, d, "native-lane.json", []byte(fmt.Sprintf(`{"listen":%q,"qbittorrent":{"existing_http_address":%q},"jellyfin":{"existing_http_address":%q}}`, front, qAddr, jAddr)), 0600)
	l, e := loadNativeLane(d, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	existingLoopbackDial(t, l.portal.q.http, qAddr, q.Listener.Addr().String())
	existingLoopbackDial(t, l.portal.j.client, jAddr, j.Listener.Addr().String())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- l.serve(ctx, ln, func() {}) }()
	defer func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	origin := "https://" + front
	c := &http.Client{Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: pem.roots, MinVersion: tls.VersionTLS12}}, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer c.CloseIdleConnections()
	var cookie *http.Cookie
	hit := func(method, path string, form url.Values, want int) string {
		t.Helper()
		r, e := http.NewRequestWithContext(t.Context(), method, origin+path, strings.NewReader(form.Encode()))
		if e != nil {
			t.Fatal(e)
		}
		if method == "POST" {
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		res, e := c.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		b, e := io.ReadAll(io.LimitReader(res.Body, 128<<10))
		if e != nil || res.StatusCode != want {
			t.Fatalf("wanted %s %s %d, got %d (%s)", method, path, want, res.StatusCode, string(b))
		}
		if method == "POST" && path == "/login" {
			cs := res.Cookies()
			if len(cs) != 1 || !cs[0].Secure || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteStrictMode {
				t.Fatal("insecure portal cookie")
			}
			cookie = cs[0]
		} else if len(res.Cookies()) != 0 {
			t.Fatal("device cookie leaked")
		}
		body := string(b)
		for _, secret := range []string{"test-pass-on-private-hop", "only-a-fixture", jfAccess, jfSecret} {
			if strings.Contains(body, secret) {
				t.Fatal("upstream secret in HTML")
			}
		}
		return body
	}
	hit("GET", "/", nil, 303)
	hit("POST", "/login", url.Values{"password": {testLanePassword}}, 303)
	page := hit("GET", "/", nil, 200)
	post := func(op string) {
		t.Helper()
		v := extractPortalForm(t, page, op)
		if op == "q.login" {
			v.Set("user", "local-fixture")
			v.Set("password", "test-pass-on-private-hop")
		}
		page = hit("POST", "/", v, 200)
	}
	bad := extractPortalForm(t, page, "q.open")
	bad.Set("csrf", "wrong")
	hit("POST", "/", bad, 403)
	post("q.open")
	if !strings.Contains(page, "账号、密码和会话会以明文传输") || strings.Contains(page, "配对信息和会话令牌") {
		t.Fatal("missing/wrong qBit warning")
	}
	post("q.login")
	post("q.read")
	if !strings.Contains(page, "下载 42 B/s") || qReads.Load() != 1 {
		t.Fatal("qBit snapshot missing")
	}
	post("q.logout")
	post("j.open")
	if !strings.Contains(page, "配对信息和会话令牌会以明文传输") || strings.Contains(page, "账号、密码和会话") {
		t.Fatal("missing/wrong Jellyfin warning")
	}
	post("j.pair")
	if !strings.Contains(page, "912345") {
		t.Fatal("no approval code")
	}
	time.Sleep(nativeJFPollDelay + 25*time.Millisecond)
	post("j.poll")
	post("j.libraries")
	if !strings.Contains(page, "HTTP Library") {
		t.Fatal("missing paired library")
	}
	post("j.logout")
	if qLogouts.Load() != 1 || jLogouts.Load() != 1 {
		t.Fatal("logout not delivered")
	}
}
