package main

// Real local subprocess + normal TLS + strictly typed, synthetic rpcd fixture.
// uhttpd validates the arguments and supplies ubus_rpc_session itself:
// https://git.openwrt.org/project/uhttpd/tree/ubus.c
// rpcd issues a session on login, and destroys only the selected session:
// https://git.openwrt.org/project/rpcd/tree/session.c
import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	owTestHost     = "openwrt.fixture.invalid"
	owTestUser     = "readonly-fixture"
	owTestPassword = "fixture-only-password"
	owTestSecret   = "private-fixture-field-not-for-browser"
)

type owRPCFixture struct {
	mu           sync.Mutex
	ops          []string
	ttl          int
	statusDenied atomic.Bool
	released     chan struct{}
	once         sync.Once
}

func (f *owRPCFixture) history() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.ops, ",")
}

func (f *owRPCFixture) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reject := func(why string) {
			t.Errorf("unexpected request: %s", why)
			http.Error(w, "invalid fixture request", 400)
		}
		if r.Method != "POST" || r.URL.RequestURI() != "/ubus" || r.TLS == nil || r.TLS.ServerName != owTestHost || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Content-Type") != "application/json" {
			reject("endpoint or headers")
			return
		}
		var rpc struct {
			Version string            `json:"jsonrpc"`
			ID      int               `json:"id"`
			Method  string            `json:"method"`
			Params  []json.RawMessage `json:"params"`
		}
		d := json.NewDecoder(io.LimitReader(r.Body, 8192))
		d.DisallowUnknownFields()
		if d.Decode(&rpc) != nil || d.Decode(&struct{}{}) != io.EOF || rpc.Version != "2.0" || rpc.ID != 1 || rpc.Method != "call" || len(rpc.Params) != 4 {
			reject("envelope")
			return
		}
		var sid, obj, op string
		var args map[string]any
		if json.Unmarshal(rpc.Params[0], &sid) != nil || json.Unmarshal(rpc.Params[1], &obj) != nil || json.Unmarshal(rpc.Params[2], &op) != nil || json.Unmarshal(rpc.Params[3], &args) != nil || args == nil {
			reject("positional arguments")
			return
		}
		if _, hasReserved := args["ubus_rpc_session"]; hasReserved {
			reject("session id repeated in uhttpd arguments")
			return
		}
		name := obj + "." + op
		f.mu.Lock()
		f.ops = append(f.ops, name)
		f.mu.Unlock()
		out := map[string]any{"jsonrpc": "2.0", "id": rpc.ID}
		switch name {
		case "session.login":
			if sid != strings.Repeat("0", 32) || !reflect.DeepEqual(args, map[string]any{"username": owTestUser, "password": owTestPassword}) {
				reject("login selector or parameters")
				return
			}
			out["result"] = []any{0, map[string]any{"ubus_rpc_session": nativeStatusFakeSID, "timeout": 600, "expires": f.ttl, "acls": map[string]any{"private": owTestSecret}}}
		case "system.info":
			if sid != nativeStatusFakeSID || len(args) != 0 {
				reject("status selector or parameters")
				return
			}
			if f.statusDenied.Load() {
				out["error"] = map[string]any{"code": -32002, "message": owTestSecret}
			} else {
				out["result"] = []any{0, map[string]any{"uptime": 125, "memory": map[string]any{"total": 8 << 20, "free": 3 << 20}, "private": owTestSecret}}
			}
		case "session.destroy":
			if sid != nativeStatusFakeSID || len(args) != 0 {
				reject("logout selector or parameters")
				return
			}
			out["result"] = []any{0}
			f.once.Do(func() { close(f.released) })
		default:
			reject("unapproved RPC method")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
}

