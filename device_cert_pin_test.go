package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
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

func pinTestSession(t *testing.T, a *App) *http.Cookie {
	t.Helper()
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	if !a.addSession("fixture", until) {
		t.Fatal("create session")
	}
	token := until.Format(time.RFC3339) + ".fixture"
	return &http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)}
}

func TestPinProbeAndProxyVerifyExactLeaf(t *testing.T) {
	const name = "fixture-controller.invalid"
	cert, pem := syntheticDNSCertificate(t, name)
	var requests atomic.Int32
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write([]byte("fixture device"))
	}))
	up.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	up.StartTLS()
	defer up.Close()
	// Loopback is only used by this injected fixture, not allowed by production config.
	s := Service{ID: "router", Name: "Router", URL: up.URL, Mode: "strip"}
	if validate([]Service{s}) == nil {
		t.Fatal("loopback must not be accepted via config")
	}
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), key: []byte("fixture-key"), secure: true, origin: "https://hub.test"}
	cookie := pinTestSession(t, a)
	check := func(s Service, ok bool, problem string) {
		t.Helper()
		a.services = []Service{s}
		before := requests.Load()
		p := a.probeDevice(context.Background(), s, false)
		r := httptest.NewRequest("GET", a.origin+"/p/router/", nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if ok {
			if p.Status != 200 || p.Error != "" || w.Code != 200 || w.Body.String() != "fixture device" || requests.Load() != before+2 {
				t.Fatalf("accepted pin: probe=%+v, proxy=%d %s", p, w.Code, w.Body.String())
			}
		} else if p.Error != "tls_certificate" || (problem != "" && p.TLSProblem != problem) || w.Code != 502 || requests.Load() != before {
			t.Fatalf("invalid trust reached upstream: probe=%+v, proxy=%d request delta=%d", p, w.Code, requests.Load()-before)
		}
	}
	check(s, false, "")
	s.TLSPin = fmt.Sprintf("%x", sha256.Sum256(cert.Certificate[0]))
	s.TLSPinTarget = devicePinTarget(s)
	check(s, true, "")
	other := s
	other.TLSPin = strings.Repeat("ab", 32)
	check(other, false, "pin_mismatch")
	other = s
	other.TLSPinTarget = "router@192.168.1.1:443"
	check(other, false, "pin_mismatch")
	other = s
	other.TLSPin = "short"
	check(other, false, "pin_mismatch")
	other = s
	other.TLSPinTarget = ""
	check(other, false, "pin_mismatch")
	other = s
	other.TLSPin, other.TLSPinTarget = "", ""
	check(other, false, "")
	// A configured CA/name rule must remain effective even when a pin matches.
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("fixture CA")
	}
	u, _ := url.Parse(s.URL)
	setName := func(n string) {
		a.privateTrust = map[string]*deviceTrust{s.ID: a.deviceTrustFor(s.URL, u, roots, "configured", deviceTLSNameBinding{Endpoint: fixedDeviceHTTPSAuthority(s.URL), ServerName: n})}
	}
	setName("other.invalid")
	check(s, false, "address_mismatch")
	setName(name)
	check(s, true, "")
	check(other, true, "")
	check(s, true, "")
	a.privateTrust[s.ID].state = "invalid"
	check(s, false, "pin_mismatch")
}

func TestPinRejectsExpiredOrInappropriateLeaf(t *testing.T) {
	cert, _ := syntheticDNSCertificate(t, "router.invalid")
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	s := Service{ID: "router", URL: "https://192.168.2.1", TLSPin: fmt.Sprintf("%x", sha256.Sum256(leaf.Raw))}
	s.TLSPinTarget = devicePinTarget(s)
	a := &App{}
	cfg := a.devicePageTLS(s)
	if cfg == nil || cfg.VerifyConnection == nil || cfg.VerifyConnection(tls.ConnectionState{}) == nil {
		t.Fatal("missing strict leaf verifier")
	}
	for _, mutate := range []func(c *x509.Certificate){
		func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Hour) },
		func(c *x509.Certificate) { c.NotBefore = time.Now().Add(time.Hour) },
		func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} },
	} {
		c := *leaf
		mutate(&c)
		if cfg.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{&c}}) == nil {
			t.Fatal("pin must not disable certificate validity checks")
		}
	}
	for _, change := range []func(s *Service){
		func(s *Service) { s.ID = "other" },
		func(s *Service) { s.URL = "https://192.168.2.2" },
		func(s *Service) { s.URL = "https://192.168.2.1:444" },
		func(s *Service) { s.URL = "http://192.168.2.1" },
	} {
		next := s
		change(&next)
		if validDevicePin(next) {
			t.Fatal("retargeted pin", next)
		}
	}
}

