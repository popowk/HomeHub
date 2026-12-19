package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const fixturePortal = "http://127.0.0.1:18498"

type nativeSecretKey struct{}
type nativeTestWorker struct {
	client *http.Client
	url    string
	opened chan *nativeTestView
	seen   chan int
	block  bool
}
type nativeTestView struct {
	closed  chan struct{}
	entered chan struct{}
	closing sync.Once
	waiting sync.Once
	block   bool
	mu      sync.Mutex
	clicks  [][2]int
}

func (w *nativeTestWorker) Open(ctx context.Context) (nativeWorkspaceView, error) {
	if ctx.Value(nativeSecretKey{}) != nil {
		return nil, fmt.Errorf("request value escaped")
	}
	r, e := http.NewRequestWithContext(ctx, "POST", w.url+"/open", nil)
	if e != nil {
		return nil, e
	}
	out, e := w.client.Do(r)
	if e != nil {
		return nil, e
	}
	defer out.Body.Close()
	if out.StatusCode != 204 {
		return nil, fmt.Errorf("failed synthetic worker")
	}
	v := &nativeTestView{closed: make(chan struct{}), entered: make(chan struct{}), block: w.block}
	w.opened <- v
	return v, nil
}
func (v *nativeTestView) Snapshot(ctx context.Context) (image.Image, error) {
	if ctx.Value(nativeSecretKey{}) != nil {
		return nil, fmt.Errorf("request value escaped")
	}
	v.waiting.Do(func() { close(v.entered) })
	if v.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	return img, nil
}
func (v *nativeTestView) Click(ctx context.Context, x, y int) error {
	if ctx.Value(nativeSecretKey{}) != nil {
		return fmt.Errorf("request value escaped")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.clicks = append(v.clicks, [2]int{x, y})
	return nil
}
func (v *nativeTestView) Close(ctx context.Context) error {
	v.closing.Do(func() { close(v.closed) })
	return nil
}
func testNativeWorker(t *testing.T, block bool) *nativeTestWorker {
	t.Helper()
	w := &nativeTestWorker{opened: make(chan *nativeTestView, 16), seen: make(chan int, 16), block: block}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		valid := r.Method == "POST" && r.URL.RequestURI() == "/open" && r.Header.Get("Cookie") == "" && r.Header.Get("Authorization") == "" && r.Header.Get("Referer") == "" && r.Header.Get("Origin") == "" && r.Header.Get("X-HH-Workspace") == "" && r.Header.Get("X-Extra") == ""
		b, err := io.ReadAll(r.Body)
		if !valid || err != nil || len(b) != 0 {
			rw.WriteHeader(400)
			return
		}
		// A worker response can contain headers, but these never cross the typed boundary.
		rw.Header().Set("Set-Cookie", "worker_secret=must-not-travel")
		rw.Header().Set("X-Fixture", "workeronly")
		rw.WriteHeader(204)
		w.seen <- 1
	}))
	t.Cleanup(srv.Close)
	w.client = srv.Client()
	w.url = srv.URL
	return w
}

type nativeGateFixture struct {
	app     *App
	gate    *nativeWorkspaceGate
	w       *nativeTestWorker
	cookies map[string]string
}

