package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const nativeIPTestAddress = "192.168.2.3:8098"
const nativeIPTestOrigin = "https://" + nativeIPTestAddress

func nativeIPFixture(t *testing.T, dir, ipSAN string, dnsSAN []string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "192.168.2.3"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: dnsSAN,
	}
	if ipSAN != "" {
		cert.IPAddresses = []net.IP{net.ParseIP(ipSAN)}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	for name, value := range map[string][]byte{
		nativeHTTPSFile:    []byte("{\"listen\":\"" + nativeIPTestAddress + "\",\"origin\":\"" + nativeIPTestOrigin + "\"}"),
		"native-https.crt": public,
		"native-https.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), value, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return public
}

func TestNativeHTTPSPrivateIPv4Registration(t *testing.T) {
	for _, tc := range []struct {
		c  nativeHTTPSConfig
		ok bool
	}{
		{nativeHTTPSConfig{nativeIPTestAddress, nativeIPTestOrigin}, true},
		{nativeHTTPSConfig{"10.0.0.1:443", "https://10.0.0.1"}, true},
		{nativeHTTPSConfig{"172.16.0.4:18443", "https://172.16.0.4:18443"}, true},
		{nativeHTTPSConfig{nativeIPTestAddress, "https://192.168.2.3"}, false},
		{nativeHTTPSConfig{nativeIPTestAddress, "https://192.168.2.3:18098"}, false},
		{nativeHTTPSConfig{nativeIPTestAddress, "https://192.168.2.4:8098"}, false},
		{nativeHTTPSConfig{nativeIPTestAddress, "https://192.168.2.3:08098"}, false},
		{nativeHTTPSConfig{nativeIPTestAddress, "https://192.168.002.003:8098"}, false},
		{nativeHTTPSConfig{nativeIPTestAddress, nativeIPTestOrigin + "/login"}, false},
		{nativeHTTPSConfig{nativeIPTestAddress, "https://user@192.168.2.3:8098"}, false},
		{nativeHTTPSConfig{nativeIPTestAddress, "http://192.168.2.3:8098"}, false},
		{nativeHTTPSConfig{"192.168.2.3:8080", "https://192.168.2.3:8080"}, false},
		{nativeHTTPSConfig{"0.0.0.0:8098", "https://0.0.0.0:8098"}, false},
		{nativeHTTPSConfig{"127.0.0.1:8098", "https://127.0.0.1:8098"}, false},
		{nativeHTTPSConfig{"169.254.1.2:8098", "https://169.254.1.2:8098"}, false},
		{nativeHTTPSConfig{"203.0.113.3:8098", "https://203.0.113.3:8098"}, false},
		{nativeHTTPSConfig{"[fd00::3]:8098", "https://[fd00::3]:8098"}, false},
		{nativeHTTPSConfig{"[::ffff:192.168.2.3]:8098", "https://[::ffff:192.168.2.3]:8098"}, false},
	} {
		if _, ok := tc.c.hostname(); ok != tc.ok {
			t.Fatalf("registration %v: want %t got %t", tc.c, tc.ok, ok)
		}
	}
	dir := t.TempDir()
	for _, test := range []struct {
		name, ipSAN string
		dnsSAN      []string
		expired     bool
	}{
		{"CN-only", "", nil, false},
		{"DNS-SAN-spelled-as-IP", "", []string{"192.168.2.3"}, false},
		{"wrong-IP", "192.168.2.4", nil, false},
		{"expired-correct-IP", "192.168.2.3", nil, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			nativeIPFixture(t, dir, test.ipSAN, test.dnsSAN)
			now := time.Now()
			if test.expired {
				now = now.Add(24 * time.Hour)
			}
			if _, _, err := loadNativeHTTPS(dir, now); err == nil || err.Error() != "certificate_name_or_time" {
				t.Fatalf("expected IP SAN/time rejection, got %v", err)
			}
		})
	}
}

