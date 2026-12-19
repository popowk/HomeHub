package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Paths captured in the installed app assets or the existing reviewed fixtures.
// A successful fixture response does not claim a real account/action passed.
const (
	matrixQbitProps   = "/views/properties.html"
	matrixQbitToolbar = "/views/propertiesToolbar.html"
	matrixQbitFiles   = "/scripts/prop-files.js"
	matrixQbitGeneral = "/scripts/prop-general.js"
	matrixQbitSync    = "/api/v2/sync/maindata"
	matrixQbitVersion = "v=zhbjpz"
	matrixIconVersion = "v=7.2.2-72806"
	matrixMissingBody = "fixture upstream 404 matrix-private-body"
)

// Invented addresses exercise the RFC1918 ingress/profile rules without
// copying any deployment configuration. The DialContext below accepts only
// these fixture authorities and reroutes every admitted socket to loopback.
const (
	matrixLANPrefix        = "10.231.149"
	matrixLANSubnet        = matrixLANPrefix + ".0/24"
	matrixLANOrigin        = "http://" + matrixLANPrefix + ".10:8098"
	matrixPeerSocket       = matrixLANPrefix + ".11:42000"
	matrixOpenWrtAuthority = matrixLANPrefix + ".20"
	matrixDSMAuthority     = matrixLANPrefix + ".30:5000"
	matrixQbitAuthority    = matrixLANPrefix + ".30:8095"
)

type matrixRouteKey struct{ device, path, query string }
type matrixAction struct {
	name              string
	key               matrixRouteKey
	kind, body, class string
	isIcon, relative  bool
	check             string
}

func matrixActions() []matrixAction {
	var rows []matrixAction
	for _, p := range []struct{ name, path, root string }{
		{"Quickstart navigate", luciQuickstartRoot, luciQuickstartRoot},
		{"network guide navigate", luciNetworkGuideRoot + "/", luciNetworkGuideRoot},
	} {
		rows = append(rows, matrixAction{
			name: p.name, key: matrixRouteKey{"openwrt", p.path, ""},
			kind: "text/html", body: strings.Replace(quickstartFixtureHTML, luciQuickstartRoot, p.root, 1),
			class: "device_wizard", check: `var vue_prefix="/p/openwrt` + p.root + `";`,
		})
	}
	for _, p := range []struct{ name, target string }{
		{"aliyun", "https://www.aliyun.com/favicon.ico"},
		{"github", "https://github.com/favicon.ico"},
		{"google", "https://www.google.com/generate_204"},
		{"youtube", "https://www.youtube.com/generate_204"},
	} {
		query := url.Values{"type": {p.name}, "url": {p.target}}.Encode()
		rows = append(rows, matrixAction{
			name: "PassWall tile " + p.name, key: matrixRouteKey{"openwrt", luciPassWallConnectPath, query},
			kind: "application/json", body: `{"ping_type":"curl","use_time":"21.5"}`,
			class: "device_latency", check: `"use_time":"21.5"`,
		})
	}
	rows = append(rows, matrixAction{
		name: "PassWall configured node URL test", key: matrixRouteKey{"openwrt", luciPassWallURLTestPath, "id=fixture_node"},
		kind: "application/json", body: `{"use_time":"42.0"}`, class: "device_latency", check: `"use_time":"42.0"`,
	})
	for _, p := range []struct{ name, path string }{
		{"File Station icon 1x", knownFileIcon}, {"File Station icon 2x", dsmRetinaFileIconRoot + "folder.png"},
	} {
		rows = append(rows, matrixAction{name: p.name, key: matrixRouteKey{"nas", p.path, matrixIconVersion},
			kind: "image/png", class: "device_file_icon", isIcon: true})
	}
	for _, p := range []struct{ name, path, mime, body string }{
		{"qBit Properties pane", matrixQbitProps, "text/html", `<div id="properties-fixture"></div>`},
		{"qBit Properties toolbar", matrixQbitToolbar, "text/html", `<div id="properties-tabs-fixture"></div>`},
		{"qBit General tab asset", matrixQbitGeneral, "application/javascript", "window.fixtureGeneral=true;"},
		{"qBit Content tab asset", matrixQbitFiles, "application/javascript", "window.fixtureFiles=true;"},
		{"qBit Trackers tab asset", "/scripts/prop-trackers.js", "application/javascript", "window.fixtureTrackers=true;"},
		{"qBit Peers tab asset", "/scripts/prop-peers.js", "application/javascript", "window.fixturePeers=true;"},
		{"qBit Web Seeds tab asset", "/scripts/prop-webseeds.js", "application/javascript", "window.fixtureWebSeeds=true;"},
	} {
		rows = append(rows, matrixAction{name: p.name, key: matrixRouteKey{"qbit", p.path, matrixQbitVersion},
			kind: p.mime, body: p.body, class: "device_torrent_properties", relative: true, check: p.body})
	}
	return append(rows, matrixAction{
		name: "qBit read-only list refresh after load", key: matrixRouteKey{"qbit", matrixQbitSync, "rid=1"},
		kind: "application/json", body: `{"rid":2,"full_update":false,"torrents":{}}`, class: "device_torrent_sync",
		relative: true, check: `"rid":2`,
	})
}

