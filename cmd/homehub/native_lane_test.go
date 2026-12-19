package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"golang.org/x/net/html"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestNativeLaneStrictConfiguration(t *testing.T) {
	for _, cfg := range []string{
		"{}", "null", "[]",
		`{"listen":"127.0.0.1:18443","qbittorrent":null}`,
		`{"listen":"127.0.0.1:18443","Listen":"127.0.0.1:18444","qbittorrent":{}}`,
		`{"listen":"127.0.0.1:18443","listen":"127.0.0.1:18444","qbittorrent":{}}`,
		`{"listen":"127.0.0.1:18443","jellyfin":{"address":"127.0.0.1:18444","address":"127.0.0.1:19444"}}`,
		`{"listen":"127.0.0.1:18443","jellyfin":{"address":"127.0.0.1:18444","url":"http://unknown.test"}}`,
		`{"listen":"127.0.0.1:18443","jellyfin":{"address":null}}`,
		`{"listen":"127.0.0.1:18443","qbittorrent":{}} {}`,
	} {
		if _, e := decodeNativeLane(strings.NewReader(cfg)); e == nil {
			t.Fatalf("unexpected accepted configuration: %s", cfg)
		}
	}
	for _, address := range []string{"localhost:18443", ":18443", "0.0.0.0:18443", "203.0.113.1:18443", "[::]:18443", "[::ffff:127.0.0.1]:18443", "127.0.0.1:018443", "127.0.0.1:0", "127.0.0.1:443", "127.0.0.1:8080", "127.0.0.1:8098"} {
		if _, e := laneFront(address); e == nil {
			t.Fatalf("allowed unexpected bind %s", address)
		}
	}
	for _, address := range []string{"127.0.0.1:18443", "[::1]:18443", "192.168.1.100:18443", "[fd00::1]:18443"} {
		if _, e := laneFront(address); e != nil {
			t.Fatal(e)
		}
	}
	front := netip.MustParseAddrPort("127.0.0.1:18443")
	for _, target := range []nativeLaneTarget{
		{address: "public.invalid:443", name: ""}, {address: "203.0.113.1:443", name: ""}, {address: "169.254.1.2:443", name: ""}, {address: "[fe80::1%lo0]:443", name: ""},
		{address: "http://192.168.1.2:443", name: ""}, {address: "192.168.1.2:443", name: "other.invalid/foo"}, {address: "192.168.1.2:443", name: "192.168.1.3"},
		{address: "127.0.0.1:18443", name: ""}, {address: "[::ffff:192.168.1.2]:443", name: ""}, {address: "0.0.0.0:443", name: ""},
	} {
		if _, _, e := laneTarget(&target, front); e == nil {
			t.Fatalf("allowed unregistered target %+v", target)
		}
	}
	if a, n, e := laneTarget(&nativeLaneTarget{address: "192.168.1.2:443", name: "q.fixture.test"}, front); e != nil || !a.Addr().IsPrivate() || n != "q.fixture.test" {
		t.Fatal("private target and verified DNS name should be allowed")
	}
	if a, n, e := laneTarget(&nativeLaneTarget{address: "[fd00::7]:443", name: ""}, front); e != nil || a.Addr().String() != n {
		t.Fatal("private IPv6 IP SAN target should be allowed")
	}
}

type nativeLaneTestPEM struct {
	cert, key, ca []byte
}

func laneFixturePEM(t *testing.T, dns string) nativeLaneTestPEM {
	t.Helper()
	key := func() *ecdsa.PrivateKey {
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		return k
	}
	rootKey, leafKey := key(), key()
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "HomeHub synthetic test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, e := x509.CreateCertificate(rand.Reader, ca, ca, &rootKey.PublicKey, rootKey)
	if e != nil {
		t.Fatal(e)
	}
	root, e := x509.ParseCertificate(der)
	if e != nil {
		t.Fatal(e)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "HomeHub synthetic server"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage: x509.KeyUsageDigitalSignature}
	if dns != "" {
		leaf.DNSNames = []string{dns}
	}
	cert, e := x509.CreateCertificate(rand.Reader, leaf, root, &leafKey.PublicKey, rootKey)
	if e != nil {
		t.Fatal(e)
	}
	keyPEM, e := x509.MarshalPKCS8PrivateKey(leafKey)
	if e != nil {
		t.Fatal(e)
	}

	return nativeLaneTestPEM{pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyPEM}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}
