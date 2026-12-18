package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/publicsuffix"
)

const isoFixtureUpstream = "https://10.77.25.5:8920"
const isoFixtureLegacy = "http://10.77.25.3:8098"

func isoFixtureConfig(port string) isolatedJellyfinConfig {
	return isolatedJellyfinConfig{"127.0.0.1:" + port, "https://hub.fixed.home.arpa:" + port,
		"https://jelly.fixed.home.arpa:" + port, "127.0.0.1", isoFixtureUpstream}
}

func isoFixtureJSON(c isolatedJellyfinConfig) []byte {
	b, _ := json.Marshal(map[string]string{"listen": c.listen, "portal_origin": c.portal,
		"device_origin": c.device, "client_ipv4": c.client, "upstream": c.upstream})
	return b
}

func isoFixtureKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	return key
}

type isolatedFixtureCA struct {
	roots *x509.CertPool
	cert  *x509.Certificate
	key   *ecdsa.PrivateKey
}

func isoFixtureCA(t *testing.T) isolatedFixtureCA {
	t.Helper()
	key := isoFixtureKey(t)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	p := x509.NewCertPool()
	p.AddCert(cert)
	return isolatedFixtureCA{p, cert, key}
}

func (c isolatedFixtureCA) leaf(t *testing.T, names []string, ips []net.IP) ([]byte, []byte) {
	t.Helper()
	key := isoFixtureKey(t)
	template := &x509.Certificate{SerialNumber: big.NewInt(int64(2 + len(names))), NotBefore: time.Now().Add(-time.Minute),
		NotAfter: time.Now().Add(time.Hour), DNSNames: names, IPAddresses: ips,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, c.cert, &key.PublicKey, c.key)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})
}

