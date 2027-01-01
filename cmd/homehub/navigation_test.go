package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"golang.org/x/net/html"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func navFixture(t *testing.T) (*App, *http.Cookie) {
	t.Helper()
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), key: []byte("nav fixture"), secure: true, origin: "https://hub.local", password: sha256.Sum256([]byte("a-long-test-password"))}
	if e := a.save([]Service{{ID: "box", Name: "PrivateBox", URL: "https://192.168.2.88", Mode: "adapt"}}); e != nil {
		t.Fatal(e)
	}
	login := loginTestRequest(a, "")
	if login.Code != 303 {
		t.Fatal(login.Code)
	}
	return a, login.Result().Cookies()[0]
}

func navRequest(a *App, c *http.Cookie, path, body, revision string) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, a.origin+path, strings.NewReader(body))
	if c != nil {
		r.AddCookie(c)
	}
	r.Header.Set("Origin", a.origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("If-Match", revision)
	if path == "/device-fill" {
		r.Header.Set("Referer", a.origin+"/hub")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-User", "?1")
		r.Header.Set("Accept", "text/html")
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}

func TestPublicBookmarks(t *testing.T) {
	a, c := navFixture(t)
	w := navRequest(a, nil, "/", "", "")
	src := w.Body.String()
	if w.Code != 200 || strings.Count(src, "<section ") != 12 || strings.Count(src, "class=\"site\"") != 82 || !strings.Contains(src, "href=\"/login\"") || !strings.Contains(src, "</html>") {
		t.Fatalf("incomplete guest view %d (%d bytes)", w.Code, len(src))
	}
	for _, bad := range []string{"HomeHub", "PrivateBox", "192.168.2.88", "/api/", "/hub", "/p/box", "ZgotmplZ"} {
		if strings.Contains(src, bad) {
			t.Errorf("unexpected guest markup: %s", bad)
		}
	}
	catalog, rev, e := a.bookmarks()
	items := catalog.Items
	if e != nil {
		t.Fatal(e)
	}
	z := html.NewTokenizer(strings.NewReader(src))
	var hrefs []string
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken {
			continue
		}
		token := z.Token()
		if token.Data != "a" {
			continue
		}
		for _, attr := range token.Attr {
			if attr.Key == "href" && strings.HasPrefix(attr.Val, "http") {
				hrefs = append(hrefs, attr.Val)
			}
		}
	}
	if len(hrefs) != len(items) {
		t.Fatal(len(hrefs))
	}
	for i, item := range items {
		u, e := url.Parse(hrefs[i])
		if e != nil {
			t.Fatal(e)
		}
		original, _ := url.Parse(item.URL)
		if u.String() != original.String() {
			t.Errorf("link %d changed: %s", i, hrefs[i])
		}
	}
	for _, path := range []string{"/api/config", "/api/bookmarks", "/api/bookmarks/title", "/api/device-login", "/device-fill", "/p/box/"} {
		if w := navRequest(a, nil, path, "{}", ""); w.Code != 401 {
			t.Errorf("unauthenticated %s = %d", path, w.Code)
		}
	}
	if w := navRequest(a, nil, "/hub", "", ""); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatal(w.Code)
	}
	if w := navRequest(a, c, "/", "", ""); !strings.Contains(w.Body.String(), "href=\"/hub\"") {
		t.Fatal("missing hub")
	}
	adminPath := hubModules["admin"].path
	if w := navRequest(a, c, "/hub", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `data-admin="`+adminPath+`"`) || strings.Contains(w.Body.String(), "manageBookmarks") {
		t.Fatal("expected a deferred bookmark editor")
	}
	if w := navRequest(a, c, adminPath, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "manageBookmarks") {
		t.Fatal("missing editor in settings module")
	}
	data := `[{"group":"例子","title":"<script>test</script>","url":"https://example.com/a?x=1&y=2#part"}]`
	if w := navRequest(a, c, "/api/bookmarks", data, rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := navRequest(a, c, "/api/bookmarks", "[]", rev); w.Code != 409 {
		t.Fatal("stale save", w.Code)
	}
	if w := navRequest(a, nil, "/", "", ""); strings.Contains(w.Body.String(), "<script>test") || !strings.Contains(w.Body.String(), "&lt;script&gt;") {
		t.Fatal("escaping")
	}
	if w := navRequest(a, c, "/logout", "{}", ""); w.Code != 303 {
		t.Fatal(w.Code)
	}
	if w := navRequest(a, c, "/", "", ""); strings.Contains(w.Body.String(), "HomeHub") {
		t.Fatal("revoked")
	}
}