func laneTestWrite(t *testing.T, dir, name string, b []byte, mode os.FileMode) {
	t.Helper()
	if e := os.WriteFile(filepath.Join(dir, name), b, mode); e != nil {
		t.Fatal(e)
	}
}

const testLanePassword = "temporary-lane-fixture-secret"
const testLaneTOTP = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"

func laneTestDirectory(t *testing.T, front string, ca []byte) string {
	t.Helper()
	d := t.TempDir()
	if e := os.Chmod(d, 0700); e != nil {
		t.Fatal(e)
	}
	laneTestWrite(t, d, "native-lane.password", []byte(testLanePassword+"\n"), 0600)
	laneTestWrite(t, d, "native-lane.json", []byte(fmt.Sprintf(`{"listen":%q,"qbittorrent":{"address":"127.0.0.1:18444","tls_name":"q.fixture.test"}}`, front)), 0600)
	if ca != nil {
		laneTestWrite(t, d, "qbittorrent-ca.pem", ca, 0644)
	}
	return d
}
func TestNativeLaneCredentialAndTrustFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a Unix private config directory")
	}
	p := laneFixturePEM(t, "q.fixture.test")
	d := laneTestDirectory(t, "127.0.0.1:18443", p.ca)
	l, e := loadNativeLane(d)
	if e != nil {
		t.Fatal(e)
	}
	defer l.portal.close()
	if l.portal.j != nil || l.portal.q == nil || !l.portal.hub.verifyPassword(testLanePassword) || l.portal.hub.verifyPassword("HOMEHUB_PASSWORD") {
		t.Fatal("wrong registry or credentials")
	}
	configPath := filepath.Join(d, "native-lane.json")
	saved := filepath.Join(d, "saved.json")
	if e = os.Rename(configPath, saved); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(saved, configPath); e != nil {
		t.Fatal(e)
	}
	if _, e = loadNativeLane(d); e == nil {
		t.Fatal("linked configuration accepted")
	}
	if e = os.Remove(configPath); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(saved, configPath); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(filepath.Join(d, "native-lane.password"), 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = loadNativeLane(d); e == nil {
		t.Fatal("non-private password accepted")
	}
	if e = os.Chmod(filepath.Join(d, "native-lane.password"), 0600); e != nil {
		t.Fatal(e)
	}
	laneTestWrite(t, d, "qbittorrent-ca.pem", append(append([]byte{}, p.ca...), []byte("not PEM")...), 0644)
	if _, e = loadNativeLane(d); e == nil {
		t.Fatal("malformed trust bundle accepted")
	}
	laneTestWrite(t, d, "qbittorrent-ca.pem", p.ca, 0644)
	if e = os.Chmod(d, 0755); e != nil {
		t.Fatal(e)
	}
	if _, e = laneRoot(d); e == nil {
		t.Fatal("non-private state directory accepted")
	}
}

func TestNativeLaneCLISubprocess(t *testing.T) {
	// Only the separate test process sets this environment variable. Its
	// main() executes the actual command dispatch and signal handler.
	if path := os.Getenv("HOMEHUB_LANE_TEST_EXEC"); path != "" {
		os.Args = []string{"homehub", nativeLaneCommand, path}
		main()
	}
}

