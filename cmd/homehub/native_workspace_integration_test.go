package main

// Independent integration coverage: real TLS, durable app sessions, the
// production App handler, and two real inherited-FD workers. No device outside
// loopback or credentials outside this process's fixtures are used.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--isolated-worker" {
		if err := isolatedWorkerMain(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "isolated test child failed")
			os.Exit(2)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestNativeWorkspaceIntegrationKeepsOriginalApp(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	put := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const pass = "synthetic HomeHub fixture password"
	const qpass = "synthetic upstream fixture password"
	const qcookie = "qbt-fixture-session-private"
	const qraw = "qbt-fixture-tracker-not-for-browser"
	const jsecret = "jf-fixture-pair-secret-not-for-browser"
	var qCalls, jCalls atomic.Int64
	q := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qCalls.Add(1)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Origin") != "https://"+r.Host || r.Host == "" {
			t.Error("unexpected qBit peer metadata")
			w.WriteHeader(403)
			return
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /api/v2/auth/login":
			if r.FormValue("username") != "fixture-user" || r.FormValue("password") != qpass || r.Header.Get("Cookie") != "" {
				t.Error("wrong qBit login scope")
				w.WriteHeader(403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: qcookie, Path: "/", Secure: true, HttpOnly: true})
			fmt.Fprint(w, "Ok.")
		case "GET /api/v2/torrents/info?limit=50":
			w.Header().Set("Content-Type", "application/json")
			c, e := r.Cookie("SID")
			if e != nil || c.Value != qcookie || len(r.Cookies()) != 1 {
				t.Error("wrong qBit read session")
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "fixture-download <sample>", "state": "downloading", "progress": .5, "dlspeed": 12, "upspeed": 3, "tracker": qraw}})
		case "GET /api/v2/transfer/info":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]int{"dl_info_speed": 42, "up_info_speed": 7})
		case "POST /api/v2/auth/logout":
			w.WriteHeader(204)
		default:
			t.Error("unapproved qBit fixture path")
			http.NotFound(w, r)
		}
	}))
	defer q.Close()
	j := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jCalls.Add(1)
		if r.Method != "POST" || r.URL.RequestURI() != "/QuickConnect/Initiate" || !strings.HasPrefix(r.Header.Get("Authorization"), "MediaBrowser ") || r.Header.Get("Cookie") != "" {
			t.Error("unexpected Jellyfin fixture request")
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"Code": "125539", "Secret": jsecret})
	}))
	defer j.Close()
	put("qbittorrent-ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: q.Certificate().Raw}))
	put("jellyfin-ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: j.Certificate().Raw}))
	if err := os.Mkdir(filepath.Join(dir, "update"), 0700); err != nil {
		t.Fatal(err)
	}
	put("update/session-capable", []byte("1\n"))
	t.Setenv("HOMEHUB_PERSIST_SESSIONS", "1")
	// Deliberately inject only loopback fixtures in-memory. The ordinary
	// services.json validator still rejects loopback when exposed to users.
	services := []Service{
		{ID: "ikuai", Name: "Fixture iKuai", URL: "https://192.168.253.1", Mode: "direct", Group: "Routers"},
		{ID: "openwrt", Name: "Fixture OpenWrt", URL: "http://192.168.253.2", Mode: "direct", Group: "Routers"},
		{ID: "nas", Name: "Fixture NAS", URL: "http://192.168.253.3", Mode: adaptiveMode, TopNav: "on"},
		{ID: "qbittorrent", Name: "Fixture qBittorrent", URL: q.URL, Mode: adaptiveMode, TopNav: "on"},
		{ID: "jellyfin", Name: "Fixture Jellyfin", URL: j.URL, Mode: "direct"},
		{ID: "peerbanhelper", Name: "Fixture PeerBanHelper", URL: "http://192.168.253.3:9898/dashboard", Mode: "direct"},
		{ID: "dpanel", Name: "Fixture DPanel", URL: "http://192.168.253.3:8807", Mode: "direct"},
	}
	durableBytes, e := json.Marshal(services)
	if e != nil {
		t.Fatal(e)
	}
	put("services.json", durableBytes)
	put("runtime.json", []byte("{\"monitor_enabled\":false,\"monitor_seconds\":171,\"verbose_proxy\":true}\n"))
	ca := nativeFixture(t, dir)
	c, tc, e := loadNativeHTTPS(dir, time.Now())
	if e != nil || c == nil {
		t.Fatal("test TLS config", e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("test TLS CA")
	}
	type node struct {
		a  *App
		w  *nativeWorkspace
		s  *httptest.Server
		cl *http.Client
	}
	start := func(disabled bool) node {
		t.Helper()
		a := &App{file: filepath.Join(dir, "services.json"), disableSharedProxy: disabled, key: []byte("will be replaced by durable state"), secure: true, password: sha256.Sum256([]byte(pass)), origin: c.Origin}
		raw, e := os.ReadFile(a.file)
		if e != nil || json.Unmarshal(raw, &a.services) != nil {
			t.Fatal("test services loading", e)
		}
		if e = a.initSessionState(); e != nil || !a.durableSessions {
			t.Fatal("test durable session state", e)
		}
		if e = a.loadRuntime(); e != nil {
			t.Fatal("test settings loading", e)
		}
		w, e := a.loadNativeWorkspace(*c)
		if e != nil {
			t.Fatal("test native workspace did not initialize", e)
		}
		handler := a.nativeHandler(*c)
		if w != nil {
			handler = w.handler(*c)
		}
		sv := httptest.NewUnstartedServer(handler)
		sv.TLS = tc.Clone()
		sv.StartTLS()
		tr := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != strings.TrimPrefix(c.Origin, "https://") {
				return nil, fmt.Errorf("off-fixture target")
			}
			var d net.Dialer
			return d.DialContext(ctx, network, sv.Listener.Addr().String())
		}}
		cl := &http.Client{Transport: tr, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		stop := func() {
			sv.Close()
			tr.CloseIdleConnections()
			if w != nil {
				w.close()
			}
		}
		t.Cleanup(stop)
		return node{a, w, sv, cl}
	}
	type response struct {
		status  int
		headers http.Header
		body    []byte
		cookies []*http.Cookie
	}
	req := func(n node, method, where string, fields url.Values, ck *http.Cookie, origin string) response {
		t.Helper()
		var body io.Reader
		if fields != nil {
			body = strings.NewReader(fields.Encode())
		}
		r, e := http.NewRequest(method, c.Origin+where, body)
		if e != nil {
			t.Fatal(e)
		}
		if ck != nil {
			r.AddCookie(ck)
		}
		if fields != nil {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		reply, e := n.cl.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer reply.Body.Close()
		raw, e := io.ReadAll(io.LimitReader(reply.Body, 1<<20))
		if e != nil {
			t.Fatal(e)
		}
		if reply.TLS == nil || len(reply.TLS.VerifiedChains) != 1 {
			t.Fatal("expected verified fixture TLS")
		}
		for _, v := range []string{pass, qpass, qcookie, qraw, jsecret} {
			if bytes.Contains(raw, []byte(v)) {
				t.Fatal("private fixture data returned to browser")
			}
		}
		return response{reply.StatusCode, reply.Header, raw, reply.Cookies()}
	}
	want := func(r response, s int) {
		t.Helper()
		if r.status != s {
			t.Fatalf("HTTP status %d want %d: %s", r.status, s, r.body)
		}
	}
	first := start(false)
	want(req(first, "GET", "/", nil, nil, ""), 200)
	anon := req(first, "GET", "/hub", nil, nil, "")
	want(anon, 303)
	if anon.headers.Get("Location") != "/login" {
		t.Fatal("login location changed")
	}
	want(req(first, "GET", "/login", nil, nil, ""), 200)
	login := req(first, "POST", "/login", url.Values{"password": {pass}}, nil, c.Origin)
	want(login, 303)
	if login.headers.Get("Location") != "/" || len(login.cookies) != 1 {
		t.Fatal("existing login didn't return to root")
	}
	cookie := login.cookies[0]
	if cookie.Name != nativeSessionCookie || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatal("wrong cookie boundary")
	}
	type config struct {
		Services []Service
		Mode     bool              `json:"native_workspace_isolated"`
		Reg      map[string]string `json:"native_workspace"`
	}
	checkConfig := func(n node, mode bool) {
		t.Helper()
		r := req(n, "GET", "/api/config", nil, cookie, "")
		want(r, 200)
		var got config
		if e := json.Unmarshal(r.body, &got); e != nil || !reflect.DeepEqual(got.Services, services) || mode != got.Mode {
			t.Fatalf("service list or gate changed (n=%d mode=%v): %v", len(got.Services), got.Mode, e)
		}
		if mode {
			if !reflect.DeepEqual(got.Reg, map[string]string{"qbittorrent": "q", "jellyfin": "j"}) {
				t.Fatal("unexpected worker advertisement")
			}
		} else if got.Reg != nil {
			t.Fatal("disabled workspace advertised")
		}
	}
	checkConfig(first, false)
	rootBefore := req(first, "GET", "/hub", nil, cookie, "")
	want(rootBefore, 200)
	if !bytes.Contains(rootBefore.body, []byte("<nav id=\"tabs\"")) || !bytes.Contains(rootBefore.body, []byte("<title>我的书签</title>")) {
		t.Fatal("original shell unavailable")
	}
	runtimeBefore := req(first, "GET", "/api/runtime", nil, cookie, "")
	want(runtimeBefore, 200)
	if !bytes.Contains(runtimeBefore.body, []byte("\"monitor_seconds\":171")) {
		t.Fatal("non-default runtime fixture missing")
	}
	first.s.Close()

	// Same production data and original signed cookie, with only the optional
	// local binding changed. New child boot state must not replace app auth.
	activation := map[string]any{"origin": c.Origin,
		"qbittorrent": map[string]string{"id": "qbittorrent", "url": q.URL},
		"jellyfin":    map[string]string{"id": "jellyfin", "url": j.URL}}
	ab, _ := json.Marshal(activation)
	put(nativeWorkspaceConfig, ab)
	notEnabled := start(false)
	if notEnabled.w != nil {
		t.Fatal("unsafe coexistence with raw same-origin apps")
	}
	checkConfig(notEnabled, false)
	notEnabled.s.Close()
	second := start(true)
	if second.w == nil {
		t.Fatal("opt-in not activated")
	}
	if p, q := second.w.portal.workers["q"], second.w.portal.workers["j"]; p == nil || q == nil || p.cmd.Process.Pid == q.cmd.Process.Pid || p.cmd.Process.Pid == os.Getpid() || q.cmd.Process.Pid == os.Getpid() {
		t.Fatal("not two distinct native processes")
	}
	checkConfig(second, true)
	root := req(second, "GET", "/hub", nil, cookie, "")
	want(root, 200)
	if !bytes.Contains(root.body, []byte(`<nav id="tabs"`)) || bytes.Contains(rootBefore.body, []byte(`id="nativeWorkspace"`)) || !bytes.Contains(root.body, []byte(`id="nativeWorkspace"`)) || !strings.Contains(root.headers.Get("Content-Security-Policy"), "frame-src 'none'") {
		t.Fatal("root shell or isolation gate changed")
	}
	runtimeNow := req(second, "GET", "/api/runtime", nil, cookie, "")
	want(runtimeNow, 200)
	if !bytes.Equal(runtimeBefore.body, runtimeNow.body) {
		t.Fatal("existing runtime settings changed")
	}
	health := req(second, "GET", "/healthz", nil, nil, "")
	want(health, 200)
	if string(health.body) != "ok\n" {
		t.Fatal("health changed")
	}
	for _, path := range []string{"/p/nas/", "/.homehub/device-view/nas", pbhManifestBootstrap, "/webman/modules/FileBrowser/images/1x/files_ext/folder.png"} {
		noVendor := req(second, "GET", path, nil, cookie, "")
		want(noVendor, 404)
		if noVendor.headers.Get("Location") != "" {
			t.Fatal("legacy alias redirected while workspace enabled")
		}
	}
	workspace := nativeWorkspacePath
	want(req(second, "GET", workspace+"?device=qbittorrent", nil, nil, ""), 401)
	fake := *cookie
	fake.Value += "x"
	want(req(second, "GET", workspace+"?device=qbittorrent", nil, &fake, ""), 401)
	want(req(second, "GET", workspace+"?device=nas", nil, cookie, ""), 404)
	want(req(second, "GET", workspace+"?device=qbittorrent&device=jellyfin", nil, cookie, ""), 400)
	decode := func(r response) (p nativePortalView) {
		t.Helper()
		want(r, 200)
		if !strings.HasPrefix(r.headers.Get("Content-Type"), "application/json") || r.headers.Get("Location") != "" || len(r.cookies) != 0 {
			t.Fatal("not a typed, non-navigating device response")
		}
		if e := json.Unmarshal(r.body, &p); e != nil {
			t.Fatal("decoding typed view", e)
		}
		return
	}
	get := func(id string) nativePortalView {
		return decode(req(second, "GET", workspace+"?device="+id, nil, cookie, ""))
	}
	qp, jp := get("qbittorrent"), get("jellyfin")
	if qp.Device != "qbittorrent" || qp.Tab != "q" || jp.Device != "jellyfin" || jp.Tab != "j" || qp.CSRF == "" || jp.CSRF == "" || qp.CSRF == jp.CSRF {
		t.Fatal("bad device binding")
	}
	plain := httptest.NewRecorder()
	one := httptest.NewRequest("GET", "http://127.0.0.1:8080"+workspace+"?device=qbittorrent", nil)
	one.Header.Set("X-Forwarded-Proto", "https")
	one.AddCookie(cookie)
	second.a.ServeHTTP(plain, one)
	if plain.Code == 200 {
		t.Fatal("actual TLS-only context bypassed")
	}
	perform := func(id, op, token string, extras url.Values, origin string) response {
		f := url.Values{"device": {id}, "op": {op}, "csrf": {token}}
		for k, vs := range extras {
			f[k] = vs
		}
		return req(second, "POST", workspace, f, cookie, origin)
	}
	want(perform("qbittorrent", "q.open", jp.CSRF, nil, c.Origin), 403)
	want(perform("qbittorrent", "j.pair", qp.CSRF, nil, c.Origin), 400)
	want(perform("jellyfin", "j.pair", jp.CSRF, nil, "https://other.example.test"), 403)
	if qCalls.Load() != 0 || jCalls.Load() != 0 {
		t.Fatal("denied requests reached a fixture")
	}
	decode(perform("qbittorrent", "q.login", qp.CSRF, url.Values{"user": {"fixture-user"}, "password": {qpass}}, c.Origin))
	snapshot := decode(perform("qbittorrent", "q.read", qp.CSRF, nil, c.Origin)).Snapshot
	if snapshot == nil || len(snapshot.Tasks) != 1 || snapshot.Tasks[0].Name != "fixture-download <sample>" || snapshot.Rates.DownloadBPS != 42 {
		t.Fatal("missing typed qBit snapshot")
	}
	pair := decode(perform("jellyfin", "j.pair", jp.CSRF, nil, c.Origin)).Pair
	if pair == nil || pair.Code != "125539" || jCalls.Load() != 1 {
		t.Fatal("missing typed Jellyfin pairing")
	}
	second.s.Close()
	second.w.close()
	// Disabling the feature / stopping its workers must not silently log out
	// the production App or change any of its services configuration.
	third := start(false)
	checkConfig(third, false)
	want(req(third, "GET", "/", nil, cookie, ""), 200)
	cfgNow, e := os.ReadFile(filepath.Join(dir, "services.json"))
	if e != nil || !bytes.Equal(cfgNow, durableBytes) {
		t.Fatal("service file modified during opt-in/restart")
	}
}