func (c isolatedFixtureCA) config(t *testing.T, dir string, cfg isolatedJellyfinConfig, names []string) {
	t.Helper()
	if names == nil {
		p, _ := url.Parse(cfg.portal)
		d, _ := url.Parse(cfg.device)
		names = []string{p.Hostname(), d.Hostname()}
	}
	crt, key := c.leaf(t, names, nil)
	for f, b := range map[string][]byte{isolatedJellyfinConfigFile: isoFixtureJSON(cfg),
		"jellyfin-isolated-https.crt": crt, "jellyfin-isolated-https.key": key} {
		if e := os.WriteFile(filepath.Join(dir, f), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
}

func TestIsolatedJellyfinOperatorLocalConfig(t *testing.T) {
	d := t.TempDir()
	now := time.Now()
	if c, k, err := loadIsolatedJellyfin(d, now); c != nil || k != nil || err != nil {
		t.Fatal("feature should be absent unless operator enables it")
	}
	f := isoFixtureConfig("9443")
	if !f.valid() {
		t.Fatal("valid local fixture declined")
	}
	for _, bad := range []func(*isolatedJellyfinConfig){
		func(c *isolatedJellyfinConfig) { c.listen = "0.0.0.0:9443" },
		func(c *isolatedJellyfinConfig) { c.listen = "127.0.0.1:8098" },
		func(c *isolatedJellyfinConfig) { c.portal = "https://hub.example.com:9443" },
		func(c *isolatedJellyfinConfig) { c.device = c.portal },
		func(c *isolatedJellyfinConfig) { c.device = "https://jelly.alt.home.arpa:9380" },
		func(c *isolatedJellyfinConfig) { c.device = "https://*.fixed.home.arpa:9443" },
		func(c *isolatedJellyfinConfig) { c.device += "/web/" },
		func(c *isolatedJellyfinConfig) { c.client = "8.8.8.8" },
		func(c *isolatedJellyfinConfig) { c.upstream = "http://10.77.25.5:8096" },
		func(c *isolatedJellyfinConfig) { c.upstream = "https://public.example:8920" },
		func(c *isolatedJellyfinConfig) { c.upstream = "https://10.77.25.5:8920/?secret=fixture" },
	} {
		c := f
		bad(&c)
		if c.valid() {
			t.Errorf("invalid fixture accepted: %+v", c)
		}
	}
	if _, err := decodeIsolatedJellyfin([]byte(strings.Replace(string(isoFixtureJSON(f)), "{", `{"listen":"127.0.0.1:9443",`, 1))); err == nil {
		t.Fatal("duplicate config field accepted")
	}
	ca := isoFixtureCA(t)
	ca.config(t, d, f, []string{"*.fixed.home.arpa", "hub.fixed.home.arpa"})
	if _, _, err := loadIsolatedJellyfin(d, now); err == nil {
		t.Fatal("wildcard was accepted as a dedicated exact SAN")
	}
	ca.config(t, d, f, nil)
	if c, cfg, err := loadIsolatedJellyfin(d, now); err != nil || *c != f || cfg.MinVersion < tls.VersionTLS12 {
		t.Fatal("two-host TLS fixture not accepted", err)
	}
	native := filepath.Join(d, nativeHTTPSFile)
	for _, occupied := range []string{":9443", "0.0.0.0:9443", "[::]:9443", "10.77.25.3:9443", "127.0.0.1:9443"} {
		b, _ := json.Marshal(map[string]string{"listen": occupied, "origin": "https://old.example:9443"})
		if err := os.WriteFile(native, b, 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := loadIsolatedJellyfin(d, now); err == nil || err.Error() != "listen_conflicts_native_https" {
			t.Fatalf("another native listener could race for the isolated port: %s (%v)", occupied, err)
		}
	}
	if err := os.WriteFile(native, []byte(`{"listen":"[::]:9444","origin":"https://old.example:9444"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if c, _, err := loadIsolatedJellyfin(d, now); err != nil || c == nil {
		t.Fatal("different native HTTPS port should not conflict", err)
	}
	if err := os.WriteFile(native, []byte(`{"listen":null}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadIsolatedJellyfin(d, now); err == nil || err.Error() != "native_listener_unreadable" {
		t.Fatal("ambiguous native configuration bypassed reservation", err)
	}
	binding := &App{services: []Service{{ID: "jellyfin", Mode: "adapt", URL: "http://10.77.25.9:8096"}}}
	if _, err := binding.newIsolatedJellyfin(f); err == nil {
		t.Fatal("unregistered HTTPS target accepted")
	}
}

type jellyIsoReply struct {
	code   int
	body   string
	header http.Header
	cookie []*http.Cookie
}

func TestIsolatedJellyfinHTTPSFlowAndLegacy8098(t *testing.T) {
	var tlsCalls, plainCalls atomic.Int32
	// Use loopback only while retaining an IP-verified Jellyfin fixture upstream.
	ca := isoFixtureCA(t)
	up := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tlsCalls.Add(1)
		if r.Host != "10.77.25.5:8920" || r.TLS == nil {
			t.Error("not the fixed TLS upstream")
		}
		for _, c := range r.Cookies() {
			if jellyIsoReservedCookie(c.Name) || (c.Name == "vendor" && c.Value != "fixture") {
				t.Error("gateway or unproven cookie leaked upstream")
			}
		}
		switch r.URL.Path {
		case jellyIsoNative:
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'self'")
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Set-Cookie", jellyIsoCookie+"=forged; Domain=fixed.home.arpa; Path=/")
			w.Header().Add("Set-Cookie", "vendor=fixture; Domain=fixed.home.arpa; Path=/; HttpOnly")
			fmt.Fprint(w, "native Jellyfin page")
		case "/Users/AuthenticateByName":
			if r.Method != http.MethodPost || r.Header.Get("Origin") != isoFixtureUpstream ||
				!jellyAuthorization(r.Header.Get("Authorization")) {
				t.Error("native scoped application authorization or source not preserved")
			}
			b, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
			if string(b) != `{"Username":"dummy-device","Pw":"fixture-only"}` {
				t.Error("native synthetic body not preserved")
			}
			fmt.Fprint(w, "native-login-ok")
		case "/":
			w.Header().Set("Location", isoFixtureUpstream+jellyIsoNative+"#/login")
			w.WriteHeader(http.StatusFound)
		case "/vendor-csp":
			w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
			fmt.Fprint(w, "native CSP only")
		case "/redirect-outside":
			w.Header().Set("Location", "http://10.77.25.5:8096/")
			w.WriteHeader(http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	crt, key := ca.leaf(t, nil, []net.IP{net.ParseIP("10.77.25.5")})
	cert, err := tls.X509KeyPair(crt, key)
	if err != nil {
		t.Fatal(err)
	}
	up.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	up.StartTLS()
	defer up.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plainCalls.Add(1)
		fmt.Fprint(w, "legacy HTTP device")
	}))
	defer plain.Close()

	pair := httptest.NewUnstartedServer(nil)
	defer pair.Close()
	_, port, _ := net.SplitHostPort(pair.Listener.Addr().String())
	cfg := isoFixtureConfig(port)
	dir := t.TempDir()
	ca.config(t, dir, cfg, nil)
	c, tl, err := loadIsolatedJellyfin(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := Service{ID: "jellyfin", Mode: "adapt", URL: "http://10.77.25.5:8096", TopNav: "on"}
	a := &App{services: []Service{s}, origin: isoFixtureLegacy, file: filepath.Join(dir, "services.json"), key: []byte("only a synthetic app signing key"), password: sha256.Sum256([]byte("fixture-only"))}
	if err := a.setAppLAN(lanHTTPSettings{Origin: isoFixtureLegacy, Subnet: "10.77.25.0/24"}, false); err != nil {
		t.Fatal(err)
	}
	a.upstreamTransport().DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		var endpoint string
		switch addr {
		case "10.77.25.5:8920":
			endpoint = up.Listener.Addr().String()
		case "10.77.25.5:8096":
			endpoint = plain.Listener.Addr().String()
		default:
			return nil, fmt.Errorf("unexpected non-fixture upstream %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, endpoint)
	}
	raw, _ := url.Parse(s.URL)
	a.privateTrust = map[string]*deviceTrust{"jellyfin": a.deviceTrustFor(s.URL, raw, ca.roots, "configured", deviceTLSNameBinding{})}
	g, err := a.newIsolatedJellyfin(*c)
	if err != nil {
		t.Fatal(err)
	}
	pair.Config.Handler, pair.TLS = g, tl
	pair.StartTLS()
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca.roots}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", pair.Listener.Addr().String())
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Jar: jar, Transport: tr, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	send := func(method, address, host, body string, headers http.Header) jellyIsoReply {
		t.Helper()
		r, e := http.NewRequest(method, address, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		if host != "" {
			r.Host = host
		}
		if headers != nil {
			r.Header = headers.Clone()
		}
		response, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer response.Body.Close()
		b, e := io.ReadAll(response.Body)
		if e != nil {
			t.Fatal(e)
		}
		return jellyIsoReply{response.StatusCode, string(b), response.Header, response.Cookies()}
	}

	legacy := func(method, route, body string, cookie *http.Cookie) jellyIsoReply {
		r := httptest.NewRequest(method, isoFixtureLegacy+route, strings.NewReader(body))
		r.RemoteAddr = "10.77.25.8:13999"
		if method == http.MethodPost {
			r.Header.Set("Origin", isoFixtureLegacy)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return jellyIsoReply{w.Code, w.Body.String(), w.Header(), w.Result().Cookies()}
	}
	if w := legacy(http.MethodGet, "/healthz", "", nil); w.code != 200 || w.body != "ok\n" {
		t.Fatal("legacy health changed")
	}
	l := legacy(http.MethodPost, "/login", "password=fixture-only", nil)
	if l.code != 303 || len(l.cookie) != 1 || l.cookie[0].Name != cookieName || l.cookie[0].Secure {
		t.Fatal("legacy login changed", l.code)
	}
	if w := legacy(http.MethodGet, "/p/jellyfin/web/index.html", "", l.cookie[0]); w.code != 200 || w.body != "legacy HTTP device" {
		t.Fatal("legacy 8098 route changed", w.code, w.body)
	}

	j, _ := url.Parse(c.device)
	if w := send(http.MethodGet, c.portal+"/healthz", j.Host, "", nil); w.code != 421 {
		t.Fatal("mismatched SNI/Host accepted", w.code)
	}
	if w := send(http.MethodGet, c.portal+"/healthz", "", "", http.Header{"X-Forwarded-For": {"10.77.25.8"}}); w.code != 403 {
		t.Fatal("forwarded request accepted", w.code)
	}
	unknown := "https://other.fixed.home.arpa:" + port
	if r, e := client.Get(unknown + "/healthz"); e == nil {
		r.Body.Close()
		t.Fatal("unknown SNI passed TLS")
	}
	if w := send(http.MethodGet, c.device+jellyIsoNative, "", "", nil); w.code != 401 || tlsCalls.Load() != 0 || plainCalls.Load() != 1 {
		t.Fatal("alias reached a device without its own session", w.code)
	}
	if w := send(http.MethodPost, c.portal+"/login", "", "password=fixture-only",
		http.Header{"Origin": {c.portal}, "Content-Type": {"application/x-www-form-urlencoded"}}); w.code != 303 {
		t.Fatal("portal sign-in failed", w.code)
	}
	if w := send(http.MethodGet, c.portal+"/api/config", "", "", nil); w.code != 200 || !strings.Contains(w.body, `"jellyfin_isolated":true`) {
		t.Fatal("isolated entry was not advertised on the selected portal", w.code)
	}
	if w := send(http.MethodGet, c.portal+"/p/jellyfin/", "", "", nil); w.code != 303 || w.header.Get("Location") != jellyIsoWorkspace {
		t.Fatal("new portal still allowed the shared-origin Jellyfin path", w.code)
	}
	entry := send(http.MethodGet, c.portal+jellyIsoWorkspace, "", "", nil)
	if entry.code != 200 || !strings.Contains(entry.body, c.device+jellyIsoNative) ||
		!strings.Contains(entry.header.Get("Content-Security-Policy"), "frame-src "+c.device) {
		t.Fatal("incorrect workspace origin", entry.code)
	}
	page := send(http.MethodGet, c.portal+jellyIsoLogin, "", "", nil)
	grant := regexp.MustCompile(`name="grant" type="hidden" value="([A-Za-z0-9_-]{43})"`).FindStringSubmatch(page.body)
	if page.code != 200 || len(grant) != 2 || !strings.Contains(page.body, c.device+jellyIsoGrant) {
		t.Fatal("missing exact-origin handoff", page.code)
	}
	body := "grant=" + grant[1]
	h := http.Header{"Origin": {c.portal}, "Content-Type": {"application/x-www-form-urlencoded"},
		"Sec-Fetch-Site": {"same-site"}, "Sec-Fetch-Mode": {"navigate"}, "Sec-Fetch-Dest": {"document"}, "Sec-Fetch-User": {"?1"}}
	spoof := h.Clone()
	spoof.Set("Origin", "https://sibling.fixed.home.arpa:"+port)
	if w := send(http.MethodPost, c.device+jellyIsoGrant, "", body, spoof); w.code != 403 {
		t.Fatal("sibling bootstrap permitted", w.code)
	}
	cross := h.Clone()
	cross.Del("Sec-Fetch-User")
	if w := send(http.MethodPost, c.device+jellyIsoGrant, "", body, cross); w.code != 403 {
		t.Fatal("bootstrap without browser gesture permitted", w.code)
	}
	gateway := send(http.MethodPost, c.device+jellyIsoGrant, "", body, h)
	if gateway.code != 303 || gateway.header.Get("Location") != c.device+jellyIsoLogin || len(gateway.cookie) != 1 {
		t.Fatal("handoff didn't produce exactly one independent cookie", gateway.code)
	}
	ck := gateway.cookie[0]
	if ck.Name != jellyIsoCookie || ck.Domain != "" || ck.Path != "/" || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode {
		t.Fatal("incorrect gateway cookie isolation")
	}
	if w := send(http.MethodPost, c.device+jellyIsoGrant, "", body, h); w.code != 401 {
		t.Fatal("single use grant replayed", w.code)
	}
	hop := http.Header{"Sec-Fetch-Site": {"same-site"}, "Sec-Fetch-Mode": {"navigate"}, "Sec-Fetch-Dest": {"document"}, "Referer": {c.portal + "/"}}
	if w := send(http.MethodGet, c.device+jellyIsoLogin, "", "", hop); w.code != 200 ||
		!strings.Contains(w.body, jellyIsoReturn) || !strings.Contains(w.body, jellyIsoNative) {
		t.Fatal("same-tab login shell or return link unavailable", w.code)
	}
	hop.Set("Sec-Fetch-Dest", "iframe")
	// A raw cookie with a sibling Domain is not the gateway-issued __Host- cookie.
	jar.SetCookies(j, []*http.Cookie{{Name: "vendor", Value: "sibling-forged", Domain: "fixed.home.arpa", Path: "/"}})
	if w := send(http.MethodGet, c.device+jellyIsoNative, "", "", hop); w.code != 200 || w.body != "native Jellyfin page" ||
		w.header.Get("X-Frame-Options") != "SAMEORIGIN" || w.header.Get("Content-Security-Policy") != "default-src 'self'; frame-ancestors 'self'" ||
		len(w.header.Values("Content-Security-Policy")) != 1 ||
		w.header.Get("Access-Control-Allow-Origin") != "" || len(w.cookie) != 1 ||
		!strings.HasPrefix(w.cookie[0].Name, jellyIsoVendorCookiePrefix) || w.cookie[0].Domain != "" || !w.cookie[0].Secure || !w.cookie[0].HttpOnly {
		t.Fatal("native device policy or cookie boundary changed", w.code)
	}
	if w := send(http.MethodGet, c.device+"/vendor-csp", "", "", nil); w.code != 200 ||
		len(w.header.Values("Content-Security-Policy")) != 2 ||
		w.header.Values("Content-Security-Policy")[0] != "default-src 'self'; frame-ancestors 'none'" ||
		w.header.Values("Content-Security-Policy")[1] != "frame-ancestors 'self' "+c.portal {
		t.Fatal("native CSP was not intersected with the dedicated frame allowlist", w.code, w.header)
	}
	if w := send(http.MethodGet, c.device+"/", "", "", nil); w.code != 302 || w.header.Get("Location") != jellyIsoNative+"#/login" {
		t.Fatal("local HTTPS upstream redirect wrong", w.code)
	}
	if w := send(http.MethodGet, c.device+"/redirect-outside", "", "", nil); w.code != 502 {
		t.Fatal("unsafe upstream HTTP fallback accepted", w.code)
	}
	wantAuth := http.Header{"Origin": {c.device}, "Content-Type": {"application/json"},
		"Authorization": {`MediaBrowser Client="fixture", Device="desktop", DeviceId="fake", Version="1"`}}
	const dummy = `{"Username":"dummy-device","Pw":"fixture-only"}`
	if w := send(http.MethodPost, c.device+"/Users/AuthenticateByName", "", dummy, wantAuth); w.code != 200 || w.body != "native-login-ok" {
		t.Fatal("device-only synthetic vendor login failed", w.code)
	}
	wantAuth.Set("Origin", c.portal)
	if w := send(http.MethodPost, c.device+"/Users/AuthenticateByName", "", dummy, wantAuth); w.code != 403 {
		t.Fatal("portal origin could post native credentials", w.code)
	}
	if w := send(http.MethodGet, c.device+jellyIsoReturn, "", "", nil); w.code != 303 || w.header.Get("Location") != c.portal+jellyIsoWorkspace {
		t.Fatal("return left the original HomeHub alias", w.code)
	}
	p, _ := url.Parse(c.portal)
	for _, seen := range jar.Cookies(p) {
		if seen.Name == jellyIsoCookie {
			t.Fatal("device gate leaked to portal")
		}
	}
	for _, seen := range jar.Cookies(j) {
		if seen.Name == nativeSessionCookie || seen.Name == cookieName {
			t.Fatal("HomeHub cookie leaked to device")
		}
	}
	if w := send(http.MethodPost, c.portal+"/logout", "", "", http.Header{"Origin": {c.portal}}); w.code != 303 {
		t.Fatal("portal logout failed", w.code)
	}
	if w := send(http.MethodGet, c.device+jellyIsoNative, "", "", nil); w.code != 401 {
		t.Fatal("device gateway survived portal logout", w.code)
	}
	if plainCalls.Load() != 1 {
		t.Fatal("dedicated gateway touched legacy HTTP")
	}
}

func TestJellyIsoVendorCookiesProtectOriginalPathAndHost(t *testing.T) {
	c := &http.Cookie{Name: "vendorSID", Value: "dummy", Path: "/web/private", Domain: ".fixed.home.arpa", HttpOnly: true}
	if !jellyIsoEncodeCookie(c, "/web/login") || !strings.HasPrefix(c.Name, jellyIsoVendorCookiePrefix) ||
		c.Path != "/" || c.Domain != "" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatal("vendor cookie not rebound to the dedicated device origin")
	}
	for _, route := range []string{"/", "/web/private-sibling", "/web/other"} {
		candidate := *c
		if _, ok := jellyIsoNativeCookie(&candidate, route); ok {
			t.Fatalf("vendor cookie scope widened to %s", route)
		}
	}
	candidate := *c
	if _, ok := jellyIsoNativeCookie(&candidate, "/web/private/a"); !ok || candidate.Name != "vendorSID" {
		t.Fatal("valid native cookie scope lost")
	}
	raw := &http.Cookie{Name: "vendorSID", Value: "sibling"}
	if _, ok := jellyIsoNativeCookie(raw, "/web/private"); ok {
		t.Fatal("domain-scoped sibling can imitate a vendor cookie")
	}
	if jellyIsoEncodeCookie(raw, "/web/private") {
		t.Fatal("pilot added a JavaScript-readable vendor cookie")
	}
}
