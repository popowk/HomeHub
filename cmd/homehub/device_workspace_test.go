package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const shellTestOrigin = "https://hub.test"

func workspaceFixture(t *testing.T) (*App, func(string, string, bool) *httptest.ResponseRecorder) {
	t.Helper()
	a := &App{origin: shellTestOrigin, secure: true, deviceWorkspaces: map[string]bool{"nas": true, "openwrt": true}, key: []byte("fixture"), services: []Service{
		{ID: "nas", Name: "DSM <b>", URL: "http://192.168.2.5:5000/", Mode: "adapt", TopNav: "on"},
		{ID: "openwrt", Name: "OpenWrt", URL: "http://192.168.2.2/", Mode: "auto", TopNav: "on"},
		{ID: "other", Name: "Other", URL: "http://192.168.2.9/", Mode: "auto", TopNav: "on"}}}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	return a, func(method, path string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, shellTestOrigin+path, nil)
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
}

func TestDeviceWorkspaceIsRegistryOnlyAndDoesNotInjectIntoDevice(t *testing.T) {
	a, request := workspaceFixture(t)
	for _, row := range []struct {
		path string
		auth bool
		code int
	}{
		{deviceWorkspacePrefix + "nas", false, 401}, {deviceWorkspacePrefix + "other", true, 404},
		{deviceWorkspacePrefix + "unknown", true, 404}, {deviceWorkspacePrefix + "nas?url=x", true, 404},
		{deviceWorkspacePrefix + "nas/next", true, 404}, {deviceWorkspacePrefix + "openwrt", true, 200},
	} {
		if w := request("GET", row.path, row.auth); w.Code != row.code {
			t.Fatalf("%s: %d", row.path, w.Code)
		}
	}
	w := request("GET", deviceWorkspacePrefix+"nas", true)
	for _, s := range []string{`class="hh-device-workspace"`, `src="https://hub.test/p/nas/"`,
		`href="https://hub.test/.homehub/device-view/openwrt"`, `href="https://hub.test/p/other/"`,
		`title="DSM &lt;b&gt;"`} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), s) {
			t.Fatal("wrong workspace", s, w.Code, w.Body.String())
		}
	}
	if w.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-src 'self'") || strings.Contains(w.Body.String(), "<script") {
		t.Fatal("shell not script-free / scoped")
	}
	if w = request("HEAD", deviceWorkspacePrefix+"nas", true); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("HEAD %d", w.Code)
	}
	r := httptest.NewRequest("GET", shellTestOrigin+"/p/nas/", nil)
	r.Header.Set("Sec-Fetch-Dest", "document")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	n := a.buildDeviceTopNav(r, a.services[0])
	if n == nil || !strings.Contains(n.markup, `href="https://hub.test/p/nas/"`) {
		t.Fatal("direct bookmark lost its original navigation")
	}
	r.Header.Set("Sec-Fetch-Dest", "iframe")
	if a.buildDeviceTopNav(r, a.services[0]) != nil {
		t.Fatal("known nested device markup polluted")
	}
	delete(a.deviceWorkspaces, "nas")
	if w = request("GET", deviceWorkspacePrefix+"nas", true); w.Code != 404 {
		t.Fatal("undeclared site got workspace")
	}
	a.deviceWorkspaces["nas"] = true
	a.services[0].TopNav = "off"
	if w = request("GET", deviceWorkspacePrefix+"nas", true); w.Code != 404 {
		t.Fatal("disabled preference not respected")
	}
	a.disableSharedProxy = true
	if w = request("GET", deviceWorkspacePrefix+"openwrt", true); w.Code != 404 {
		t.Fatal("disabled admin proxy ignored")
	}
}
func TestLuCIForbiddenLoginAndThemeRemainScoped(t *testing.T) {
	target, _ := url.Parse("http://192.168.2.2")
	const body = `<html><body class="vt-login-page"><link href="/luci-static/vantage/vantage.css?v=1.0.1" rel="stylesheet"><form method="post"><input name="luci_password"></form></body></html>`
	const css = `.paper{background:url('/luci-static/vantage/pattern.svg')}.icon{filter:url(#v-grad-1)}`
	const csp = "form-action 'self'; frame-ancestors 'self'"
	for _, tc := range []struct {
		base, path, mime, method, raw, needle, cache string
		status                                       int
	}{
		{"/p/openwrt", "/cgi-bin/luci/", "text/html", "GET", body, "/p/openwrt/luci-static/vantage/vantage.css?v=1.0.1", "", 403},
		{"/p/openwrt", "/cgi-bin/luci/", "text/html", "GET", body, "/p/openwrt/luci-static/vantage/vantage.css?v=1.0.1", "", 401},
		{"/p/openwrt", "/luci-static/vantage/vantage.css", "text/css", "GET", css, `url('pattern.svg')`, "", 200},
		{"/p/openwrt", "/luci-static/vantage/vantage.css", "text/css", "GET", css, css, "no-transform", 200},
		{"/p/openwrt", "/other", "text/html", "GET", body, body, "", 403},
		{"/p/openwrt", "/cgi-bin/luci/", "text/html", "POST", body, body, "", 403},
		{"/p/openwrt", "/cgi-bin/luci/", "application/json", "GET", body, body, "", 403},
		{"/p/openwrt", "/cgi-bin/luci/", "text/html", "GET", body, body, "no-transform", 403},
		{"/p/nas", "/cgi-bin/luci/", "text/html", "GET", body, body, "", 403},
	} {
		resp := &http.Response{StatusCode: tc.status, Request: httptest.NewRequest(tc.method, target.String()+tc.path, nil),
			Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.raw)), ContentLength: int64(len(tc.raw))}
		resp.Header.Set("Content-Type", tc.mime+"; charset=utf-8")
		resp.Header.Set("Content-Security-Policy", csp)
		resp.Header.Set("X-Frame-Options", "SAMEORIGIN")
		resp.Header.Set("Cache-Control", tc.cache)
		resp.Header.Set("WWW-Authenticate", "Test fixture")
		if err := adaptDeviceResponse(resp, target, tc.base); err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.status || resp.Header.Get("Content-Security-Policy") != csp || resp.Header.Get("WWW-Authenticate") != "Test fixture" || resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" || !strings.Contains(string(got), tc.needle) {
			t.Errorf("wrong %d %s %s: %s", tc.status, tc.method, tc.path, got)
		}
	}
}