func TestAuthenticatedProxyActionMatrix(t *testing.T) {
	for _, plainLAN := range []bool{true, false} {
		name := "https-origin"
		if plainLAN {
			name = "lan-http-8098"
		}
		t.Run(name, func(t *testing.T) { runAuthenticatedProxyActionMatrix(t, plainLAN) })
	}
}

func runAuthenticatedProxyActionMatrix(t *testing.T, plainLAN bool) {
	t.Helper()
	origin := "https://action-matrix.test"
	if plainLAN {
		origin = matrixLANOrigin
	}
	a := &App{
		origin: origin, secure: !plainLAN, key: []byte("action-matrix-fixture"),
		file:             filepath.Join(t.TempDir(), "services.json"),
		inlineWorkspace:  true,
		deviceWorkspaces: map[string]bool{"openwrt": true, "nas": true, "qbit": true},
		services: []Service{
			{ID: "openwrt", Name: "OpenWrt fixture", URL: "http://" + matrixOpenWrtAuthority + "/", Mode: "auto", TopNav: "on"},
			{ID: "nas", Name: "DSM fixture", URL: "http://" + matrixDSMAuthority + "/", Mode: "adapt", TopNav: "on"},
			{ID: "qbit", Name: "qBit fixture", URL: "http://" + matrixQbitAuthority + "/", Mode: "auto", TopNav: "on"},
		},
	}
	if err := validate(a.services); err != nil {
		t.Fatal(err)
	}
	if plainLAN {
		if err := a.setAppLAN(lanHTTPSettings{Origin: origin, Subnet: matrixLANSubnet}, false); err != nil {
			t.Fatal(err)
		}
	}
	originURL, _ := url.Parse(origin)
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("matrix-test", until)
	part := until.Format(time.RFC3339) + ".matrix-test"
	hubCookie := &http.Cookie{Name: cookieName, Value: part + "." + a.sign(part), Path: "/", Secure: !plainLAN, HttpOnly: true}
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(originURL, []*http.Cookie{hubCookie})
	rows := matrixActions()
	responses := map[matrixRouteKey]matrixAction{}
	for _, act := range rows {
		responses[act.key] = act
	}
	var hit atomic.Int32
	var missing atomic.Bool
	const sessionName = "fixture_browser_session"
	byHost := map[string]string{matrixOpenWrtAuthority: "openwrt", matrixDSMAuthority: "nas", matrixQbitAuthority: "qbit"}
	recorder := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Add(1)
		id := byHost[r.Host]
		if id == "" || r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected loopback upstream metadata: device %q method %s", id, r.Method)
			http.Error(w, "fixture invalid request", 400)
			return
		}
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
		if r.URL.Path == "/" && r.URL.RawQuery == "" {
			if len(r.Cookies()) != 0 {
				t.Error("HomeHub or another upstream session leaked to bootstrap")
			}
			http.SetCookie(w, &http.Cookie{Name: sessionName, Value: "native-" + id, Path: "/", HttpOnly: true})
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, "<main>synthetic upstream session</main>")
			return
		}
		if cookies := r.Cookies(); len(cookies) != 1 || cookies[0].Name != sessionName || cookies[0].Value != "native-"+id {
			http.Error(w, "native fixture session required", http.StatusForbidden)
			return
		}
		seen, ok := responses[matrixRouteKey{id, r.URL.Path, r.URL.RawQuery}]
		if !ok {
			t.Error("unreviewed route reached the network fixture")
			http.NotFound(w, r)
			return
		}
		if missing.Load() {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(404)
			_, _ = fmt.Fprint(w, matrixMissingBody)
			return
		}
		w.Header().Set("Content-Type", seen.kind)
		if seen.isIcon {
			_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 2, 2)))
		} else {
			_, _ = fmt.Fprint(w, seen.body)
		}
	}))
	defer recorder.Close()
	tr := a.upstreamTransport()
	defer tr.CloseIdleConnections()
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		switch address {
		case matrixOpenWrtAuthority + ":80", matrixDSMAuthority, matrixQbitAuthority:
			return (&net.Dialer{}).DialContext(ctx, network, recorder.Listener.Addr().String())
		default:
			return nil, errors.New("action matrix forbids all nonfixture dials")
		}
	}

	visit := func(path, ref string, includeHub, includeDevice, imageRequest bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		r.RemoteAddr = matrixPeerSocket
		r.Header.Set("Authorization", "matrix-private-header")
		if ref != "" {
			r.Header.Set("Referer", origin+ref)
		}
		if imageRequest {
			r.Header.Set("Accept", "image/png,image/*")
			if !plainLAN {
				r.Header.Set("Sec-Fetch-Dest", "image")
				r.Header.Set("Sec-Fetch-Site", "same-origin")
				r.Header.Set("Sec-Fetch-Mode", "no-cors")
			}
		} else {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		for _, c := range jar.Cookies(r.URL) {
			if (c.Name == cookieName && includeHub) || (c.Name != cookieName && includeDevice) {
				r.AddCookie(c)
			}
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		jar.SetCookies(r.URL, w.Result().Cookies())
		return w
	}

	for _, id := range []string{"openwrt", "nas", "qbit"} {
		mount := "/p/" + id + "/"
		w := visit(deviceWorkspacePrefix+id, "", true, false, false)
		if id == "qbit" {
			if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != mount {
				t.Fatalf("registered top-level workspace for %s: %d", id, w.Code)
			}
		} else if w.Code != 200 || !strings.Contains(w.Body.String(), `src="`+origin+mount+`"`) ||
			!strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-src 'self'") {
			t.Fatalf("registered iframe for %s: %d", id, w.Code)
		}
		w = visit(mount, "", true, true, false)
		cs := w.Result().Cookies()
		if w.Code != 200 || len(cs) != 1 || cs[0].Name != encodeServiceCookie(id, sessionName) ||
			cs[0].Path != mount || cs[0].Domain != "" || !cs[0].HttpOnly || cs[0].Secure != (!plainLAN) {
			t.Fatalf("isolated synthetic device session for %s: %d", id, w.Code)
		}
	}

	for _, act := range rows {
		t.Run(act.name, func(t *testing.T) {
			mount := "/p/" + act.key.device
			nativeURL := act.key.path
			if act.key.query != "" {
				nativeURL += "?" + act.key.query
			}
			dst := mount + nativeURL
			if act.relative {
				base, _ := url.Parse(origin + mount + "/")
				ref, _ := url.Parse(strings.TrimPrefix(nativeURL, "/"))
				resolved := base.ResolveReference(ref)
				dst = resolved.RequestURI()
				if dst != mount+nativeURL {
					t.Fatal("verified relative qBit action escaped its device mount")
				}
			}
			ref := mount + "/"
			before := hit.Load()
			if act.isIcon {
				w := visit(nativeURL, ref, true, true, true)
				if w.Code != 307 || w.Header().Get("Location") != dst || hit.Load() != before {
					t.Fatalf("File Station icon did not choose fixed authenticated redirect: %d", w.Code)
				}
			}
			if w := visit(dst, ref, false, true, act.isIcon); w.Code != 401 || hit.Load() != before {
				t.Fatalf("synthetic device cookie could bypass HomeHub login: %d", w.Code)
			}
			w := visit(dst, ref, true, true, act.isIcon)
			if w.Code != 200 || hit.Load() != before+1 || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" ||
				w.Header().Get("Content-Security-Policy") != "frame-ancestors 'self'" {
				t.Fatalf("action did not reach authentic fixture or security headers changed: %d", w.Code)
			}
			if act.isIcon {
				if w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Body.String(), "\x89PNG") {
					t.Fatal("wrong image response")
				}
			} else if !strings.Contains(w.Body.String(), act.check) {
				t.Fatal("action response did not reach client with expected scope")
			}
			// The identical registered route now returns a genuine device 404.
			// No fictitious endpoint or arbitrary destination is needed.
			missing.Store(true)
			w = visit(dst, ref, true, true, act.isIcon)
			missing.Store(false)
			if w.Code != 404 || w.Body.String() != matrixMissingBody || hit.Load() != before+2 || w.Header().Get("Location") != "" {
				t.Fatalf("upstream 404 was hidden or rerouted: %d", w.Code)
			}
			events := a.recentEvents()
			if len(events) == 0 {
				t.Fatal("missing diagnostic")
			}
			e := events[len(events)-1]
			expected := "frame=sameorigin;csp_frame_ancestors;source=upstream;class=" + act.class + ";method=GET;attribution=registered_upstream"
			if e.Kind != "proxy_response" || e.Status != 404 || e.Service != act.key.device || e.Detail != expected {
				t.Errorf("expected the registered action family, got %#v", e)
			}
		})
	}

	t.Run("root misses are not native 404s", func(t *testing.T) {
		before := hit.Load()
		rootCases := []struct{ path, ref, service, expected string }{
			{luciPassWallConnectPath, "/p/openwrt/", "openwrt", "class=device_latency"},
			{luciNetworkGuideRoot + "/", "/p/openwrt/", "openwrt", "class=device_wizard"},
			{knownFileIcon, "", "", "class=device_file_icon;method=GET;attribution=route_signature;route_hint=nas"},
			{matrixQbitProps, "/p/qbit/", "qbit", "class=device_torrent_properties"},
		}
		for _, tc := range rootCases {
			w := visit(tc.path, tc.ref, true, true, false)
			if w.Code != 404 || hit.Load() != before || w.Header().Get("Location") != "" {
				t.Fatalf("root miss took an upstream path: %d", w.Code)
			}
			es := a.recentEvents()
			e := es[len(es)-1]
			if e.Service != tc.service || e.Status != 404 || !strings.Contains(e.Detail, "source=homehub_root;") || !strings.Contains(e.Detail, tc.expected) {
				t.Errorf("wrong root 404 classification: %#v", e)
			}
		}
	})
	t.Run("native session is also required", func(t *testing.T) {
		before := hit.Load()
		w := visit("/p/qbit"+matrixQbitSync+"?rid=1", "/p/qbit/", true, false, false)
		if w.Code != 403 || hit.Load() != before+1 {
			t.Fatalf("device's own denied request was bypassed: %d", w.Code)
		}
	})
	log, err := os.ReadFile(filepath.Join(filepath.Dir(a.file), "diagnostics.jsonl"))
	if err != nil || strings.Contains(string(log), "matrix-private-") || strings.Contains(string(log), hubCookie.Value) ||
		strings.Contains(string(log), matrixQbitSync) || strings.Contains(string(log), "favicon.ico") {
		t.Fatal("privacy regression in diagnostic export", err)
	}
}