func TestNativeLaneCLIWireFlow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix permissions and SIGTERM")
	}
	qPEM := laneFixturePEM(t, "q.fixture.test")
	qpair, e := tls.X509KeyPair(qPEM.cert, qPEM.key)
	if e != nil {
		t.Fatal(e)
	}
	var qRead, qLogout atomic.Int32
	var block atomic.Bool
	entered := make(chan struct{})
	var once sync.Once
	q := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.ServerName != "q.fixture.test" || !strings.HasPrefix(r.Host, "q.fixture.test:") ||
			r.Header.Get("Origin") != "https://"+r.Host || r.Header.Get("X-Do-Not-Forward") != "" {
			t.Error("device TLS or headers not isolated")
			w.WriteHeader(400)
			return
		}
		if r.Method == "POST" && r.URL.RequestURI() == qbitROLogin {
			if r.FormValue("username") != "sample-q" || r.FormValue("password") != "only-a-test-credential" || len(r.Cookies()) != 0 {
				w.WriteHeader(401)
				return
			}
			qbitROTestLogin(w)
			return
		}
		c, e := r.Cookie("SID")
		if e != nil || c.Value != "only-a-fixture" || len(r.Cookies()) != 1 {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET " + qbitROTasks:
			qRead.Add(1)
			if block.Load() {
				once.Do(func() { close(entered) })
				<-r.Context().Done()
				return
			}
			qbitROTestJSON(w, qbitROFixtureRows)
		case "GET " + qbitRORates:
			qbitROTestJSON(w, qbitROFixtureRates)
		case "POST " + qbitROLogout:
			qLogout.Add(1)
			w.WriteHeader(204)
		default:
			t.Error("unexpected upstream operation")
			w.WriteHeader(404)
		}
	}))
	q.TLS = &tls.Config{Certificates: []tls.Certificate{qpair}}
	q.Config.ErrorLog = log.New(io.Discard, "", 0)
	q.StartTLS()
	t.Cleanup(q.Close)
	j := jfFake(t)
	j.ready.Store(true)
	held, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	front := held.Addr().String()
	held.Close()

	d := laneTestDirectory(t, front, qPEM.ca)
	laneTestWrite(t, d, "native-lane.json", []byte(fmt.Sprintf(`{"listen":%q,"qbittorrent":{"address":%q,"tls_name":"q.fixture.test"},"jellyfin":{"address":%q}}`, front, q.Listener.Addr().String(), j.s.Listener.Addr().String())), 0600)
	jCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: j.s.Certificate().Raw})
	laneTestWrite(t, d, "jellyfin-ca.pem", jCA, 0644)
	// The Jellyfin trust chain must not be accepted by the qBit client.
	laneTestWrite(t, d, "qbittorrent-ca.pem", jCA, 0644)
	wrong, e := loadNativeLane(d)
	if e != nil {
		t.Fatal(e)
	}
	if s, e := wrong.portal.q.Login(t.Context(), "sample-q", "only-a-test-credential"); s != nil || e != errQBitRODial {
		t.Fatal("accepted the other device CA")
	}
	wrong.portal.close()
	laneTestWrite(t, d, "qbittorrent-ca.pem", qPEM.ca, 0644)
	laneTestWrite(t, d, "native-lane.totp", []byte(testLaneTOTP), 0600)

	legacyDir := filepath.Join(t.TempDir(), "do-not-touch")
	cmd := exec.Command(os.Args[0], "-test.run=^TestNativeLaneCLISubprocess$")
	cmd.Env = append(os.Environ(), "HOMEHUB_LANE_TEST_EXEC="+d, "HOMEHUB_DATA="+legacyDir, "HOMEHUB_PASSWORD=unused-legacy-password",
		"HOMEHUB_TOTP_SECRET=not-a-valid-secret", "HOMEHUB_INSECURE_HTTP=1")
	var processLog bytes.Buffer
	cmd.Stdout = &processLog
	cmd.Stderr = &processLog
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	finished := make(chan struct{})
	var exitErr error
	go func() { exitErr = cmd.Wait(); close(finished) }()
	t.Cleanup(func() {
		select {
		case <-finished:
		default:
			_ = cmd.Process.Kill()
			<-finished
		}
	})
	origin := "http://" + front
	client := &http.Client{Transport: &http.Transport{Proxy: nil},
		Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	request := func(c *http.Cookie, method, path string, v url.Values, change func(*http.Request)) (*http.Response, error) {
		r, e := http.NewRequest(method, origin+path, strings.NewReader(v.Encode()))
		if e != nil {
			return nil, e
		}
		if c != nil {
			r.AddCookie(c)
		}
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Origin", origin)
		}
		if change != nil {
			change(r)
		}
		return client.Do(r)
	}
	hit := func(c *http.Cookie, method, path string, v url.Values, change func(*http.Request), status int) nativeLaneReply {
		t.Helper()
		r, e := request(c, method, path, v, change)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, e := io.ReadAll(io.LimitReader(r.Body, 1<<18))
		if e != nil || r.StatusCode != status {
			t.Fatalf("got %d; expected %d", r.StatusCode, status)
		}
		if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("missing portal protections")
		}
		return nativeLaneReply{string(b), r.Cookies()}
	}
	until := time.Now().Add(5 * time.Second)
	for {
		resp, e := request(nil, "GET", "/", nil, nil)
		if e == nil {
			resp.Body.Close()
			if resp.StatusCode != 303 || resp.Header.Get("Location") != "/login" {
				t.Fatal("anonymous access not redirected")
			}
			break
		}
		select {
		case <-finished:
			t.Fatalf("lane stopped before listen: %v", exitErr)
		default:
		}
		if time.Now().After(until) {
			t.Fatal("lane not ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	hit(nil, "POST", "/login", url.Values{"password": {testLanePassword}}, nil, 401)
	hit(nil, "POST", "/login", url.Values{"password": {"unused-legacy-password"}}, nil, 401)
	tSeed, e := parseTOTPSecret(testLaneTOTP)
	if e != nil {
		t.Fatal(e)
	}
	login := hit(nil, "POST", "/login", url.Values{"password": {testLanePassword}, "otp": {totpCode(tSeed, time.Now().Unix()/30)}}, nil, 303)
	if len(login.cookies) != 1 || !strings.HasPrefix(login.cookies[0].Name, "homehub_lane_") || login.cookies[0].Secure || !login.cookies[0].HttpOnly ||
		login.cookies[0].Path != "/" || login.cookies[0].Domain != "" || login.cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("invalid isolated HTTP session cookie")
	}
	c := login.cookies[0]
	home := hit(c, "GET", "/", nil, nil, 200)
	if strings.Contains(home.body, "本机模拟体验") || strings.Contains(home.body, "demo-only") {
		t.Fatal("synthetic UI leaked into runtime")
	}
	for _, p := range []string{"/p/qbit/", "/api/config", "/api/v1/native/jellyfin/pair", "/logout"} {
		hit(c, "GET", p, nil, nil, 404)
	}
	nav := extractPortalForm(t, home.body, "q.open")
	hit(c, "POST", "/", nav, func(r *http.Request) { r.Header.Set("Origin", "https://"+front) }, 403)
	hit(c, "POST", "/", nav, func(r *http.Request) { r.Header.Set("Forwarded", "proto=https") }, 403)
	hit(c, "POST", "/", nav, func(r *http.Request) { r.Host = "wrong.invalid" }, 403)
	broken := extractPortalForm(t, home.body, "q.open")
	broken.Set("csrf", "not-a-valid-token")
	hit(c, "POST", "/", broken, nil, 403)
	form := func(page, op string, edit func(url.Values), status int) string {
		t.Helper()
		v := extractPortalForm(t, page, op)
		if edit != nil {
			edit(v)
		}
		res := hit(c, "POST", "/", v, func(r *http.Request) { r.Header.Set("X-Do-Not-Forward", "never-copy") }, status)
		if len(res.cookies) != 0 {
			t.Fatal("device session cookie exposed to browser")
		}
		return res.body
	}
	page := form(home.body, "q.open", nil, 200)
	page = form(page, "q.login", func(v url.Values) { v.Set("user", "sample-q"); v.Set("password", "only-a-test-credential") }, 200)
	page = form(page, "q.read", nil, 200)
	if !strings.Contains(page, "测试 &lt;sample&gt;") || !strings.Contains(page, "下载 42 B/s") || qRead.Load() != 1 {
		t.Fatal("typed qBit snapshot not shown")
	}
	qRefresh := extractPortalForm(t, page, "q.read")
	page = form(page, "j.open", nil, 200)
	page = form(page, "j.pair", nil, 200)
	if !strings.Contains(page, "912345") {
		t.Fatal("missing Jellyfin approval code")
	}
	time.Sleep(nativeJFPollDelay + 20*time.Millisecond)
	page = form(page, "j.poll", nil, 200)
	if !strings.Contains(page, "已连接 Jellyfin") {
		t.Fatal("Jellyfin not paired")
	}
	page = form(page, "j.libraries", nil, 200)
	page = form(page, "j.titles", nil, 200)
	if !strings.Contains(page, "Movie") {
		t.Fatal("typed media titles not shown")
	}
	block.Store(true)
	replied := make(chan struct{})
	go func() {
		defer close(replied)
		r, e := request(c, "POST", "/", qRefresh, nil)
		if e == nil {
			r.Body.Close()
			if r.StatusCode != 401 {
				t.Errorf("in-flight work survived shutdown: %d", r.StatusCode)
			}
		}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("did not reach delayed device operation")
	}
	if e = cmd.Process.Signal(syscall.SIGTERM); e != nil {
		t.Fatal(e)
	}
	select {
	case <-finished:
		if exitErr != nil {
			t.Fatal("graceful termination did not succeed", exitErr)
		}
	case <-time.After(14 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	<-replied
	if qLogout.Load() != 1 || j.count("/Sessions/Logout") != 1 {
		t.Fatal("device sessions were not revoked during shutdown")
	}
	if _, e = os.Stat(legacyDir); !os.IsNotExist(e) {
		t.Fatal("native startup touched legacy data")
	}
	for _, name := range []string{"session-state.json", "services.json", "diagnostics.jsonl", "password.json"} {
		if _, e = os.Stat(filepath.Join(d, name)); !os.IsNotExist(e) {
			t.Fatal("unexpected persistent state")
		}
	}
	for _, private := range []string{c.Value, testLanePassword, testLaneTOTP, jfSecret, jfAccess, "only-a-test-credential", "only-a-fixture"} {
		if strings.Contains(processLog.String(), private) || strings.Contains(page, private) {
			t.Fatal("private material in response or service log")
		}
	}
}

type nativeLaneReply struct {
	body    string
	cookies []*http.Cookie
}

// A small form driver follows controls that actually exist in the HTML. It uses
// the normal HTTP wire path, not an injected JS fake or a server-side browser.
func extractPortalForm(t *testing.T, body, op string) url.Values {
	t.Helper()
	root, e := html.Parse(strings.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	attr := func(n *html.Node, k string) string {
		for _, a := range n.Attr {
			if a.Key == k {
				return a.Val
			}
		}
		return ""
	}
	var out url.Values
	var visit func(*html.Node, url.Values)
	visit = func(n *html.Node, f url.Values) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "iframe", "object", "embed", "base":
				t.Fatal("unexpected active or nested HTML")
			case "form":
				if attr(n, "action") != "/" || strings.ToLower(attr(n, "method")) != "post" {
					t.Fatal("non-root form")
				}
				f = make(url.Values)
			case "input":
				if f != nil {
					f.Add(attr(n, "name"), attr(n, "value"))
				}
			case "button":
				if f != nil && attr(n, "name") == "op" && attr(n, "value") == op && out == nil {
					out = f
					out.Set("op", op)
				}
			}
		}
		for v := n.FirstChild; v != nil; v = v.NextSibling {
			visit(v, f)
		}
	}
	visit(root, nil)
	if len(out.Get("csrf")) < 32 {
		t.Fatalf("missing control or CSRF for %q", op)
	}
	return out
}

func TestNativeLanePrivatePeers(t *testing.T) {
	p := nativePortal{front: netip.MustParseAddrPort("192.168.2.3:18443")}
	lan := netip.MustParseAddrPort("192.168.2.10:51234")
	if !p.acceptPeer(lan) || p.acceptPeer(netip.MustParseAddrPort("203.0.113.1:51234")) {
		t.Fatal("unexpected LAN policy")
	}
	p.front = netip.MustParseAddrPort("127.0.0.1:18443")
	if p.acceptPeer(lan) {
		t.Fatal("loopback accepted LAN peer")
	}
}

func TestNativeLaneHTTPLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix permissions")
	}
	const front = "192.168.2.3:18443"
	d := laneTestDirectory(t, front, nil)
	laneTestWrite(t, d, "native-lane.json", []byte(`{"listen":"192.168.2.3:18443","qbittorrent":{"existing_http_address":"192.168.2.5:8095"}}`), 0600)
	l, e := loadNativeLane(d)
	if e != nil {
		t.Fatal(e)
	}
	defer l.portal.close()
	var cookie *http.Cookie
	request := func(method, path, origin string, form url.Values, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Host = front
		r.RemoteAddr = "192.168.2.10:51000"
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(l.front)))
		if origin != "" {
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		l.portal.ServeHTTP(w, r)
		if w.Code != status || strings.HasPrefix(w.Header().Get("Location"), "https:") {
			t.Fatalf("%s %s: %d redirect %q", method, path, w.Code, w.Header().Get("Location"))
		}
		return w
	}
	const origin = "http://" + front
	request("GET", "/", "", nil, 303)
	form := url.Values{"password": {testLanePassword}}
	request("POST", "/login", "https://"+front, form, 403)
	login := request("POST", "/login", origin, form, 303)
	cs := login.Result().Cookies()
	if len(cs) != 1 || cs[0].Secure || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteStrictMode || !strings.HasPrefix(cs[0].Name, "homehub_lane_") {
		t.Fatal("invalid HTTP cookie")
	}
	cookie = cs[0]
	home := request("GET", "/", "", nil, 200)
	logout := extractPortalForm(t, home.Body.String(), "hub.logout")
	request("POST", "/", origin, logout, 303)
	request("GET", "/", "", nil, 303)
}