func TestBookmarkTitleLimits(t *testing.T) {
	for _, raw := range []string{"http://localhost/", "file:///foo", "javascript:foo", "http://admin:password@example.com", "http://127.1/", "http://127.0.0.1/", "https://169.254.169.254", "http://[::1]/", "https://192.168.1.2/", "http://100.64.0.1", "https://router.local", "http://10.0.0.2/"} {
		if publicLink(raw) {
			t.Errorf("allowed %q", raw)
		}
	}
	for _, raw := range []string{"http://example.org:22", "https://example.org:80", "http://192.168.1.1/"} {
		u, _ := url.Parse(raw)
		if titleTarget(u) {
			t.Error(raw)
		}
	}
	if !publicIPv4(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public address rejected")
	}
	if title := readPageTitle(strings.NewReader("<head><script>'<title>false</title>'</script><TITLE> 示例  &amp;  Demo </TITLE></head>")); title != "示例 & Demo" {
		t.Fatal(title)
	}
	if title := readPageTitle(strings.NewReader(strings.Repeat(" ", 300000) + "<title>late</title>")); title != "" {
		t.Fatal("size limit")
	}
}

func TestLoginFormStartsEmpty(t *testing.T) {
	a, _ := navFixture(t)
	w := navRequest(a, nil, "/login", "", "")
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, "admin") || !strings.Contains(body, `autocomplete="username"`) || !strings.Contains(body, `autocomplete="current-password"`) || strings.Contains(body, "局域网 HTTP") {
		t.Fatal("unexpected login form", body)
	}
}

func TestDeviceFillFromActiveTab(t *testing.T) {
	a, c := navFixture(t)
	if w := navRequest(a, c, "/api/device-login", `{"id":"box","url":"https://192.168.2.88","user":"sample","password":"fixture"}`, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct {
		ref, body string
		want      int
	}{
		{"/?device=box", "id=box", 200},
		{"/?device=other", "id=box", 403},
		{"/?device=box&extra=1", "id=box", 403},
		{"/?device=box", "id=box&id=other", 403},
		{"/p/box/", "id=box", 403},
	} {
		r := httptest.NewRequest("POST", a.origin+"/device-fill", strings.NewReader(tc.body))
		r.AddCookie(c)
		r.Header.Set("Origin", a.origin)
		r.Header.Set("Referer", a.origin+tc.ref)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-User", "?1")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.want || (w.Code != 200 && strings.Contains(w.Body.String(), "fixture")) {
			t.Errorf("%s got %d", tc.ref, w.Code)
		}
	}
}