func owRegisteredFixture(t *testing.T, h http.Handler, expired bool) (isolatedBoot, *httptest.Server) {
	t.Helper()
	pair, trust := syntheticDNSCertificate(t, owTestHost)
	if expired {
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		cert.NotBefore = time.Now().Add(-2 * time.Hour)
		cert.NotAfter = time.Now().Add(-time.Hour)
		der, err := x509.CreateCertificate(rand.Reader, cert, cert, cert.PublicKey, pair.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		pair.Certificate = [][]byte{der}
		trust = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	s := httptest.NewUnstartedServer(h)
	s.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	s.StartTLS()
	t.Cleanup(s.Close)
	return isolatedBoot{Address: s.Listener.Addr().String(), Name: owTestHost, Trust: trust}, s
}

func owIPCFixture(t *testing.T, reg isolatedBoot) *isolatedWorker {
	t.Helper()
	dir, e := os.MkdirTemp("/tmp", "hh-workspace-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.Remove(dir) })
	w, e := startIsolatedWorker(dir, "openwrt", reg)
	if e != nil {
		t.Fatal("OpenWrt test worker could not start:", e)
	}
	t.Cleanup(w.close)
	return w
}

func owAssertCall(t *testing.T, w *isolatedWorker, c isolatedCall, status int, state string) isolatedResult {
	t.Helper()
	r, e := w.call(t.Context(), c)
	if e != nil {
		t.Fatalf("%s: IPC call failed: %v", c.Op, e)
	}
	b, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{nativeStatusFakeSID, owTestUser, owTestPassword, owTestSecret, w.secret, c.Owner, owTestHost} {
		if secret != "" && bytes.Contains(b, []byte(secret)) {
			t.Fatalf("%s: private fixture data crossed worker boundary", c.Op)
		}
	}
	if r.Status != status || r.State != state {
		t.Fatalf("%s: got %d/%q; want %d/%q", c.Op, r.Status, r.State, status, state)
	}
	return r
}

func TestOpenWrtWorkerOfficialLifecycle(t *testing.T) {
	for _, mode := range []string{"logout", "acl_lost", "owner_dropped", "expires"} {
		t.Run(mode, func(t *testing.T) {
			f := &owRPCFixture{ttl: 180, released: make(chan struct{})}
			if mode == "expires" {
				f.ttl = 1
			}
			reg, _ := owRegisteredFixture(t, f.handler(t), false)
			w := owIPCFixture(t, reg)
			owner, other := w.scope("first-synthetic-session"), w.scope("second-synthetic-session")
			open := isolatedCall{Op: "openwrt.open", Owner: owner}
			auth := isolatedCall{Op: "openwrt.login", Owner: owner, User: owTestUser, Password: owTestPassword}
			owAssertCall(t, w, auth, 409, "") // no binding yet
			owAssertCall(t, w, isolatedCall{Op: "bind", Owner: owner}, 200, "")
			owAssertCall(t, w, open, 200, "auth_required")
			owAssertCall(t, w, isolatedCall{Op: "bind", Owner: other}, 200, "")
			owAssertCall(t, w, isolatedCall{Op: "dsm.open", Owner: owner}, 400, "")
			owAssertCall(t, w, isolatedCall{Op: "openwrt.open", Owner: owner, Token: "unrelated"}, 400, "")
			if f.history() != "" {
				t.Fatal("bind/open or rejected operations contacted device")
			}
			r := owAssertCall(t, w, auth, 200, "ready")
			if r.Overview == nil || r.Overview.Kind != "openwrt" || len(r.Overview.Sections) != 1 || len(r.Overview.Sections[0].Fields) != 3 {
				t.Fatal("missing typed router status")
			}
			fields := r.Overview.Sections[0].Fields
			if fields[0].Value != "125 秒" || fields[1].Value != "8.0 MiB" || fields[2].Value != "3.0 MiB" {
				t.Fatal("wrong router status projection")
			}
			owAssertCall(t, w, isolatedCall{Op: "openwrt.open", Owner: other}, 200, "auth_required")
			owAssertCall(t, w, isolatedCall{Op: "openwrt.logout", Owner: other}, 200, "auth_required")
			seq := "session.login,system.info"
			if got := f.history(); got != seq {
				t.Fatalf("unexpected scope/bind calls %q", got)
			}
			switch mode {
			case "logout":
				owAssertCall(t, w, open, 200, "ready")
				seq += ",system.info"
				owAssertCall(t, w, isolatedCall{Op: "openwrt.logout", Owner: owner}, 200, "auth_required")
			case "acl_lost":
				f.statusDenied.Store(true)
				owAssertCall(t, w, open, 403, "auth_required")
				seq += ",system.info"
			case "owner_dropped":
				owAssertCall(t, w, isolatedCall{Op: "drop", Owner: owner}, 200, "")
			case "expires":
				select {
				case <-f.released:
				case <-time.After(5 * time.Second):
					t.Fatal("expired grant was not released")
				}
			}
			if mode == "owner_dropped" {
				owAssertCall(t, w, open, 409, "")
			} else {
				owAssertCall(t, w, open, 200, "auth_required")
			}
			if got, want := f.history(), seq+",session.destroy"; got != want {
				t.Errorf("got %q; want %q", got, want)
			}
		})
	}
}

func TestOpenWrtWorkerCertificateAndRedirectBoundaries(t *testing.T) {
	for _, mode := range []string{"wrong_ca", "wrong_identity", "expired", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			var primaryHits, sinkHits atomic.Int32
			sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sinkHits.Add(1) }))
			t.Cleanup(sink.Close)
			reg, _ := owRegisteredFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				primaryHits.Add(1)
				http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
			}), mode == "expired")
			switch mode {
			case "wrong_ca":
				_, reg.Trust = syntheticDNSCertificate(t, "different-ca.fixture.invalid")
			case "wrong_identity":
				reg.Name = "other-device.fixture.invalid"
			}
			w := owIPCFixture(t, reg)
			owner := w.scope("test-client")
			owAssertCall(t, w, isolatedCall{Op: "bind", Owner: owner}, 200, "")
			owAssertCall(t, w, isolatedCall{Op: "openwrt.login", Owner: owner, User: owTestUser, Password: owTestPassword}, 502, "unreachable")
			owAssertCall(t, w, isolatedCall{Op: "openwrt.open", Owner: owner}, 200, "auth_required")
			var want int32
			if mode == "redirect" {
				want = 1
			}
			if got := primaryHits.Load(); got != want || sinkHits.Load() != 0 {
				t.Fatal("unverified TLS or redirect forwarded an HTTP request")
			}
		})
	}
}
