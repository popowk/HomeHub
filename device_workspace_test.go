package main

import (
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
