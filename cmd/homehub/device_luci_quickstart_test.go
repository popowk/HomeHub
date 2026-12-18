package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const quickstartFixtureScript = `(function(){
	window.token = "fixture-no-live-data";
	var vue_prefix="/cgi-bin/luci/admin/quickstart";
	window.vue_base = vue_prefix + '/';
	if (location.pathname != vue_prefix && !location.pathname.startsWith(window.vue_base)) {
		if (window.history && window.history.replaceState) {
			window.history.replaceState({}, null, vue_prefix);
		} else {
			location.href = vue_prefix;
		}
	}
})();`
const quickstartFixtureHTML = `<html><body><script nonce="fixture">` + quickstartFixtureScript + `</script><script type="module" src="/luci-static/quickstart/index.js?v=fixture"></script></body></html>`
const quickstartFixedPrefix = `var vue_prefix="/p/openwrt/cgi-bin/luci/admin/quickstart";`

func TestQuickstartTemplateOnlyMountsKnownInlinePath(t *testing.T) {
	up, _ := url.Parse("http://192.168.2.2")
	for _, tt := range []struct {
		name, path, base, body, csp, cache string
		workspace, want                    bool
		status                             int
	}{
		{"home", luciQuickstartRoot, "/p/openwrt", quickstartFixtureHTML, "script-src 'nonce-fixture'; frame-ancestors 'self'", "", true, true, 200},
		{"subpage", luciQuickstartRoot + "/network", "/p/openwrt", quickstartFixtureHTML, "", "", true, true, 200},
		{"wrong route", "/cgi-bin/luci/admin/quickstarter", "/p/openwrt", quickstartFixtureHTML, "", "", true, false, 200},
		{"wrong device", luciQuickstartRoot, "/p/nas", quickstartFixtureHTML, "", "", true, false, 200},
		{"workspace disabled", luciQuickstartRoot, "/p/openwrt", quickstartFixtureHTML, "", "", false, false, 200},
		{"device login", luciQuickstartRoot, "/p/openwrt", quickstartFixtureHTML, "", "", true, false, 403},
		{"hash policy", luciQuickstartRoot, "/p/openwrt", quickstartFixtureHTML, "script-src 'sha256-RGF0YQ=='", "", true, false, 200},
		{"upstream no-transform", luciQuickstartRoot, "/p/openwrt", quickstartFixtureHTML, "", "no-transform", true, false, 200},
		{"unknown variant", luciQuickstartRoot, "/p/openwrt", strings.Replace(quickstartFixtureHTML, "startsWith(window.vue_base)", "startsWith(x)", 1), "", "", true, false, 200},
		{"externally loaded script", luciQuickstartRoot, "/p/openwrt", strings.Replace(quickstartFixtureHTML, "<script nonce=", `<script src="other.js" nonce=`, 1), "", "", true, false, 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", up.String()+tt.path, nil)
			h := http.Header{"Content-Type": {"text/html; charset=utf-8"}}
			h.Set("Content-Security-Policy", tt.csp)
			h.Set("X-Frame-Options", "SAMEORIGIN")
			h.Set("Cache-Control", tt.cache)
			h.Set("ETag", "fixture-unchanged")
			res := &http.Response{Request: r, Header: h, Body: io.NopCloser(strings.NewReader(tt.body)), ContentLength: int64(len(tt.body)), StatusCode: tt.status}
			if e := adaptDeviceResponseWithWorkspace(res, up, tt.base, tt.workspace); e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(res.Body)
			if e != nil {
				t.Fatal(e)
			}
			got := string(b)
			if strings.Contains(got, quickstartFixedPrefix) != tt.want {
				t.Fatal("unexpected template match")
			}
			if !strings.Contains(got, `nonce="fixture"`) || !strings.Contains(got, `window.token = "fixture-no-live-data";`) {
				t.Fatal("template altered beyond URL")
			}
			if res.StatusCode != tt.status || h.Get("Content-Security-Policy") != tt.csp || h.Get("X-Frame-Options") != "SAMEORIGIN" {
				t.Fatal("upstream status/security policy changed")
			}
			if int64(len(b)) != res.ContentLength {
				t.Fatal("incorrect response size")
			}
		})
	}
}

