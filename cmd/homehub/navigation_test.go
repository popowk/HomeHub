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
	items, rev, e := a.bookmarks()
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
	if w := navRequest(a, c, "/hub", "", ""); !strings.Contains(w.Body.String(), "manageBookmarks") {
		t.Fatal("missing editor")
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

func TestDeviceLoginBoundary(t *testing.T) {
	a, c := navFixture(t)
	input := `{"id":"box","url":"https://192.168.2.88","user":"fixtureUser","password":"testDeviceSecret"}`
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
