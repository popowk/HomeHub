package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExplicitTLSDeviceNameConfig(t *testing.T) {
	good := `{"ikuai":{"endpoint":"https://192.168.2.1","server_name":"ROUTER.home.test"}}`
	got, err := parseDeviceTLSNames(good)
	if err != nil || got["ikuai"].Endpoint != "192.168.2.1:443" || got["ikuai"].ServerName != "router.home.test" {
		t.Fatalf("valid configuration not recognized: %v, %v", got, err)
	}
	for _, invalid := range []string{
		`{"ikuai":{"endpoint":"https://198.51.100.2","server_name":"router.home.test"}}`,
		`{"ikuai":{"endpoint":"http://192.168.2.1","server_name":"router.home.test"}}`,
		`{"ikuai":{"endpoint":"https://router.home.test","server_name":"router.home.test"}}`,
		`{"ikuai":{"endpoint":"https://192.168.2.1:0","server_name":"router.home.test"}}`,
		`{"ikuai":{"endpoint":"https://192.168.2.1","server_name":"*.home.test"}}`,
		`{"ikuai":{"endpoint":"https://192.168.2.1","server_name":"192.168.2.1"}}`,
		`{"ikuai":{"endpoint":"https://192.168.2.1","server_name":"router.home.test","unknown":true}}`,
		`{"ikuai":{"endpoint":"https://192.168.2.1","server_name":"router.home.test"},"ikuai":{"endpoint":"https://192.168.2.1","server_name":"router.home.test"}}`,
		good + " {}",
	} {
		if cfg, err := parseDeviceTLSNames(invalid); err == nil || len(cfg) != 0 {
			t.Fatal("must reject invalid binding")
		}
	}
}

func syntheticDNSCertificate(t *testing.T, name string) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestVerifiedTLSDeviceNameUsesSamePrivateEndpointForProbeAndProxy(t *testing.T) {
	const dnsName = "fixture-controller.invalid"
	cert, trustPEM := syntheticDNSCertificate(t, dnsName)
	_, anotherCA := syntheticDNSCertificate(t, "other-ca.invalid")
	var listener net.Listener
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != listener.Addr().String() || r.TLS == nil || r.TLS.ServerName != dnsName {
			t.Error("TLS name must not change the private dial target or HTTP authority")
			http.Error(w, "wrong fixture origin", 400)
			return
		}
		if r.URL.Path == "/external" {
			http.Redirect(w, r, "https://elsewhere.invalid/", 302)
			return
		}
		w.Write([]byte("device fixture"))
	}))
	listener = upstream.Listener
	upstream.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	upstream.StartTLS()
	defer upstream.Close()
	s := Service{ID: "ikuai", Name: "Fixture", URL: upstream.URL, Mode: "strip"}
	dir := t.TempDir()
	set := func(name string, ca []byte) *App {
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(ca) {
			t.Fatal("invalid fixture CA")
		}
		a := &App{services: []Service{s}, file: filepath.Join(dir, "services.json"), key: []byte("fixture-key")}
		u, _ := url.Parse(s.URL)
		// Fixture-only injection; the production env parser independently
		// requires a literal private IP and cannot accept this loopback.
		binding := deviceTLSNameBinding{Endpoint: fixedDeviceHTTPSAuthority(s.URL), ServerName: name}
		a.privateTrust = map[string]*deviceTrust{"ikuai": a.deviceTrustFor(s.URL, u, roots, "configured", binding)}
		return a
	}
	proxy := func(a *App, path string) *httptest.ResponseRecorder {
		until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
		a.addSession("fixture", until)
		token := until.Format(time.RFC3339) + ".fixture"
		r := httptest.NewRequest("GET", "http://hub/p/ikuai/"+path, nil)
		r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	a := set(dnsName, trustPEM)
	if p := a.probeDevice(context.Background(), s, false); p.Status != 200 || p.Error != "" {
		t.Fatalf("verified DNS name and CA should succeed: %+v", p)
	}
	if w := proxy(a, ""); w.Code != 200 || w.Body.String() != "device fixture" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := proxy(a, "external"); w.Code != 502 {
		t.Fatal("redirect policy widened", w.Code)
	}
	if a.deviceTLS("another-device", s.URL) != nil {
		t.Fatal("TLS name leaked to another device")
	}
	for _, next := range []string{s.URL + "/metrics", "https://" + net.JoinHostPort(listener.Addr().(*net.TCPAddr).IP.String(), "444")} {
		if cfg := a.deviceTLS("ikuai", next); cfg == nil || cfg.ServerName != "" {
			t.Fatal("CA may persist on same host, but TLS name cannot cross endpoint/port")
		}
	}
	diag, _ := json.Marshal(a.deviceTrustSummary())
	if strings.Contains(string(diag), dnsName) {
		t.Fatal("TLS name leaked to diagnostics")
	}
	for _, fault := range []struct {
		name, problem string
		ca            []byte
	}{{"wrong-device.invalid", "address_mismatch", trustPEM}, {dnsName, "untrusted_issuer", anotherCA}} {
		a = set(fault.name, fault.ca)
		if p := a.probeDevice(context.Background(), s, false); p.Error != "tls_certificate" || p.TLSProblem != fault.problem {
			t.Fatalf("wrong name/CA should fail: %+v", p)
		}
		if w := proxy(a, ""); w.Code != 502 {
			t.Fatal("probe/proxy verification mismatch", w.Code)
		}
	}
}

func TestConfiguredTLSNameCannotSurvivePrivateEndpointChange(t *testing.T) {
	const dnsName = "router.home.test"
	const first = "https://192.168.2.1:443"
	const other = "https://192.168.2.1:8443"
	t.Setenv(deviceTLSNamesEnv, `{"ikuai":{"endpoint":"https://192.168.2.1","server_name":"router.home.test"}}`)
	if _, err := parseDeviceTLSNames(`{"ikuai":{"endpoint":"https://127.0.0.1:443","server_name":"router.home.test"}}`); err == nil {
		t.Fatal("public config accepted test-only loopback")
	}
	s := Service{ID: "ikuai", Name: "Fixture", URL: first, Mode: "strip"}
	a := &App{services: []Service{s}, file: filepath.Join(t.TempDir(), "services.json")}
	a.loadDeviceTrust()
	if cfg := a.deviceTLS(s.ID, first); cfg == nil || cfg.ServerName != dnsName {
		t.Fatal("verified binding not loaded for the configured literal IP")
	}
	a.services[0].URL = other
	if cfg := a.deviceTLS(s.ID, other); cfg != nil && cfg.ServerName != "" {
		t.Fatal("name inherited by same IP at a different port")
	}
	a.loadDeviceTrust()
	if cfg := a.deviceTLS(s.ID, other); cfg != nil && cfg.ServerName != "" {
		t.Fatal("stale TLS binding revived after restart")
	}
	if got := a.deviceTrustSummary()[s.ID]; got != "tls_name_endpoint_mismatch" {
		t.Fatal(got)
	}
}