func TestQuickstartSharedTemplateKeepsNetworkGuideAndWiFiMounted(t *testing.T) {
	dev, _ := url.Parse("http://192.168.2.2")
	for _, root := range []string{luciNetworkGuideRoot, luciQuickWiFiRoot} {
		script := strings.Replace(quickstartFixtureHTML, luciQuickstartRoot, root, 1)
		resp := workspaceResponse(root+"/network", "text/html", []byte(script))
		if err := adaptDeviceResponseWithWorkspace(resp, dev, "/p/openwrt", true); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil || !bytes.Contains(b, []byte(`var vue_prefix="/p/openwrt`+root+`";`)) {
			t.Fatal("shared template did not stay mounted")
		}
		// A prefix for another view cannot alter this request's route.
		if _, changed := scopeQuickstartPrefix([]byte(script), "/p/openwrt", luciQuickstartRoot); changed {
			t.Fatal("wrong root entered patch")
		}
	}
}

func TestQuickstartActualInlineNavigationFixture(t *testing.T) {
	node := os.Getenv("HOMEHUB_TEST_NODE")
	if node == "" {
		node, _ = exec.LookPath("node")
	}
	if node == "" {
		t.Skip("set HOMEHUB_TEST_NODE for the offline JS fixture")
	}
	check := `
const assert = require('node:assert/strict'), vm = require('node:vm');
const root = process.argv[1], orig = process.argv[2], modified = process.argv[3];
function run(js, initialPath) {
 const location = {pathname: initialPath, search: '?fixture=1', hash: '#sample'};
 const history = {replaceState(data, title, destination) {
   location.pathname = destination; location.search = ''; location.hash = '';
 }};
 const window={history};
 vm.runInNewContext(js,{window,location});
 const vueBase=window.vue_base.replace(/[/]+$/, '');
 const initial=location.pathname.startsWith(vueBase)?location.pathname.slice(vueBase.length)||'/':location.pathname;
 return {pathname:location.pathname, search:location.search, vueBase, initial};
}
const bare = process.argv[4];
const old=run(orig,root);
assert.equal(old.pathname,bare);
assert.equal(root+old.pathname,root+bare);
for(const sub of ['', '/', '/network', '/quickwifi']) {
 const cur=run(modified,root+sub);
 assert.equal(cur.vueBase,root);
 assert.equal(cur.pathname,root+sub);
 assert.equal(cur.initial,sub||'/');
 assert.equal(cur.search,'?fixture=1');
}
`
	for _, bare := range []string{luciQuickstartRoot, luciNetworkGuideRoot, luciQuickWiFiRoot} {
		t.Run(bare, func(t *testing.T) {
			original := strings.Replace(quickstartFixtureScript, luciQuickstartRoot, bare, 1)
			modified, ok := scopeQuickstartPrefix([]byte(original), "/p/openwrt", bare)
			if !ok {
				t.Fatal("fixture not adapted")
			}
			cmd := exec.Command(node, "-e", check, "/p/openwrt"+bare, original, string(modified), bare)
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("offline route fixture: %v %s", e, b)
			}
		})
	}
}

func TestQuickstartDuplicateRouteRequiresAuthAndOnlyMatchesExactGET(t *testing.T) {
	a := &App{origin: "https://hub.test", secure: true, key: []byte("fixture-key"), deviceWorkspaces: map[string]bool{"openwrt": true}, services: []Service{{ID: "openwrt", Name: "Fixture", URL: "http://192.168.2.2", Mode: "adapt"}}}
	until := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	if !a.addSession("test", until) {
		t.Fatal("fixture login")
	}
	part := until.Format(time.RFC3339) + ".test"
	one := a.services[0]
	base := "/p/openwrt"
	root := base + luciQuickstartRoot
	bad := root + luciQuickstartRoot
	for _, route := range []struct {
		path, method string
		enabled      bool
	}{
		{bad, "POST", true}, {bad + "/other", "GET", true}, {bad, "GET", false}, {strings.Replace(bad, "quickstart", "%71uickstart", 1), "GET", true}, {"/other" + luciQuickstartRoot + luciQuickstartRoot, "GET", true},
	} {
		a.deviceWorkspaces["openwrt"] = route.enabled
		if got, ok := a.quickstartCanonicalURL(httptest.NewRequest(route.method, a.origin+route.path, nil), one, base); ok || got != "" {
			t.Fatalf("unexpected redirect for %s %s", route.method, route.path)
		}
	}
	a.deviceWorkspaces["openwrt"] = true
	for _, tc := range []struct {
		path, method, loc string
		auth              bool
		status            int
	}{
		{bad + "?view=1", "GET", root + "?view=1", true, 307}, {bad + "/", "HEAD", root + "/", true, 307}, {bad, "GET", "", false, 401},
	} {
		r := httptest.NewRequest(tc.method, a.origin+tc.path, bytes.NewBuffer(nil))
		if tc.auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: part + "." + a.sign(part)})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.status || w.Header().Get("Location") != tc.loc {
			t.Fatalf("status=%d destination=%q", w.Code, w.Header().Get("Location"))
		}
	}
}