// Optional real-browser geometry check. All pages are local fixtures and the
// browser uses a disposable, unsigned-in profile. No device is contacted.
func TestWorkspaceBrowserGeometry(t *testing.T) {
	browser := os.Getenv("HOMEHUB_TEST_CHROMIUM")
	if browser == "" {
		t.Skip("set HOMEHUB_TEST_CHROMIUM for browser layout")
	}
	app, request := workspaceFixture(t)
	for _, device := range []string{"nas", "openwrt"} {
		for _, width := range []int{500, 1280} {
			t.Run(fmt.Sprintf("%s-%d", device, width), func(t *testing.T) {
				hit := make(chan string, 2)
				var base string
				server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					p := r.URL.Path
					switch {
					case strings.HasPrefix(p, deviceWorkspacePrefix) || p == deviceTopNavCSSPath:
						rr := request("GET", p, true)
						for k, vs := range rr.Header() {
							for _, v := range vs {
								w.Header().Add(k, v)
							}
						}
						w.WriteHeader(rr.Code)
						io.WriteString(w, strings.ReplaceAll(rr.Body.String(), shellTestOrigin, base))
					case p == "/p/"+device+"/":
						w.Header().Set("Content-Type", "text/html")
						w.Header().Set("X-Frame-Options", "SAMEORIGIN")
						w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; frame-ancestors 'self'")
						if device == "openwrt" {
							w.WriteHeader(403)
						}
						var selected Service
						for _, s := range app.services {
							if s.ID == device {
								selected = s
								break
							}
						}
						// Simulate a LAN browser without Fetch Metadata: a guarded response
						// must not create another visible toolbar inside the frame.
						inert := app.deviceNavMarkup(selected, base, true, false)
						io.WriteString(w, `<!doctype html><html><head><link rel="stylesheet" href="/fixture.css"><script defer src="/measure.js"></script></head><body class="`+device+`">`+inert.markup+`<button id="target">Control</button></body></html>`)
					case p == deviceTopNavJSPath:
						w.Header().Set("Content-Type", "text/javascript")
						io.WriteString(w, deviceTopNavJS)
					case p == "/fixture.css":
						w.Header().Set("Content-Type", "text/css")
						io.WriteString(w, `body{margin:0;height:100vh}.nas button{position:fixed;top:0;left:0}.openwrt{display:flex;align-items:center;justify-content:center}`)
					case p == "/measure.js":
						w.Header().Set("Content-Type", "text/javascript")
						io.WriteString(w, `window.addEventListener('load',()=>{const f=window.frameElement, n=parent.document.querySelector('nav').getBoundingClientRect(), b=f.getBoundingClientRect(), t=document.querySelector('#target'), r=t.getBoundingClientRect();const x=r.x+r.width/2,y=r.y+r.height/2;const real=document.elementFromPoint(x,y)===t&&parent.document.elementFromPoint(b.x+x,b.y+y)===f;const own=document.body.className==='nas'?r.top===0:Math.abs(x-innerWidth/2)<=1&&Math.abs(y-innerHeight/2)<=1;const ok=!document.querySelector("#homehub-device-top-nav")&&!document.querySelector("template[data-homehub-top-nav]")&&n.height>0&&b.top>=n.bottom-1&&b.height>100&&real&&own;fetch('/result?ok='+ok+'&w='+parent.innerWidth);});`)
					case p == "/result":
						select {
						case hit <- r.URL.Query().Get("ok") + " width=" + r.URL.Query().Get("w"):
						default:
						}
						w.WriteHeader(204)
					default:
						http.NotFound(w, r)
					}
				}))
				base = "http://" + server.Listener.Addr().String()
				server.Start()
				defer server.Close()
				cmd := exec.Command(browser, "--headless", "--disable-gpu", "--disable-sync", "--disable-background-networking", "--disable-component-update", "--no-first-run", "--no-default-browser-check", "--user-data-dir="+filepath.Join(t.TempDir(), "profile"), fmt.Sprintf("--window-size=%d,800", width), base+deviceWorkspacePrefix+device)
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
				select {
				case msg := <-hit:
					if !strings.HasPrefix(msg, "true ") {
						t.Fatal("overlap / missed hit", msg)
					}
					t.Log(msg)
				case <-time.After(20 * time.Second):
					t.Fatal("layout verification timed out")
				}
			})
		}
	}
}

