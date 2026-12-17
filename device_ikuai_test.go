package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIKuaiAuthPreflightBindingAndRecovery(t *testing.T) {
	// These are offline TLS fixtures. No test connects to a real gateway.
	s := Service{ID: "ikuai", Name: "iKuai", URL: "https://192.168.2.1", Mode: adaptiveMode}
	a := &App{services: []Service{s}, file: filepath.Join(t.TempDir(), "services.json"), password: sha256.Sum256([]byte("fixture")), origin: "https://hub.test", secure: true, key: []byte("fixture-key")}
	cookie := pinTestSession(t, a)
	enable, disable := true, false
	q := devicePinChange{ID: s.ID, URL: s.URL, Password: "fixture", UseIKuai: &enable}
	post := func(req devicePinChange, origin string, session bool, want int) {
		t.Helper()
		body, _ := json.Marshal(req)
		r := httptest.NewRequest("POST", a.origin+"/api/device-pin", bytes.NewReader(body))
		r.Header.Set("Origin", origin)
		if session {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("want %d, got %d: %s", want, w.Code, w.Body.String())
		}
	}
	proxy := func(want int) {
		t.Helper()
		r := httptest.NewRequest("GET", a.origin+"/p/ikuai/", nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("proxy: want %d, got %d", want, w.Code)
		}
	}
	var dialCount, requests atomic.Int32
	var fixtureAddr string
	a.upstreamTransport().DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialCount.Add(1)
		if addr != "192.168.2.1:443" {
			t.Errorf("dial target changed: %s", addr)
		}
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, fixtureAddr)
	}
	fixture := func(name string, trusted bool) {
		cert, seed := syntheticDNSCertificate(t, name)
		up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.TLS == nil || r.TLS.ServerName != iKuaiTLSName || r.Host != "192.168.2.1" {
				t.Error("wrong SNI or HTTP Host")
			}
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("OK"))
		}))
		up.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		up.StartTLS()
		t.Cleanup(up.Close)
		fixtureAddr = up.Listener.Addr().String()
		a.privateTrust = nil
		if trusted {
			// Same system root bundle used by Go on Linux, plus an ephemeral
			// fixture CA for this test only. Never install a host trust anchor.
			roots, err := x509.SystemCertPool()
			if err != nil || !roots.AppendCertsFromPEM(seed) {
				t.Fatal("fixture CA setup", err)
			}
			u, _ := url.Parse(s.URL)
			a.privateTrust = map[string]*deviceTrust{s.ID: a.deviceTrustFor(s.URL, u, roots, "configured", deviceTLSNameBinding{})}
		}
	}
	post(q, a.origin, false, 401)
	post(q, "https://wrong.invalid", true, 403)
	bad := q
	bad.Password = "wrong"
	post(bad, a.origin, true, 401)
	bad = q
	bad.Fingerprint = strings.Repeat("a", 64)
	bad.Verified = true
	post(bad, a.origin, true, 400)
	bad = q
	bad.ID = "nas"
	post(bad, a.origin, true, 400)
	for _, raw := range []string{"http://192.168.2.1", "https://127.0.0.1", "https://192.168.2.1:8443", "https://192.168.2.1/path", "https://ikuai.work", "https://203.0.113.5"} {
		bad = q
		bad.URL = raw
		post(bad, a.origin, true, 400)
	}
	bad = q
	bad.URL = "https://192.168.2.2"
	post(bad, a.origin, true, 409)
	a.totpSecret = []byte("01234567890123456789")
	post(q, a.origin, true, 401)
	a.totpSecret = nil
	spoof := s
	spoof.IKuaiTLSTarget = iKuaiTLSBinding(s)
	if a.save([]Service{spoof}) == nil || dialCount.Load() != 0 {
		t.Fatal("unverified device change")
	}
	fixture(iKuaiTLSName, false)
	post(q, a.origin, true, 502)
	fixture("*.ikuai.work", true)
	post(q, a.origin, true, 502)
	if a.services[0] != s || requests.Load() != 0 {
		t.Fatal("failed verification changed service or reached HTTP")
	}
	fixture(iKuaiTLSName, true)
	a.privateTrust[s.ID].state = "tls_name_configured"
	post(q, a.origin, true, 409)
	a.privateTrust[s.ID].state = "configured"
	a.totpSecret = []byte("01234567890123456789")
	q.OTP = totpCode(a.totpSecret, time.Now().Unix()/30)
	post(q, a.origin, true, 200)
	post(q, a.origin, true, 401) // previous OTP must not be reused
	a.totpSecret = nil
	post(q, a.origin, true, 409)
	if requests.Load() != 0 {
		t.Fatal("preflight must be TLS-only")
	}
	stored := a.services[0]
	if stored.IKuaiTLSTarget != "ikuai@192.168.2.1:443" {
		t.Fatalf("not bound: %+v", stored)
	}
	cfg := a.devicePageTLS(stored)
	if cfg == nil || cfg.ServerName != iKuaiTLSName || cfg.InsecureSkipVerify || cfg.VerifyConnection != nil {
		t.Fatal("must use ordinary name and CA verification")
	}
	if c := a.deviceTLS(s.ID, s.URL); c != nil && c.ServerName != "" {
		t.Fatal("profile applied to metrics")
	}
	if c := (&App{}).devicePageTLS(stored); c.RootCAs != nil || c.InsecureSkipVerify || c.ServerName != iKuaiTLSName {
		t.Fatal("default system roots not preserved")
	}
	proxy(200)
	if requests.Load() != 1 {
		t.Fatal("verified proxy did not reach upstream")
	}
	if err := a.save([]Service{s}); err != nil || a.services[0] != stored {
		t.Fatal("ordinary save changed or lost TLS setting", err)
	}
	buf, e := os.ReadFile(a.file)
	var persisted []Service
	if e != nil || json.Unmarshal(buf, &persisted) != nil || len(persisted) != 1 || persisted[0] != stored || validate(persisted) != nil {
		t.Fatal("setting did not persist", e)
	}
	change := s
	change.URL = "https://192.168.2.2"
	port := s
	port.URL = "https://192.168.2.1:8443"
	if a.save([]Service{change}) == nil || a.save([]Service{port}) == nil || a.save(nil) == nil {
		t.Fatal("silent retarget/deletion")
	}
	conflict := stored
	conflict.TLSPin = strings.Repeat("a", 64)
	conflict.TLSPinTarget = conflict.IKuaiTLSTarget
	if validDevicePin(conflict) {
		t.Fatal("overwriting saved leaf trust")
	}
	report, _ := json.Marshal([]any{a.diagnosticReport(), a.recentEvents()})
	if bytes.Contains(report, []byte(iKuaiTLSName)) || bytes.Contains(report, []byte("192.168.2.1")) || !bytes.Contains(report, []byte("verified_name_enabled")) {
		t.Fatal("diagnostics must expose status, not name or address")
	}
	fixture("other.invalid", true)
	proxy(502)
	fixture(iKuaiTLSName, false)
	proxy(502)
	if requests.Load() != 1 {
		t.Fatal("HTTP reached untrusted upstream after name or chain changed")
	}
	q.UseIKuai = &disable
	dials := dialCount.Load()
	post(q, a.origin, true, 200)
	if a.services[0] != s || a.save([]Service{stored}) == nil || dialCount.Load() != dials {
		t.Fatal("restore or replay policy")
	}
}