// Optional evidence attestation reads only the already downloaded public WebUI
// JavaScript. The default action tests have no dependency on user or LAN files.
func TestObservedQbitReadOnlyActionEvidence(t *testing.T) {
	file := os.Getenv("HOMEHUB_TEST_QBIT_CLIENT")
	if file == "" {
		t.Skip("set HOMEHUB_TEST_QBIT_CLIENT to a saved qBittorrent WebUI client.js")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	for _, path := range []string{matrixQbitProps, matrixQbitToolbar, matrixQbitFiles, matrixQbitGeneral, "/scripts/prop-trackers.js", "/scripts/prop-peers.js", "/scripts/prop-webseeds.js"} {
		if !strings.Contains(js, `"`+strings.TrimPrefix(path, "/")+`?`+matrixQbitVersion+`"`) {
			t.Errorf("saved artifact does not evidence %s", path)
		}
	}
	syncAt := strings.Index(js, `new URL("`+strings.TrimPrefix(matrixQbitSync, "/")+`", window.location)`)
	if syncAt < 0 {
		t.Fatal("saved artifact does not evidence the read-only polling route")
	}
	syncFetch := js[syncAt:min(syncAt+400, len(js))]
	if !strings.Contains(syncFetch, "rid: syncMainDataLastResponseId") || !strings.Contains(syncFetch, `method: "GET"`) {
		t.Fatal("saved artifact does not evidence read-only live state refresh")
	}
}