// Test only workspace eligibility. It does not probe or claim frameability,
// which remains enforced by the application's own response headers.
func TestWorkspaceProfileKnownProductsOnly(t *testing.T) {
	a := &App{deviceWorkspaces: map[string]bool{"qbit": true, "dpanel": true, "peerbanhelper": true, "jellyfin": true, "ikuai": true, "other": true}}
	for _, tc := range []struct {
		id, url string
		ok      bool
	}{
		{"qbit", "http://192.168.2.5:8095", true},
		{"qbit", "http://192.168.2.5:8095/", true},
		{"qbit", "http://192.168.2.5:8095/api/v2/app/version", false},
		{"qbit", "http://192.168.2.5:8096/", false},
		{"qbit", "https://192.168.2.5:8095/", false},
		{"dpanel", "http://192.168.2.5:8807/", true},
		{"dpanel", "http://192.168.2.5:8807/dpanel/ui", true},
		{"dpanel", "http://192.168.2.5:8807/dpanel/ui/", true},
		{"dpanel", "http://192.168.2.5:8807/dpanel/ui/other", false},
		{"dpanel", "http://192.168.2.5:8807/dpanel/uibase", false},
		{"dpanel", "http://192.168.2.5:8807/dpanel%2fui", false},
		{"dpanel", "http://192.168.2.5:8807/dpanel/ui?target=x", false},
		{"dpanel", "http://192.168.2.5:8807/dpanel/ui?#", false},
		{"peerbanhelper", "http://192.168.2.5:9898/dashboard", true},
		{"peerbanhelper", "http://192.168.2.5:9898/", false},
		{"peerbanhelper", "https://192.168.2.5:9898/dashboard", false},
		{"peerbanhelper", "http://192.168.2.5:9898/dashboard/other", false},
		{"jellyfin", "http://192.168.2.5:8096/", true},
		{"jellyfin", "http://192.168.2.5:8096/web/", true},
		{"jellyfin", "http://[fd00::5]:8096/web/", true},
		{"jellyfin", "http://192.168.2.5:8096/web/#/login", false},
		{"jellyfin", "http://192.168.2.5:8096/Web/Other", false},
		{"jellyfin", "http://192.168.2.5:8096/web/%2e%2e/", false},
		{"jellyfin", "http://203.0.113.5:8096/web/", false},
		{"jellyfin", "http://192.168.2.5:8096//web/", false},
		{"jellyfin", "http://127.0.0.1:8096/web/", false},
		{"jellyfin", "http://router.test:8096/web/", false},
		{"jellyfin", "http://u:p@192.168.2.5:8096/web/", false},
		{"ikuai", "https://192.168.2.1", true},
		{"ikuai", "https://192.168.2.1:443/", true},
		{"ikuai", "https://192.168.2.1:8443/", false},
		{"ikuai", "https://192.168.2.1:/", false},
		{"ikuai", "https://192.168.2.1/login", false},
		{"ikuai", "http://192.168.2.1/", false},
		{"ikuai", "https://[::ffff:192.168.2.1]/", false},
		{"other", "http://192.168.2.5:8096/web/", false},
	} {
		t.Run(tc.id+" "+tc.url, func(t *testing.T) {
			for _, mode := range []string{"adapt", "auto", "strip", "prefix", "browser", "direct"} {
				s := Service{ID: tc.id, URL: tc.url, Mode: mode}
				want := tc.ok && (mode == "adapt" || mode == "auto")
				if got := a.workspaceProfile(s); got != want {
					t.Errorf("mode=%s eligibility=%t want=%t", mode, got, want)
				}
			}
		})
	}
	delete(a.deviceWorkspaces, "jellyfin")
	if a.workspaceProfile(Service{ID: "jellyfin", Mode: "adapt", URL: "http://192.168.2.5:8096/"}) {
		t.Fatal("explicit opt-in not required")
	}
}