func TestPasswordOnlyAndPrefillSwitch(t *testing.T) {
	a, c := navFixture(t)
	if w := navRequest(a, c, "/api/device-login", `{"id":"box","url":"https://192.168.2.88","password":"onlySecret"}`, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	s := a.services[0]
	for _, off := range []bool{false, true, false} {
		s.DisablePrefill = off
		if err := a.save([]Service{s}); err != nil {
			t.Fatal(err)
		}
		if v, ok := a.savedLogin(s); !ok || v.Password != "onlySecret" || v.User != "" {
			t.Fatal("password-only record lost")
		}
		w := navRequest(a, c, "/device-fill", "id=box", "")
		if (w.Code == 200) == off || strings.Contains(w.Body.String(), "onlySecret") == off {
			t.Fatal("prefill toggle", off, w.Code)
		}
		for _, path := range []string{"/hub", "/?device=box", "/api/config"} {
			if strings.Contains(navRequest(a, c, path, "", "").Body.String(), "onlySecret") {
				t.Fatal("secret returned by GET", path)
			}
		}
	}
}

func TestDeviceLoginBoundary(t *testing.T) {
	a, c := navFixture(t)
	input := `{"id":"box","url":"https://192.168.2.88","user":"fixtureUser","password":"testDeviceSecret"}`
	if w := navRequest(a, c, "/api/device-login", strings.Replace(input, "{", `{"mode":"auto",`, 1), ""); w.Code != 409 {
		t.Fatal("stale mode", w.Code)
	}
	if w := navRequest(a, c, "/api/device-login", input, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	raw, e := os.ReadFile(a.fillPath("box"))
	if e != nil || bytes.Contains(raw, []byte("testDeviceSecret")) {
		t.Fatal("device storage")
	}
	for _, path := range []string{"/", "/hub", "/api/config", "/api/config/export", "/api/bookmarks", "/api/diagnostics"} {
		w := navRequest(a, c, path, "", "")
		if strings.Contains(w.Body.String(), "testDeviceSecret") || strings.Contains(w.Body.String(), "fixtureUser") {
			t.Errorf("leak via %s", path)
		}
	}
	if w := securityRequest(a, "POST", "/device-fill", c); w.Code != 403 {
		t.Fatal("fetch", w.Code)
	}
	w := navRequest(a, c, "/device-fill", "id=box", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "testDeviceSecret") || !strings.Contains(w.Body.String(), "</html>") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("fill", w.Code, w.Body.Len())
	}
	var check map[string]any
	if json.Unmarshal(navRequest(a, c, "/api/config", "", "").Body.Bytes(), &check) != nil || check["device_prefill"].(map[string]any)["box"] != true {
		t.Fatal("availability")
	}
	if w := navRequest(a, c, "/device-fill", "id=other", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	s := a.services[0]
	s.URL = "https://192.168.2.89"
	if _, ok := a.savedLogin(s); ok {
		t.Fatal("retargeted credential")
	}
	if e := a.save([]Service{s}); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(a.fillPath("box")); !os.IsNotExist(e) {
		t.Fatal("retired secret file")
	}
	if w := navRequest(a, c, "/device-fill", "id=box", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestCatalogAudienceCacheAndDirectLinks(t *testing.T) {
	a, c := navFixture(t)
	_, rev, _ := a.bookmarks()
	payload := `{"groups":[{"name":"首页"},{"name":"登录区","visibility":"signed"},{"name":"隐藏区","visibility":"hidden"},{"name":"局域网","hub":true,"visibility":"signed"}],"items":[
 {"title":"访客链接","group":"首页","url":"https://guest.example.org/","visibility":"guest"},
 {"title":"私密链接","group":"登录区","url":"https://signed.example.org/"},
 {"title":"不可见链接","group":"隐藏区","url":"https://secret.example.org/"},
 {"title":"仅后台","group":"首页","url":"https://off.example.org/","visibility":"hidden"},
 {"title":"直连内容","group":"局域网","url":"http://192.168.2.4:8123/dashboard?a=1#room"}]}`
	if w := navRequest(a, c, "/api/bookmarks", payload, rev); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	guest := navRequest(a, nil, "/", "", "").Body.String()
	signed := navRequest(a, c, "/", "", "").Body.String()
	if !strings.Contains(guest, "访客链接") || strings.Contains(guest, "登录区") || strings.Contains(guest, "signed.example") || strings.Contains(signed, "访客链接") || !strings.Contains(signed, "私密链接") {
		t.Fatal("audience filter")
	}
	for _, term := range []string{"隐藏区", "不可见链接", "仅后台", "直连内容", "192.168.2.4", "secret.example.org"} {
		if strings.Contains(guest+signed, term) {
			t.Fatalf("unexpected term %s", term)
		}
	}
	if navRequest(a, nil, "/api/direct-links", "", "").Code != 401 || !strings.Contains(navRequest(a, c, "/api/direct-links", "", "").Body.String(), "直连内容") {
		t.Fatal("direct links")
	}
	catalog, rev, err := a.bookmarks()
	if err != nil {
		t.Fatal(err)
	}
	icon := catalog.Items[1].IconKey()
	dir := a.dataPath("site-icons")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	data := []byte("\x89PNG\r\n\x1a\nfixture")
	if e := writePrivate(filepath.Join(dir, icon), data); e != nil {
		t.Fatal(e)
	}
	if w := navRequest(a, nil, "/site-icon/"+icon, "", ""); w.Code != 404 {
		t.Fatal("private icon leaked")
	}
	if w := navRequest(a, c, "/site-icon/"+icon, "", ""); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatal("no cache hit", w.Code)
	}
	if imageType([]byte("<svg onload='alert(1)'/>")) != "" {
		t.Fatal("active image accepted")
	}
	for _, bad := range []string{strings.Replace(payload, `"hub":true`, `"hub":false`, 1), strings.Replace(payload, `"hub":true,"visibility":"signed"`, `"hub":true`, 1), strings.Replace(payload, "https://guest.example.org/", "javascript:alert(1)", 1), strings.Replace(payload, "signed", "unknown", 1)} {
		if w := navRequest(a, c, "/api/bookmarks", bad, rev); w.Code != 400 {
			t.Fatal("unexpected save", w.Code)
		}
	}
	if w := navRequest(a, c, "/api/bookmarks", "[]", rev); w.Code != 409 {
		t.Fatal("legacy editor erased protected settings")
	}
	if w := navRequest(a, c, "/api/bookmarks", `{"groups":[],"items":[]}`, rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, e := os.Stat(filepath.Join(dir, icon)); !os.IsNotExist(e) {
		t.Fatal("stale icon retained")
	}
}

func TestWebKitDeviceFill(t *testing.T) {
	a, c := navFixture(t)
	if w := navRequest(a, c, "/api/device-login", `{"id":"box","url":"https://192.168.2.88","password":"fixture-password"}`, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct {
		ref, dest, mode, site, user string
		want                        int
	}{
		{"/hub", "document", "navigate", "same-origin", "", 200},
		{"/?device=box", "document", "navigate", "same-origin", "", 200},
		{"/?device=other", "document", "navigate", "same-origin", "", 403},
		{"/hub", "document", "navigate", "same-origin", "?0", 403},
		{"/hub", "iframe", "navigate", "same-origin", "", 403},
		{"/hub", "empty", "cors", "same-origin", "", 403},
		{"/hub", "document", "navigate", "cross-site", "", 403},
		{"/hub", "document", "navigate", "", "", 403},
		{"/hub", "", "", "", "", 403},
	} {
		r := httptest.NewRequest("POST", a.origin+"/device-fill", strings.NewReader("id=box"))
		r.AddCookie(c)
		r.Header.Set("Referer", a.origin+tc.ref)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		r.Header.Set("Accept", "text/html,application/xhtml+xml")
		for key, val := range map[string]string{"Dest": tc.dest, "Mode": tc.mode, "Site": tc.site, "User": tc.user} {
			if val != "" {
				r.Header.Set("Sec-Fetch-"+key, val)
			}
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.want || strings.Contains(w.Body.String(), "fixture-password") != (tc.want == 200) {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}