func nativeNew(t *testing.T, block bool) *nativeGateFixture {
	t.Helper()
	w := testNativeWorker(t, block)
	a := &App{key: []byte("synthetic-test-only-not-an-account"), origin: fixturePortal}
	table := map[string]nativeWorkspaceWorker{"fixture": w}
	g, e := newNativeWorkspaceGate(a, true, fixturePortal, table)
	if e != nil {
		t.Fatal(e)
	}
	delete(table, "fixture") // caller mutations must not retarget the gate.
	f := &nativeGateFixture{a, g, w, map[string]string{}}
	for _, id := range []string{"alpha", "bravo"} {
		until := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
		if !a.addSession(id, until) {
			t.Fatal("session not registered")
		}
		r := httptest.NewRequest("POST", fixturePortal+"/", nil)
		p := until.Format(time.RFC3339) + "." + id
		f.cookies[id] = p + "." + a.signSession(r, p)
	}
	t.Cleanup(func() { _ = a.revokeAllSessions() })
	return f
}
func (f *nativeGateFixture) req(user, body string) *http.Request {
	r := httptest.NewRequest("POST", fixturePortal+"/", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:49152"
	r.Header.Set("Origin", fixturePortal)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("X-HH-Workspace", "1")
	r.Header.Set("Authorization", "Bearer synthetic-not-for-worker")
	r.Header.Set("X-Extra", "synthetic-extra")
	r.Header.Set("Referer", fixturePortal+"/")
	if user != "" {
		r.AddCookie(&http.Cookie{Name: requestSessionCookie(r), Value: f.cookies[user]})
	}
	return r.WithContext(context.WithValue(r.Context(), nativeSecretKey{}, "synthetic-hidden"))
}
func (f *nativeGateFixture) run(user, body string) *httptest.ResponseRecorder {
	r := f.req(user, body)
	rw := httptest.NewRecorder()
	f.gate.ServeHTTP(rw, r)
	return rw
}
func (f *nativeGateFixture) open(t *testing.T, user string) (string, *nativeTestView) {
	t.Helper()
	rw := f.run(user, `{"op":"open","device":"fixture"}`)
	if rw.Code != 200 || rw.Header().Get("Set-Cookie") != "" || rw.Header().Get("X-Fixture") != "" || rw.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("open %d %v", rw.Code, rw.Header())
	}
	var val map[string]string
	if json.Unmarshal(rw.Body.Bytes(), &val) != nil || len(val) != 1 || len(val["view"]) != 32 {
		t.Fatal("invalid open token")
	}
	select {
	case <-f.w.seen:
	case <-time.After(time.Second):
		t.Fatal("no worker")
	}
	select {
	case v := <-f.w.opened:
		return val["view"], v
	default:
		t.Fatal("no native view")
		return "", nil
	}
}
func nativeWaitClosed(t *testing.T, v *nativeTestView) {
	t.Helper()
	select {
	case <-v.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("worker not closed")
	}
}
func nativeAction(op, handle string) string { return fmt.Sprintf(`{"op":%q,"view":%q}`, op, handle) }
func TestNativeWorkspaceGateDefaultsAndProtocol(t *testing.T) {
	f := nativeNew(t, false)
	for _, origin := range []string{"", "http://workspace.invalid", "https://workspace.invalid/path", "http://0.0.0.0:9999", "https://user@localhost", "http://localhost:18498"} {
		if _, err := newNativeWorkspaceGate(f.app, true, origin, map[string]nativeWorkspaceWorker{"fixture": f.w}); err == nil {
			t.Errorf("invalid origin accepted: %s", origin)
		}
	}
	g, e := newNativeWorkspaceGate(f.app, false, "", nil)
	if e != nil {
		t.Fatal(e)
	}
	off := httptest.NewRecorder()
	g.ServeHTTP(off, f.req("alpha", "{}"))
	if off.Code != 404 {
		t.Fatalf("off %d", off.Code)
	}
	if _, e := newNativeWorkspaceGate(f.app, true, fixturePortal, map[string]nativeWorkspaceWorker{"https://example.invalid": f.w}); e == nil {
		t.Fatal("unregistered URLs allowed")
	}
	for _, test := range []struct {
		name   string
		mutate func(*http.Request)
		want   int
	}{
		{"remove origin", func(r *http.Request) { r.Header.Del("Origin") }, 403},
		{"null origin", func(r *http.Request) { r.Header.Set("Origin", "null") }, 403},
		{"foreign origin", func(r *http.Request) { r.Header.Set("Origin", "http://else.invalid") }, 403},
		{"two origins", func(r *http.Request) { r.Header.Add("Origin", fixturePortal) }, 403},
		{"form post", func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, 415},
		{"cross site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"missing marker", func(r *http.Request) { r.Header.Del("X-HH-Workspace") }, 403},
		{"wrong host", func(r *http.Request) { r.Host = "else.invalid" }, 404},
		{"legacy route", func(r *http.Request) { r.URL.Path = "/p/fixture/" }, 404},
		{"query", func(r *http.Request) { r.URL.RawQuery = "target=test" }, 404},
		{"get", func(r *http.Request) { r.Method = "GET" }, 405},
		{"unsigned", func(r *http.Request) { r.Header.Del("Cookie") }, 401},
		{"duplicate cookie", func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: requestSessionCookie(r), Value: f.cookies["alpha"]})
		}, 401},
		{"corrupt cookie", func(r *http.Request) { r.Header.Set("Cookie", requestSessionCookie(r)+"=fabricated") }, 401},
		{"untrusted peer", func(r *http.Request) { r.RemoteAddr = "192.0.2.2:64321" }, 403},
		{"forwarded HTTP", func(r *http.Request) { r.Header.Set("X-Forwarded-For", "127.0.0.1") }, 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := f.req("alpha", `{"op":"open","device":"fixture"}`)
			test.mutate(r)
			rw := httptest.NewRecorder()
			f.gate.ServeHTTP(rw, r)
			if rw.Code != test.want {
				t.Fatalf("want %d got %d", test.want, rw.Code)
			}
		})
	}
	for _, body := range []string{`{"op":"open","device":"https://example.invalid/"}`, `{"op":"open","device":"fixture","url":"https://example.invalid"}`, `{"op":"open","device":"fixture","op":"open"}`, `{"op":"open","device":null}`, `{"op":"open","device":"fixture"} {}`, strings.Repeat(" ", 2048) + `{}`} {
		if got := f.run("alpha", body).Code; got != 400 {
			t.Fatalf("accepted invalid request: %d", got)
		}
	}
	if got := f.run("alpha", `{"op":"open","device":"synthetic-other"}`).Code; got != 404 {
		t.Fatalf("unregistered target %d", got)
	}
	if len(f.w.seen) != 0 {
		t.Fatal("a rejected request reached the worker")
	}
}
func TestNativeWorkspaceSessionIsolationAndCancellation(t *testing.T) {
	f := nativeNew(t, false)
	h1, av := f.open(t, "alpha")
	h2, bv := f.open(t, "bravo")
	if h1 == h2 {
		t.Fatal("shared handle")
	}
	for _, act := range []string{"frame", "close"} {
		if got := f.run("bravo", nativeAction(act, h1)).Code; got != 404 {
			t.Fatalf("other owner: %s %d", act, got)
		}
	}
	rw := f.run("alpha", nativeAction("frame", h1))
	if rw.Code != 200 || rw.Header().Get("Content-Type") != "image/png" || rw.Header().Get("Set-Cookie") != "" {
		t.Fatalf("frame %d", rw.Code)
	}
	img, e := png.Decode(rw.Body)
	if e != nil || img.Bounds() != image.Rect(0, 0, 3, 2) {
		t.Fatal("invalid image")
	}
	click := func(x, y int) string { return fmt.Sprintf(`{"op":"click","view":%q,"x":%d,"y":%d}`, h1, x, y) }
	if f.run("bravo", click(3, 4)).Code != 404 || f.run("alpha", click(-1, 0)).Code != 400 || f.run("alpha", click(1024, 0)).Code != 400 || f.run("alpha", click(0, 768)).Code != 400 || f.run("alpha", click(3, 4)).Code != 204 {
		t.Fatal("click bounds/owner")
	}
	av.mu.Lock()
	if len(av.clicks) != 1 || av.clicks[0] != [2]int{3, 4} {
		t.Fatal("incorrect clicks")
	}
	av.mu.Unlock()
	if f.app.revokeSession(f.req("alpha", "{}")) != nil {
		t.Fatal("logout failed")
	}
	nativeWaitClosed(t, av)
	if f.run("alpha", nativeAction("frame", h1)).Code != 401 || f.run("bravo", nativeAction("frame", h2)).Code != 200 {
		t.Fatal("revocation broke session isolation")
	}
	if e := f.app.revokeAllSessions(); e != nil {
		t.Fatal(e)
	}
	nativeWaitClosed(t, bv)
	if f.run("bravo", nativeAction("frame", h2)).Code != 401 {
		t.Fatal("logout-all")
	}
}
func TestNativeWorkspaceQuotaAndExplicitClose(t *testing.T) {
	f := nativeNew(t, false)
	h, v := f.open(t, "alpha")
	for i := 0; i < 3; i++ {
		f.open(t, "alpha")
	}
	if got := f.run("alpha", `{"op":"open","device":"fixture"}`).Code; got != 429 {
		t.Fatalf("quota %d", got)
	}
	if got := f.run("alpha", nativeAction("close", h)).Code; got != 204 {
		t.Fatalf("close %d", got)
	}
	nativeWaitClosed(t, v)
	if f.run("alpha", nativeAction("frame", h)).Code != 404 {
		t.Fatal("closed view survived")
	}
	f.open(t, "alpha")
}
func TestNativeWorkspaceInFlightLogout(t *testing.T) {
	f := nativeNew(t, true)
	id, v := f.open(t, "alpha")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.run("alpha", nativeAction("frame", id)) }()
	select {
	case <-v.entered:
	case <-time.After(time.Second):
		t.Fatal("worker not entered")
	}
	if e := f.app.revokeSession(f.req("alpha", "{}")); e != nil {
		t.Fatal(e)
	}
	select {
	case out := <-done:
		if out.Code == 200 || out.Header().Get("Content-Type") == "image/png" {
			t.Fatal("revoked frame emitted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker not canceled")
	}
	nativeWaitClosed(t, v)
}
