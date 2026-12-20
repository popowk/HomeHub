package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureTLSOrigin = "https://hub.example.test:9443"

func nativeFixture(t *testing.T, dir string) []byte {
	t.Helper()
	cert, certPEM := syntheticDNSCertificate(t, "hub.example.test")
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		nativeHTTPSFile:    []byte(`{"listen":"127.0.0.1:9443","origin":"` + fixtureTLSOrigin + `"}`),
		"native-https.crt": certPEM,
		"native-https.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return certPEM
}

func TestNativeHTTPSOperatorOnlyConfig(t *testing.T) {
	dir := t.TempDir()
	if c, _, err := loadNativeHTTPS(dir, time.Now()); c != nil || err != nil {
		t.Fatal("should be disabled")
	}
	nativeFixture(t, dir)
	c, tlsCfg, err := loadNativeHTTPS(dir, time.Now())
	if err != nil || c.Origin != fixtureTLSOrigin || tlsCfg.MinVersion < tls.VersionTLS12 {
		t.Fatal("valid fixture refused", err)
	}
	for _, s := range []nativeHTTPSConfig{
		{"0.0.0.0:9443", fixtureTLSOrigin}, {"[::]:9443", fixtureTLSOrigin}, {"8.8.8.8:9443", fixtureTLSOrigin},
		{"127.0.0.1:8080", fixtureTLSOrigin}, {"127.0.0.1:0", fixtureTLSOrigin}, {"localhost:9443", fixtureTLSOrigin},
		{c.Listen, "http://hub.example.test:9443"}, {c.Listen, "https://hub.example.test:9443/x"},
		{c.Listen, "https://user@hub.example.test"}, {c.Listen, "https://*.example.test"}, {c.Listen, "https://192.168.2.1:9443"},
	} {
		if _, ok := s.hostname(); ok {
			t.Fatalf("accepted invalid config %+v", s)
		}
	}
	loggedOnly := func(want string) {
		t.Helper()
		if _, _, err := loadNativeHTTPS(dir, time.Now()); err == nil || err.Error() != want {
			t.Fatalf("expected category %s; got %v", want, err)
		}
	}
	name := filepath.Join(dir, nativeHTTPSFile)
	for _, b := range []string{
		`{"listen":"127.0.0.1:9443","origin":"` + fixtureTLSOrigin + `","Origin":"x"}`,
		`{"listen":"127.0.0.1:9443","origin":"` + fixtureTLSOrigin + `","origin":"` + fixtureTLSOrigin + `"}`,
		`{"listen":"127.0.0.1:9443","origin":"` + fixtureTLSOrigin + `"} {}`, `null`,
	} {
		if err := os.WriteFile(name, []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
		loggedOnly("invalid_config")
	}
	if err := os.WriteFile(name, []byte(strings.Repeat(" ", 4097)), 0600); err != nil {
		t.Fatal(err)
	}
	loggedOnly("config_unreadable")
	nativeFixture(t, dir)
	if _, _, err = loadNativeHTTPS(dir, time.Now().Add(24*time.Hour)); err == nil || err.Error() != "certificate_name_or_time" {
		t.Fatal("expired cert accepted")
	}
	other := t.TempDir()
	nativeFixture(t, other)
	k := filepath.Join(dir, "native-https.key")
	otherKey := filepath.Join(other, "native-https.key")
	b, err := os.ReadFile(otherKey)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(k, b, 0600); err != nil {
		t.Fatal(err)
	}
	loggedOnly("invalid_key_pair")
	if err = os.Chmod(k, 0644); err != nil {
		t.Fatal(err)
	}
	loggedOnly("key_unavailable_or_permissions")
	if err = os.Remove(k); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(otherKey, k); err != nil {
		t.Fatal(err)
	}
	loggedOnly("key_unavailable_or_permissions")
	// Malformed optional settings do not touch the ordinary HTTP handler.
	a := &App{file: filepath.Join(dir, "services.json")}
	a.startNativeHTTPS()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8080/healthz", nil))
	if w.Code != 200 || w.Body.String() != "ok\n" {
		t.Fatal("supervisor probe broken")
	}
}

// A real TLS connection, authenticated by an ephemeral test CA. No insecure
// client mode, mock TLS state, network devices, or production credentials.
func TestNativeHTTPSDualListenerEndToEnd(t *testing.T) {
	dir := t.TempDir()
	pemBytes := nativeFixture(t, dir)
	c, cfg, err := loadNativeHTTPS(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{file: filepath.Join(dir, "services.json"), key: []byte("fixture signing key"), password: sha256.Sum256([]byte("fixture"))}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("hub authorization leaked")
		}
		for _, ck := range r.Cookies() {
			if reservedHubCookie(ck.Name) || (ck.Name != "sid" || ck.Value != "device") {
				t.Error("unexpected cookie passed to device")
			}
		}
		if r.URL.Path == "/login" {
			if r.Header.Get("Origin") != "http://"+r.Host {
				t.Error("device form Origin not rewritten")
			}
			for _, name := range []string{nativeSessionCookie, cookieName, "sid"} {
				http.SetCookie(w, &http.Cookie{Name: name, Value: "device", Path: "/", HttpOnly: true})
			}
			http.Redirect(w, r, "/dashboard", http.StatusFound)
			return
		}
		if r.URL.Path == "/dashboard" {
			ck, err := r.Cookie("sid")
			if err != nil || ck.Value != "device" {
				t.Error("device login not retained")
			}
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<html><body>device fixture dashboard</body></html>")
			return
		}
		http.NotFound(w, r)
	}))
	defer up.Close()
	a.services = []Service{{ID: "nas", Name: "NAS fixture", URL: up.URL, Mode: adaptiveMode, TopNav: "on"}}
	plain := httptest.NewServer(a)
	defer plain.Close()
	a.origin = plain.URL
	native := httptest.NewUnstartedServer(a.nativeHandler(*c))
	native.TLS = cfg
	native.StartTLS()
	defer native.Close()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pemBytes) {
		t.Fatal("fixture CA")
	}

	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, native.Listener.Addr().String())
		}}
	defer tr.CloseIdleConnections()
	nc := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	pc := plain.Client()
	pc.CheckRedirect = nc.CheckRedirect
	call := func(client *http.Client, method, addr, host string, h http.Header, cookies ...*http.Cookie) (int, http.Header, string, []*http.Cookie) {
		t.Helper()
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader("password=fixture")
		}
		r, err := http.NewRequest(method, addr, body)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			r.Host = host
		}
		for k, list := range h {
			for _, v := range list {
				r.Header.Add(k, v)
			}
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, ck := range cookies {
			r.AddCookie(ck)
		}
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header, string(b), res.Cookies()
	}
	nh := http.Header{"Origin": {fixtureTLSOrigin}}
	ph := http.Header{"Origin": {plain.URL}}
	status, _, body, _ := call(nc, "GET", fixtureTLSOrigin+"/login", "", nil)
	if status != 200 || strings.Contains(body, "局域网 HTTP") || !strings.Contains(body, "管理密码") {
		t.Fatal("wrong TLS login page", status)
	}
	status, _, body, _ = call(pc, "GET", plain.URL+"/healthz", "", nil)
	if status != 200 || body != "ok\n" {
		t.Fatal("HTTP health changed")
	}
	for _, bad := range []struct {
		method, path, host string
		hdr                http.Header
		want               int
	}{
		{"GET", "/login", "wrong.example.test:9443", nil, 421},
		{"GET", "/healthz", "hub.example.test", nil, 421},
		{"GET", "/api/config", "", http.Header{"X-Forwarded-Proto": {"https"}}, 400},
		{"GET", "/login", "", http.Header{"Forwarded": {"proto=https"}}, 400},
		{"POST", "/login", "", http.Header{"Origin": {"http://hub.example.test:9443"}}, 403},
		{"POST", "/login", "", http.Header{"Origin": {fixtureTLSOrigin, fixtureTLSOrigin}}, 403},
		{"POST", "/login", "", http.Header{"Referer": {"https://other.example.test/"}}, 403},
		{"POST", "/login", "", http.Header{"Sec-Fetch-Site": {"same-origin"}}, 403},
		{"POST", "/login", "", http.Header{"Origin": {fixtureTLSOrigin}, "Sec-Fetch-Site": {"cross-site"}}, 403},
	} {
		status, _, _, _ := call(nc, bad.method, fixtureTLSOrigin+bad.path, bad.host, bad.hdr)
		if status != bad.want {
			t.Fatalf("unexpected result for %s %s: got %d want %d", bad.method, bad.path, status, bad.want)
		}
	}
	// Unknown or missing SNI fails during the TLS handshake, even before HTTP.
	for _, name := range []string{"other.example.test", ""} {
		// Explicit address is loopback, so an empty configured ServerName does not send SNI.
		cl := &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12}
		co, err := tls.Dial("tcp", native.Listener.Addr().String(), cl)
		if err == nil {
			co.Close()
			t.Fatal("unexpected SNI accepted")
		}
		var verify *tls.CertificateVerificationError
		if errors.As(err, &verify) {
			t.Fatal("server presented a certificate for unexpected/missing SNI")
		}
	}
	status, h, _, cs := call(nc, "POST", fixtureTLSOrigin+"/login", "", nh)
	if status != 303 || h.Get("Location") != "/" || len(cs) != 1 || cs[0].Name != nativeSessionCookie || !cs[0].Secure || cs[0].Domain != "" || cs[0].Path != "/" || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("bad native session", status)
	}
	nativeCK := cs[0]
	status, _, _, cs = call(pc, "POST", plain.URL+"/login", "", ph)
	if status != 303 || len(cs) != 1 || cs[0].Name != cookieName || cs[0].Secure {
		t.Fatal("legacy login changed", status)
	}
	plainCK := cs[0]
	for _, p := range []struct {
		c       *http.Client
		base    string
		ck      *http.Cookie
		renamed string
	}{{nc, fixtureTLSOrigin, plainCK, nativeSessionCookie}, {pc, plain.URL, nativeCK, cookieName}} {
		renamed := *p.ck
		renamed.Name = p.renamed
		for _, ck := range []*http.Cookie{p.ck, &renamed} {
			status, _, _, _ = call(p.c, "GET", p.base+"/api/config", "", nil, ck)
			if status != 401 {
				t.Fatal("cross-listener session replay did not fail", status)
			}
		}
	}
	status, _, body, _ = call(nc, "GET", fixtureTLSOrigin+"/api/config", "", nil, nativeCK)
	var data struct {
		Status string `json:"adaptive_proxy_status"`
	}
	if err = json.Unmarshal([]byte(body), &data); err != nil || status != 200 || data.Status != "ready" {
		t.Fatal("native route did not enable authenticated proxy", status)
	}
	status, _, body, _ = call(nc, "GET", fixtureTLSOrigin+"/api/diagnostics", "", nil, nativeCK)
	var diag struct {
		Report struct {
			Adaptive       map[string]any `json:"adaptive_proxy"`
			Authentication map[string]any `json:"authentication"`
			Secure         bool           `json:"secure_cookie"`
		} `json:"report"`
	}
	if status != 200 || json.Unmarshal([]byte(body), &diag) != nil || diag.Report.Adaptive["ingress"] != "native_https" || diag.Report.Authentication["cookie_secure"] != true || !diag.Report.Secure || strings.Contains(body, fixtureTLSOrigin) || strings.Contains(body, nativeCK.Value) || strings.Contains(body, "PRIVATE KEY") {
		t.Fatal("native TLS diagnostics missing or over-disclosing")
	}
	status, _, body, _ = call(pc, "GET", plain.URL+"/api/config", "", nil, plainCK)
	if err = json.Unmarshal([]byte(body), &data); err != nil || status != 200 || data.Status == "ready" {
		t.Fatal("HTTP became proxy-ready", status)
	}
	status, _, _, _ = call(nc, "GET", fixtureTLSOrigin+"/p/nas/", "", nil)
	if status != 401 {
		t.Fatal("proxy no longer requires login")
	}
	// Raw portal cookies and both possible encoded portal cookie names are
	// never forwarded; the old HTTP device credential must also not leak in.
	bait1 := &http.Cookie{Name: nativeDeviceCookiePrefix + encodeServiceCookie("nas", cookieName), Value: "bad"}
	bait2 := &http.Cookie{Name: nativeDeviceCookiePrefix + encodeServiceCookie("nas", nativeSessionCookie), Value: "bad"}
	oldDevice := &http.Cookie{Name: encodeServiceCookie("nas", "old"), Value: "bad"}
	status, h, _, cs = call(nc, "POST", fixtureTLSOrigin+"/p/nas/login", "", nh, nativeCK, plainCK, bait1, bait2, oldDevice)
	if status != 302 || h.Get("Location") != "/p/nas/dashboard" || len(cs) != 1 || cs[0].Name != nativeDeviceCookiePrefix+encodeServiceCookie("nas", "sid") || !cs[0].Secure {
		t.Fatal("device login / isolation", status)
	}
	status, _, body, _ = call(nc, "GET", fixtureTLSOrigin+"/p/nas/dashboard", "", http.Header{"Sec-Fetch-Mode": {"navigate"}, "Sec-Fetch-Dest": {"document"}, "Accept": {"text/html"}}, nativeCK, cs[0])
	if status != 200 || !strings.Contains(body, "device fixture dashboard") || !strings.Contains(body, fixtureTLSOrigin) {
		t.Fatal("dashboard / same-tab navigation not rendered", status, body)
	}
	status, _, _, cs = call(nc, "POST", fixtureTLSOrigin+"/logout", "", nh, nativeCK)
	if status != 303 || len(cs) != 1 || cs[0].Name != nativeSessionCookie || !cs[0].Secure || cs[0].MaxAge >= 0 {
		t.Fatal("native logout", status)
	}
	status, _, _, _ = call(nc, "GET", fixtureTLSOrigin+"/api/config", "", nil, nativeCK)
	if status != 401 {
		t.Fatal("native logout failed", status)
	}
	status, _, _, _ = call(pc, "GET", plain.URL+"/api/config", "", nil, plainCK)
	if status != 200 {
		t.Fatal("legacy session not preserved", status)
	}
}