func TestPinAuthenticatedSettingsAndPersistence(t *testing.T) {
	s := Service{ID: "router", Name: "Router", URL: "https://192.168.2.1", Mode: adaptiveMode}
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), password: sha256.Sum256([]byte("fixture")), origin: "https://hub.test", secure: true, key: []byte("fixture-key")}
	if err := a.save([]Service{s}); err != nil {
		t.Fatal(err)
	}
	cookie := pinTestSession(t, a)
	call := func(q devicePinChange, origin string, session bool, want int) {
		t.Helper()
		b, _ := json.Marshal(q)
		r := httptest.NewRequest("POST", a.origin+"/api/device-pin", bytes.NewReader(b))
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
	req := devicePinChange{ID: s.ID, URL: s.URL, Verified: true, Password: "fixture", Fingerprint: strings.Repeat("AB:", 31) + "AB"}
	call(req, a.origin, false, 401)
	call(req, "https://wrong.invalid", true, 403)
	bad := req
	bad.Password = "incorrect"
	call(bad, a.origin, true, 401)
	bad = req
	bad.Verified = false
	call(bad, a.origin, true, 400)
	bad = req
	bad.URL = "http://192.168.2.1"
	call(bad, a.origin, true, 400)
	bad = req
	bad.URL = "https://127.0.0.1"
	call(bad, a.origin, true, 400)
	bad = req
	bad.URL = "https://192.168.2.2"
	call(bad, a.origin, true, 409)
	for _, v := range []string{"", strings.Repeat("1", 40), strings.Repeat("z", 64), strings.Repeat("a", 63) + ":a"} {
		bad = req
		bad.Fingerprint = v
		call(bad, a.origin, true, 400)
	}
	if a.services[0].TLSPin != "" {
		t.Fatal("invalid request changed trust")
	}
	a.totpSecret = []byte("01234567890123456789")
	call(req, a.origin, true, 401)
	req.OTP = totpCode(a.totpSecret, time.Now().Unix()/30)
	call(req, a.origin, true, 200)
	expected := strings.Repeat("ab", 32)
	pinned := a.services[0]
	if pinned.TLSPin != expected || pinned.TLSPinTarget != "router@192.168.2.1:443" {
		t.Fatal("incorrect pin or endpoint")
	}
	call(req, a.origin, true, 401) // replayed OTP
	a.totpSecret = nil
	call(req, a.origin, true, 409) // stale previous
	if err := a.save([]Service{s}); err != nil || a.services[0] != pinned {
		t.Fatal("omitted fields in an ordinary save must retain trust", err)
	}
	changed := s
	changed.URL = "https://192.168.2.2"
	other := pinned
	other.TLSPin = strings.Repeat("cd", 32)
	for _, ss := range [][]Service{nil, {changed}, {other}} {
		if a.save(ss) == nil {
			t.Fatal("ordinary edit must not change trust")
		}
	}
	raw, err := os.ReadFile(a.file)
	var stored []Service
	if err != nil || json.Unmarshal(raw, &stored) != nil || validate(stored) != nil || len(stored) != 1 || stored[0] != pinned {
		t.Fatal("invalid persisted pin", err)
	}
	diag, _ := json.Marshal(a.diagnosticReport())
	if bytes.Contains(diag, []byte(expected)) || bytes.Contains(diag, []byte(pinned.TLSPinTarget)) || !bytes.Contains(diag, []byte("leaf_sha256_pinned")) {
		t.Fatal("diagnostics must expose only pin status")
	}
	remove := devicePinChange{ID: s.ID, URL: s.URL, Previous: expected, Remove: true, Password: "fixture"}
	call(remove, a.origin, true, 200)
	if a.services[0] != s || a.save([]Service{pinned}) == nil {
		t.Fatal("old backups may not re-enable a removed pin")
	}
}