// Legacy workspace eligibility stays independent from the five new profiles.
// The service registry and transport retain their existing validation.
func TestLegacyWorkspaceProfilesKeepPriorEligibility(t *testing.T) {
	a := &App{deviceWorkspaces: map[string]bool{"nas": true, "openwrt": true}}
	for _, s := range []Service{
		{ID: "nas", Mode: "adapt", URL: "https://nas.lan:5001/custom/landing"},
		{ID: "nas", Mode: "auto", URL: "http://192.168.2.5:5000/webman/index.cgi"},
		{ID: "openwrt", Mode: "adapt", URL: "http://router.lan/cgi-bin/luci/admin/status"},
		{ID: "openwrt", Mode: "auto", URL: "https://192.168.2.2:443/cgi-bin/luci/admin/services"},
	} {
		if !a.workspaceProfile(s) {
			t.Fatalf("legacy profile rejected: %s", s.URL)
		}
	}
}

func TestAdditionalWorkspacesOnlyAdvertiseRegisteredMounts(t *testing.T) {
	a, req := workspaceFixture(t)
	a.inlineWorkspace = true
	extra := []struct{ id, target, launch string }{
		{"qbit", "http://192.168.2.5:8095", "/p/qbit/"},
		{"dpanel", "http://192.168.2.5:8807/dpanel/ui", "/p/dpanel/dpanel/ui"},
		{"peerbanhelper", "http://192.168.2.5:9898/dashboard", "/p/peerbanhelper/dashboard"},
		{"jellyfin", "http://192.168.2.5:8096/web/", "/p/jellyfin/web/"},
		{"ikuai", "https://192.168.2.1:443/", "/p/ikuai/"},
	}
	for _, app := range extra {
		a.services = append(a.services, Service{ID: app.id, Name: app.id, URL: app.target, Mode: "adapt", TopNav: "on"})
		a.deviceWorkspaces[app.id] = true
	}
	readProfile := func() map[string]bool {
		t.Helper()
		w := req("GET", "/api/config", true)
		var data struct {
			Nav struct {
				Workspace []string `json:"workspaces"`
				TopLevel []string `json:"top_level_workspaces"`
				Inline    bool     `json:"inline_workspace"`
			} `json:"device_top_nav"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &data); e != nil || w.Code != 200 || !data.Nav.Inline {
			t.Fatal("config did not advertise inline bindings", w.Code, e)
		}
		if len(data.Nav.TopLevel) != 1 || data.Nav.TopLevel[0] != "qbit" {
			t.Fatal("only the registered native qBit fixture should require top-level navigation", data.Nav.TopLevel)
		}
		got := map[string]bool{}
		for _, id := range data.Nav.Workspace {
			got[id] = true
		}
		return got
	}
	got := readProfile()
	if len(got) != 7 || got["other"] {
		t.Fatal("registry includes unexpected device", got)
	}
	for _, app := range extra {
		if !got[app.id] {
			t.Fatalf("missing %s", app.id)
		}
		if w := req("GET", deviceWorkspacePrefix+app.id, false); w.Code != 401 {
			t.Fatal("shell without login")
		}
		if w := req("GET", deviceWorkspacePrefix+app.id+"?target=other", true); w.Code != 404 {
			t.Fatal("arbitrary target accepted")
		}
		w := req("GET", deviceWorkspacePrefix+app.id, true)
		if app.id == "qbit" {
			if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != app.launch || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("qBit needs fixed, uncached top-level navigation: %d", w.Code)
			}
			a.isolateDevicePages = true
			refused := req("GET", deviceWorkspacePrefix+app.id, true)
			a.isolateDevicePages = false
			if refused.Code != http.StatusConflict || refused.Header().Get("Location") != "" || strings.Contains(refused.Body.String(), "<iframe") {
				t.Fatal("isolated qBit launch must not silently leave the sandbox")
			}
			continue
		}
		if w.Code != 200 || !strings.Contains(w.Body.String(), `src="`+shellTestOrigin+app.launch+`"`) ||
			strings.Contains(w.Body.String(), `src="`+app.target+`"`) || w.Header().Get("X-Frame-Options") != "DENY" ||
			!strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-src 'self'") {
			t.Fatalf("wrong shell for %s: %d", app.id, w.Code)
		}
	}
	// Retargeting to the wrong port must remove the frame eligibility even
	// when the device ID and per-device UI opt-in are unchanged.
	for i := range a.services {
		if a.services[i].ID == "jellyfin" {
			a.services[i].URL = "http://192.168.2.5:8095/"
		}
	}
	if readProfile()["jellyfin"] || req("GET", deviceWorkspacePrefix+"jellyfin", true).Code != 404 {
		t.Fatal("retargeted service remained embedded")
	}
}
