package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const jfOwnerA = "server-session-A-0123456789"
const jfOwnerB = "server-session-B-0123456789"
const jfLib = "00112233445566778899aabbccddeeff"
const jfOther = "00112233445566778899aabbccddee11"
const jfSecret = "synthetic-secret-not-for-browser"
const jfAccess = "synthetic-token-not-for-browser"

type nativeJFFixture struct {
	t       *testing.T
	s       *httptest.Server
	a       *nativeJellyfin
	h       http.Handler
	ready   atomic.Bool
	mu      sync.Mutex
	hits    map[string]int
	device  string
	mode    string
	entered chan struct{}
	resume  chan struct{}
}

func jfFake(t *testing.T) *nativeJFFixture {
	t.Helper()
	f := &nativeJFFixture{t: t, hits: map[string]int{}}
	f.s = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.s.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.s.StartTLS()
	t.Cleanup(f.s.Close)
	pool := x509.NewCertPool()
	pool.AddCert(f.s.Certificate())
	var err error
	f.a, err = newNativeJellyfin(f.s.URL, netip.MustParseAddrPort(f.s.Listener.Addr().String()), pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		f.a.mu.Lock()
		for k, s := range f.a.sessions {
			f.a.detach(k, s)
		}
		f.a.mu.Unlock()
		f.a.client.CloseIdleConnections()
	})
	// Only test requests can set _fixtureOwner; never use a header as a production identity.
	f.h = f.a.handler(func(r *http.Request, write bool) (string, bool) {
		v := r.Header.Get("_fixtureOwner")
		return v, (v == jfOwnerA || v == jfOwnerB) && (!write || r.Header.Get("X-Test-CSRF") == "verified")
	})
	return f
}
func (f *nativeJFFixture) set(mode string) { f.mu.Lock(); f.mode = mode; f.mu.Unlock() }
func (f *nativeJFFixture) count(which string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[which]
}
func (f *nativeJFFixture) serve(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	f.mu.Lock()
	f.hits[path]++
	mode := f.mode
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	auth := r.Header.Get("Authorization")
	if r.TLS == nil || !strings.Contains(auth, "DeviceId=\"") || !strings.HasPrefix(auth, "MediaBrowser ") || r.Header.Get("Cookie") != "" || r.Header.Get("X-Leak-Me") != "" {
		f.t.Error("unexpected upstream metadata")
	}
	if path == "/UserViews" || path == "/Items" || path == "/Sessions/Logout" {
		if !strings.Contains(auth, jfAccess) {
			w.WriteHeader(401)
			return
		}
	} else if strings.Contains(auth, jfAccess) {
		f.t.Error("token on unauthenticated endpoint")
	}
	if mode == "redirect" {
		w.Header().Set("Location", "/unexpected")
		w.WriteHeader(307)
		return
	}
	if mode == "disabled" {
		w.WriteHeader(401)
		_, _ = io.WriteString(w, jfSecret)
		return
	}
	if mode == "server-error" {
		w.WriteHeader(500)
		_, _ = io.WriteString(w, jfSecret)
		return
	}
	if mode == "big" {
		_, _ = io.WriteString(w, strings.Repeat("x", nativeJFMaxReply+5))
		return
	}
	if mode == "not-json" {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>"+jfSecret+"</html>")
		return
	}
	switch path {
	case "/QuickConnect/Initiate":
		if r.Method != "POST" || r.URL.RawQuery != "" {
			f.t.Error("unexpected initiate request")
		}
		if mode == "badcode" {
			_, _ = io.WriteString(w, "{}")
			return
		}
		f.mu.Lock()
		f.device = auth
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"Secret": jfSecret, "Code": "912345"})
	case "/QuickConnect/Connect":
		if r.Method != "GET" || r.URL.Query().Get("secret") != jfSecret {
			f.t.Error("bad poll")
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"Authenticated": f.ready.Load()})
	case "/Users/AuthenticateWithQuickConnect":
		f.mu.Lock()
		dev := f.device
		f.mu.Unlock()
		if r.Method != "POST" || auth != dev || r.URL.RawQuery != "" {
			f.t.Error("unexpected exchange identity")
		}
		var b struct{ Secret string }
		if json.NewDecoder(r.Body).Decode(&b) != nil || b.Secret != jfSecret {
			f.t.Error("bad exchange")
		}
		if mode == "block-exchange" {
			close(f.entered)
			<-f.resume
		}
		fmt.Fprintf(w, "{\"AccessToken\":%q,\"User\":{\"Id\":%q,\"Other\":\"sensitive\"}}", jfAccess, jfOther)
	case "/UserViews":
		if r.Method != "GET" || r.URL.Query().Get("includeExternalContent") != "false" || r.URL.Query().Get("includeHidden") != "false" || len(r.URL.Query()) != 2 {
			f.t.Error("unexpected library options")
		}
		if mode == "unauthorized" {
			w.WriteHeader(401)
			return
		}
		if mode == "forbidden" {
			w.WriteHeader(403)
			return
		}
		if mode == "badlist" {
			_, _ = io.WriteString(w, "{}")
			return
		}
		if mode == "emptylist" {
			_, _ = io.WriteString(w, "{\"Items\":[],\"TotalRecordCount\":0}")
			return
		}
		fmt.Fprintf(w, "{\"Items\":[{\"Id\":%q,\"Name\":\"家庭影院\",\"Type\":\"CollectionFolder\",\"Path\":\"leaked/path\"},{\"Id\":%q,\"Name\":\"repeat\"},{\"Id\":\"invalid\",\"Name\":\"no\"}],\"TotalRecordCount\":3}", jfLib, jfLib)
	case "/Items":
		q := r.URL.Query()
		if r.Method != "GET" || q.Get("parentId") != jfLib || q.Get("includeItemTypes") != "Movie,Series" || q.Get("enableImages") != "false" || q.Get("enableUserData") != "false" || q.Get("limit") != "30" || q.Get("userId") != "" || len(q) != 10 {
			f.t.Errorf("unexpected titles options: keys=%d", len(q))
		}
		if mode == "many" {
			items := make([]map[string]string, nativeJFPageSize)
			for i := range items {
				items[i] = map[string]string{"Name": "Movie " + strconv.Itoa(i), "Type": "Movie"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Items": items, "TotalRecordCount": 46})
			return
		}
		fmt.Fprint(w, "{\"Items\":[{\"Name\":\"海上钢琴师\",\"Type\":\"Movie\",\"Path\":\"leaked/path\",\"Overview\":\"leaked note\"},{\"Name\":\"Library series\",\"Type\":\"Series\"},{\"Name\":\"music never exposed\",\"Type\":\"Audio\"}],\"TotalRecordCount\":3}")
	case "/Sessions/Logout":
		if r.Method != "POST" || r.URL.RawQuery != "" {
			f.t.Error("bad logout")
		}
		w.WriteHeader(204)
	default:
		f.t.Error("unexpected upstream path")
		w.WriteHeader(404)
	}
}
func (f *nativeJFFixture) do(owner, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, nativeJFPrefix+path, strings.NewReader(body))
	r.Header.Set("_fixtureOwner", owner)
	r.Header.Set("X-Test-CSRF", "verified")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "never-forward-this=1")
	r.Header.Set("X-Leak-Me", "never-forward-this")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}