func TestNativeLaneDeviceTLSOption(t *testing.T) {
	for _, fields := range []string{
		`"address":"192.168.2.5:443","insecure_skip_verify":"true"`,
		`"address":"192.168.2.5:443","insecure_skip_verify":null`,
		`"address":"192.168.2.5:443","insecure_skip_verify":true,"insecure_skip_verify":false`,
		`"existing_http_address":"192.168.2.5:8095","insecure_skip_verify":true`,
	} {
		if _, e := decodeNativeLane(strings.NewReader(`{"listen":"127.0.0.1:18443","jellyfin":{` + fields + `}}`)); e == nil {
			t.Fatalf("accepted %s", fields)
		}
	}
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	front := netip.MustParseAddrPort("127.0.0.1:18443")
	for _, address := range []string{"127.0.0.1:443", "203.0.113.9:443", "[::1]:443"} {
		if _, e := (&nativeLaneTarget{address: address, skipVerify: true}).backend(root, front, "ca.pem"); e == nil {
			t.Fatal(address)
		}
	}
	cfg, e := decodeNativeLane(strings.NewReader(`{"listen":"127.0.0.1:18443","qbittorrent":{"address":"192.168.2.5:8443","insecure_skip_verify":true},"jellyfin":{"address":"192.168.2.5:8920","insecure_skip_verify":false}}`))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = cfg.j.backend(root, front, "missing.pem"); e == nil {
		t.Fatal("missing CA accepted")
	}
	b, e := cfg.q.backend(root, front, "missing.pem")
	if e != nil {
		t.Fatal(e)
	}
	q, e := b.qbit()
	if e != nil {
		t.Fatal(e)
	}
	j, e := b.jellyfin()
	if e != nil {
		t.Fatal(e)
	}
	fixture := laneFixturePEM(t, "other.fixture.test")
	pair, e := tls.X509KeyPair(fixture.cert, fixture.key)
	if e != nil {
		t.Fatal(e)
	}
	strict, e := (nativeLaneBackend{addr: b.addr, name: b.name, roots: x509.NewCertPool()}).jellyfin()
	if e != nil {
		t.Fatal(e)
	}
	for _, c := range []*http.Client{q.http, j.client, strict.client} {
		a, z := net.Pipe()
		deadline := time.Now().Add(3 * time.Second)
		a.SetDeadline(deadline)
		z.SetDeadline(deadline)
		done := make(chan error, 1)
		go func() {
			defer z.Close()
			done <- tls.Server(z, &tls.Config{MaxVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}).Handshake()
		}()
		err := tls.Client(a, c.Transport.(*http.Transport).TLSClientConfig.Clone()).Handshake()
		a.Close()
		serverErr := <-done
		if c == strict.client {
			var verify *tls.CertificateVerificationError
			if !errors.As(err, &verify) || laneUnverified(c) {
				t.Fatalf("expected verification failure, got %v", err)
			}
		} else if err != nil || serverErr != nil || !laneUnverified(c) {
			t.Fatalf("TLS exception failed: %v %v", err, serverErr)
		}
	}
}