// Actual HTTPS requests for a private IPv4 origin, redirected only at dial
// time to a synthetic loopback server. TLS still verifies the IP SAN and the
// explicitly trusted fixture cert. No access to any real LAN device.
func TestNativeHTTPSPrivateIPv4Direct(t *testing.T) {
	dir := t.TempDir()
	const unwantedSNI = "other.fixture.test"
	public := nativeIPFixture(t, dir, "192.168.2.3", []string{unwantedSNI})
	conf, cfg, err := loadNativeHTTPS(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{file: filepath.Join(dir, "services.json"), key: []byte("fixture signing key"), password: sha256.Sum256([]byte("fixture")), secure: true}
	s := httptest.NewUnstartedServer(a.nativeHandler(*conf))
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.TLS = cfg
	s.StartTLS()
	defer s.Close()
	var dial net.Dialer
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(public) {
		t.Fatal("fixture cert")
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, authority string) (net.Conn, error) {
			if network != "tcp" || authority != nativeIPTestAddress {
				return nil, errors.New("unexpected fixture authority")
			}
			return dial.DialContext(ctx, network, s.Listener.Addr().String())
		},
	}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// Even a name that this certificate could otherwise validate may not
	// reach the IP-only listener with SNI.
	if conn, e := tls.Dial("tcp", s.Listener.Addr().String(), &tls.Config{RootCAs: roots, ServerName: unwantedSNI, MinVersion: tls.VersionTLS12}); e == nil {
		conn.Close()
		t.Fatal("named SNI accepted on an IP-only entry")
	} else {
		var verify *tls.CertificateVerificationError
		if errors.As(e, &verify) {
			t.Fatal("server sent a certificate for the wrong SNI")
		}
	}
	untrusted := tr.Clone()
	untrusted.TLSClientConfig.RootCAs = x509.NewCertPool()
	defer untrusted.CloseIdleConnections()
	badClient := &http.Client{Transport: untrusted}
	if resp, e := badClient.Get(nativeIPTestOrigin + "/healthz"); e == nil {
		resp.Body.Close()
		t.Fatal("untrusted IP certificate accepted")
	} else {
		var verify *tls.CertificateVerificationError
		if !errors.As(e, &verify) {
			t.Fatalf("expected untrusted certificate, got %v", e)
		}
	}

	request := func(method, path, host string, header http.Header, cookie *http.Cookie, want int) *http.Response {
		t.Helper()
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader("password=fixture")
		}
		r, e := http.NewRequest(method, nativeIPTestOrigin+path, body)
		if e != nil {
			t.Fatal(e)
		}
		if host != "" {
			r.Host = host
		}
		for k, values := range header {
			for _, v := range values {
				r.Header.Add(k, v)
			}
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		resp, e := c.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		_, e = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if e != nil {
			t.Fatal(e)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s status %d, want %d", method, path, resp.StatusCode, want)
		}
		if resp.TLS == nil || resp.TLS.ServerName != "" || len(resp.TLS.VerifiedChains) == 0 {
			t.Fatal("IP request was not verified without SNI")
		}
		return resp
	}
	request("GET", "/healthz", "", nil, nil, 200)
	request("GET", "/healthz", "192.168.2.4:8098", nil, nil, 421)
	request("GET", "/healthz", "192.168.2.3:18098", nil, nil, 421)
	request("GET", "/healthz", "other.fixture.test:8098", nil, nil, 421)
	request("GET", "/healthz", "", http.Header{"X-Forwarded-Proto": {"https"}}, nil, 400)
	request("GET", "/api/config", "", nil, nil, 401)
	request("POST", "/login", "", nil, nil, 403)
	request("POST", "/login", "", http.Header{"Origin": {"http://" + nativeIPTestAddress}}, nil, 403)
	request("POST", "/login", "", http.Header{"Origin": {"https://192.168.2.3:18098"}}, nil, 403)
	request("POST", "/login", "", http.Header{"Origin": {"https://192.168.2.4:8098"}}, nil, 403)
	request("POST", "/login", "", http.Header{"Origin": {nativeIPTestOrigin, nativeIPTestOrigin}}, nil, 403)

	header := http.Header{"Origin": {nativeIPTestOrigin}}
	login := request("POST", "/login", "", header, nil, 303)
	cookies := login.Cookies()
	if len(cookies) != 1 || cookies[0].Name != nativeSessionCookie || !cookies[0].Secure || !cookies[0].HttpOnly ||
		cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Domain != "" || cookies[0].Path != "/" {
		t.Fatal("missing secure, host-only native session")
	}
	request("GET", "/api/config", "", nil, cookies[0], 200)
	request("POST", "/logout", "", header, cookies[0], 303)
	request("GET", "/api/config", "", nil, cookies[0], 401)
}