func jfExpect(t *testing.T, w *httptest.ResponseRecorder, code int, fragment string) {
	t.Helper()
	b := w.Body.String()
	if w.Code != code || (fragment != "" && !strings.Contains(b, fragment)) {
		t.Fatalf("got %d %q; want %d %q", w.Code, b, code, fragment)
	}
	for _, bad := range []string{jfSecret, jfAccess, "leaked/path", "leaked note", "never-forward-this", "sensitive", "DeviceId"} {
		if strings.Contains(b, bad) {
			t.Fatalf("sensitive marker leaked")
		}
	}
}
func (f *nativeJFFixture) next() {
	k, _ := nativeJFKey(jfOwnerA)
	f.a.mu.Lock()
	f.a.sessions[k].nextPoll = time.Time{}
	f.a.mu.Unlock()
}
func (f *nativeJFFixture) connect() {
	jfExpect(f.t, f.do(jfOwnerA, "POST", "pair", "{}"), 200, "912345")
	f.ready.Store(true)
	f.next()
	jfExpect(f.t, f.do(jfOwnerA, "POST", "poll", "{}"), 200, "connected")
}
func TestNativeJellyfinFullUserJourney(t *testing.T) {
	f := jfFake(t)
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 401, "pairing_required")
	jfExpect(t, f.do(jfOwnerA, "POST", "pair", "{}"), 200, "912345")
	jfExpect(t, f.do(jfOwnerA, "POST", "pair", "{}"), 200, "912345")
	jfExpect(t, f.do(jfOwnerA, "POST", "poll", "{}"), 200, "pending")
	if f.count("/QuickConnect/Initiate") != 1 || f.count("/QuickConnect/Connect") != 0 {
		t.Fatal("pair or poll not rate limited")
	}
	f.next()
	jfExpect(t, f.do(jfOwnerA, "POST", "poll", "{}"), 200, "pending")
	if f.count("/Users/AuthenticateWithQuickConnect") != 0 {
		t.Fatal("unapproved exchange")
	}
	f.next()
	f.ready.Store(true)
	jfExpect(t, f.do(jfOwnerA, "POST", "poll", "{}"), 200, "connected")
	if f.count("/Users/AuthenticateWithQuickConnect") != 1 {
		t.Fatal("expected exactly one exchange")
	}
	jfExpect(t, f.do(jfOwnerA, "GET", "titles?library="+jfLib, ""), 404, "unknown_library")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 200, "家庭影院")
	w := f.do(jfOwnerA, "GET", "titles?library="+jfLib, "")
	jfExpect(t, w, 200, "海上钢琴师")
	if !strings.Contains(w.Body.String(), "Library series") || strings.Contains(w.Body.String(), "music never exposed") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("unexpected visible response")
	}
	jfExpect(t, f.do(jfOwnerB, "GET", "libraries", ""), 401, "pairing_required")
	jfExpect(t, f.do(jfOwnerB, "POST", "poll", "{}"), 401, "pairing_required")
	jfExpect(t, f.do(jfOwnerB, "GET", "titles?library="+jfLib, ""), 401, "pairing_required")
	jfExpect(t, f.do(jfOwnerB, "POST", "logout", "{}"), 200, "disconnected")
	if f.count("/Sessions/Logout") != 0 {
		t.Fatal("other user revoked this token")
	}
	jfExpect(t, f.do(jfOwnerA, "POST", "logout", "{}"), 200, "disconnected")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 401, "pairing_required")
	if f.count("/Sessions/Logout") != 1 {
		t.Fatal("upstream session not revoked")
	}
}
func TestNativeJellyfinCounterfeitTargetRejected(t *testing.T) {
	f := jfFake(t)
	addr := netip.MustParseAddrPort(f.s.Listener.Addr().String())
	p := x509.NewCertPool()
	p.AddCert(f.s.Certificate())
	for _, v := range []string{"http://127.0.0.1", "https://user@localhost", "https://name/path", "https://name?host=foo", "https://name#foo", "https://name?", "https://name:8443"} {
		if _, e := newNativeJellyfin(v, addr, p); e == nil {
			t.Errorf("accepted %s", v)
		}
	}
	if _, e := newNativeJellyfin("https://example.com", netip.MustParseAddrPort("198.51.100.1:443"), p); e == nil {
		t.Error("non-LAN dial target accepted")
	}
	badCA, e := newNativeJellyfin(f.s.URL, addr, x509.NewCertPool())
	if e != nil {
		t.Fatal(e)
	}
	defer badCA.client.CloseIdleConnections()
	if _, e = badCA.pair(context.Background(), jfOwnerA); e != jfUpstream {
		t.Error("accepted untrusted CA")
	}
	wrong, e := newNativeJellyfin("https://wrong.invalid:"+strconv.Itoa(int(addr.Port())), addr, p)
	if e != nil {
		t.Fatal(e)
	}
	defer wrong.client.CloseIdleConnections()
	if _, e = wrong.pair(context.Background(), jfOwnerA); e != jfUpstream {
		t.Error("accepted name mismatch")
	}
	if f.count("/QuickConnect/Initiate") != 0 {
		t.Fatal("HTTP reached server before verified TLS")
	}
	f.set("redirect")
	jfExpect(t, f.do(jfOwnerA, "POST", "pair", "{}"), 502, "jellyfin_unavailable")
	if f.count("/unexpected") != 0 {
		t.Fatal("redirect followed")
	}
}
func TestNativeJellyfinTypedSurface(t *testing.T) {
	f := jfFake(t)
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"GET", "pair", "", 405}, {"POST", "pair", "{\"target\":\"http://foo\"}", 400}, {"POST", "pair?url=http://foo", "{}", 400},
		{"POST", "pair", "{\"UserId\":\"foo\"}", 400}, {"POST", "pair", strings.Repeat(" ", 64) + "{}", 400},
		{"GET", "Users/Me", "", 404}, {"GET", "libraries?token=pass", "", 400}, {"GET", "titles?library=x&library=y", "", 400},
		{"GET", "titles?library=" + jfLib + "&parentId=foo", "", 400}, {"GET", "titles?library=" + jfLib + "&page=010", "", 400}, {"GET", "titles?library=" + jfLib + "&page=-1", "", 400},
		{"GET", "titles?library=..%2FItems", "", 400}, {"POST", "logout", "", 400}, {"GET", "titles", "", 400},
	} {
		jfExpect(t, f.do(jfOwnerA, tc.method, tc.path, tc.body), tc.code, "")
	}
	jfExpect(t, f.do("wrong", "POST", "pair", "{}"), 403, "forbidden")
	r := httptest.NewRequest("POST", nativeJFPrefix+"pair", strings.NewReader("{}"))
	r.Header.Set("_fixtureOwner", jfOwnerA)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	jfExpect(t, w, 403, "forbidden")
	r.Header.Set("X-Test-CSRF", "verified")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w = httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	jfExpect(t, w, 403, "forbidden")
	w = httptest.NewRecorder()
	f.a.handler(nil).ServeHTTP(w, r)
	jfExpect(t, w, 403, "forbidden")
	if f.count("/QuickConnect/Initiate") != 0 {
		t.Fatal("invalid inputs reached upstream")
	}
}
func TestNativeJellyfinUpstreamLimits(t *testing.T) {
	f := jfFake(t)
	for _, mode := range []string{"disabled", "server-error", "big", "not-json", "badcode"} {
		f.set(mode)
		w := f.do(jfOwnerA, "POST", "pair", "{}")
		jfExpect(t, w, 502, "")
		if mode == "disabled" && !strings.Contains(w.Body.String(), "quick_connect_unavailable") {
			t.Fatal("disabled not identified")
		}
	}
	f.set("")
	f.connect()
	f.set("badlist")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 502, "jellyfin_unavailable")
	f.set("")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 200, "家庭影院")
	f.set("many")
	jfExpect(t, f.do(jfOwnerA, "GET", "titles?library="+jfLib+"&page=0", ""), 200, "\"more\":true")
	f.set("emptylist")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 200, "\"libraries\":[]")
	jfExpect(t, f.do(jfOwnerA, "GET", "titles?library="+jfLib, ""), 404, "unknown_library")
	f.set("forbidden")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 403, "forbidden")
	f.set("unauthorized")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 401, "pairing_required")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 401, "pairing_required")
}
func TestNativeJellyfinRevocationWinsExchangeRace(t *testing.T) {
	f := jfFake(t)
	jfExpect(t, f.do(jfOwnerA, "POST", "pair", "{}"), 200, "pending")
	f.ready.Store(true)
	f.next()
	f.entered = make(chan struct{})
	f.resume = make(chan struct{})
	f.set("block-exchange")
	ret := make(chan *httptest.ResponseRecorder, 1)
	go func() { ret <- f.do(jfOwnerA, "POST", "poll", "{}") }()
	select {
	case <-f.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("exchange not reached")
	}
	jfExpect(t, f.do(jfOwnerA, "POST", "poll", "{}"), 429, "retry_later")
	jfExpect(t, f.do(jfOwnerA, "POST", "logout", "{}"), 200, "disconnected")
	close(f.resume)
	select {
	case w := <-ret:
		jfExpect(t, w, 401, "pairing_required")
	case <-time.After(2 * time.Second):
		t.Fatal("blocked poll")
	}
	if f.count("/Sessions/Logout") != 1 {
		t.Fatal("stale upstream token not revoked")
	}
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 401, "pairing_required")
}
func TestNativeJellyfinExpiry(t *testing.T) {
	f := jfFake(t)
	f.connect()
	k, _ := nativeJFKey(jfOwnerA)
	f.a.mu.Lock()
	f.a.schedule(k, f.a.sessions[k], time.Millisecond)
	f.a.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for f.count("/Sessions/Logout") != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.count("/Sessions/Logout") != 1 {
		t.Fatal("expiry didn't revoke")
	}
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 401, "pairing_required")
}
func TestNativeJellyfinDoesNotForgetLocalLogoutOnNetworkError(t *testing.T) {
	f := jfFake(t)
	f.connect()
	f.set("server-error")
	jfExpect(t, f.do(jfOwnerA, "POST", "logout", "{}"), 502, "jellyfin_unavailable")
	jfExpect(t, f.do(jfOwnerA, "GET", "libraries", ""), 401, "pairing_required")
}
func TestNativeJellyfinSessionBound(t *testing.T) {
	f := jfFake(t)
	for i := 0; i < nativeJFMaxSessions; i++ {
		a, e := f.a.acquire(fmt.Sprintf("fixture-server-session-%02d", i), true)
		if e != nil {
			t.Fatal(e)
		}
		f.a.release(a)
	}
	if _, e := f.a.acquire(jfOwnerA, true); e != jfBusy {
		t.Fatal("session bound not enforced")
	}
}
func TestNativeJellyfinTLSVirtualHostPinnedToConfiguredIP(t *testing.T) {
	f := jfFake(t)
	if len(f.s.Certificate().DNSNames) == 0 {
		t.Skip("fixture certificate has no DNS name")
	}
	addr := netip.MustParseAddrPort(f.s.Listener.Addr().String())
	p := x509.NewCertPool()
	p.AddCert(f.s.Certificate())
	a, e := newNativeJellyfin("https://"+f.s.Certificate().DNSNames[0]+":"+strconv.Itoa(int(addr.Port())), addr, p)
	if e != nil {
		t.Fatal(e)
	}
	defer a.client.CloseIdleConnections()
	r, e := a.pair(context.Background(), jfOwnerA)
	if r.State != "pending" || e != nil {
		t.Fatalf("pinned IP and valid DNS cert did not work: %v", e)
	}
	_ = a.revoke(jfOwnerA)
}
func TestNativeJellyfinOfficialQueryIsEncoded(t *testing.T) {
	sec := "fixture?secret&bearer=foo+bar#frag"
	q := url.Values{"secret": {sec}}
	v, e := url.ParseQuery(q.Encode())
	if e != nil || v.Get("secret") != sec || len(v) != 1 {
		t.Fatal("encoding")
	}
}
