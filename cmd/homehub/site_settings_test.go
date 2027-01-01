package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSiteBranding(t *testing.T) {
	a, c := navFixture(t)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	input := siteSettings{Title: "Test & Site", HubTitle: "My Hub", Logo: buf.Bytes(), Footer: "<img onerror=foo>", Subtitle: "Demo"}
	raw, _ := json.Marshal(input)
	api := "/api/site-settings"
	for _, body := range []string{"", string(raw)} {
		if w := navRequest(a, nil, api, body, ""); w.Code != 401 {
			t.Fatal("unauthenticated", w.Code)
		}
	}
	if w := navRequest(a, c, api, string(raw), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	page := navRequest(a, nil, "/", "", "").Body.String()
	if !strings.Contains(page, "Test &amp; Site · Demo") || strings.Contains(page, input.Footer) || strings.Contains(page, input.HubTitle) || !strings.Contains(page, "/site-logo") {
		t.Fatal("site template")
	}
	for _, bad := range []string{`{"title":"","hubTitle":"test"}`, `{"title":"A","hubTitle":"B","logo":"YWJj"}`, `{"title":"A","hubTitle":"B","logoURL":"http://192.168.1.2/img"}`} {
		if w := navRequest(a, c, api, bad, ""); w.Code != 400 {
			t.Fatal("invalid accepted", w.Code)
		}
	}
	if w := navRequest(a, c, api, `{"title":"Updated","hubTitle":"Hub"}`, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := navRequest(a, nil, "/site-logo", "", ""); w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), buf.Bytes()) {
		t.Fatal("logo was lost")
	}
	if w := navRequest(a, c, api, `{"title":"Updated","hubTitle":"Hub","removeLogo":true}`, ""); w.Code != 200 || len(a.site().Logo) != 0 {
		t.Fatal("remove")
	}
}

func TestPrivateHubDirectURL(t *testing.T) {
	a, c := navFixture(t)
	const target = "https://private.example.org:8443/path%2Ffile?key=one%2Btwo&sort=desc#destination"
	const payload = `{"groups":[{"name":"private","visibility":"signed","hub":true}],"items":[{"title":"Example","url":"` + target + `","group":"private"}]}`
	_, rev, _ := a.bookmarks()
	if w := navRequest(a, c, "/api/bookmarks", payload, rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/", "/hub", "/api/quick-sites", "/api/config"} {
		if strings.Contains(navRequest(a, c, path, "", "").Body.String(), "private.example.org") {
			t.Fatalf("exposed via %s", path)
		}
	}
	var list []hubSection
	w := navRequest(a, c, "/api/direct-links", "", "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &list) != nil ||
		len(list) != 1 || len(list[0].Items) != 1 || list[0].Items[0].URL != target {
		t.Fatal("missing or rewritten bookmark")
	}
	key := list[0].Items[0].Key
	icon := "/link-icon/" + key
	for _, path := range []string{"/api/direct-links", icon, "/device-icon/box"} {
		if w := navRequest(a, nil, path, "", ""); w.Code != 401 || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "private.example.org") {
			t.Fatal("guest access", path)
		}
	}
	if w := navRequest(a, c, "/go/"+key, "", ""); w.Code != 404 || w.Header().Get("Location") != "" {
		t.Fatal("obsolete redirect still active", w.Code)
	}
	other := loginTestRequest(a, "").Result().Cookies()[0]
	if key == "" || navRequest(a, other, icon, "", "").Code != 404 {
		t.Fatal("icon reference must stay session-bound")
	}
	_, rev, _ = a.bookmarks()
	if w := navRequest(a, c, "/api/bookmarks", strings.Replace(payload, "signed", "hidden", 1), rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := navRequest(a, c, "/api/direct-links", "", ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" ||
		navRequest(a, c, icon, "", "").Code != 404 {
		t.Fatal("hidden bookmark still served")
	}
}

func TestNativeDeviceIcon(t *testing.T) {
	u, _ := url.Parse("https://192.168.2.3/dashboard/")
	targets, _ := iconLinks([]byte(`<link rel=icon href="//bad.example.org/icon.png"><link rel="icon" href="http://192.168.2.3/a.ico"><link rel="shortcut icon" href="images/logo.png?v=1"><link rel=icon href="/bad.js">`), u, false)
	if len(targets) != 1 || targets[0] != "https://192.168.2.3/dashboard/images/logo.png?v=1" {
		t.Fatalf("%v", targets)
	}
	a, c := navFixture(t)
	if w := navRequest(a, c, "/device-icon/not-registered", "", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	key := "dev-" + a.sign("device-icon/v1\x00"+string(fillBinding(a.services[0])))
	data := []byte("\x89PNG\r\n\x1a\n")
	dir := a.dataPath("site-icons")
	os.MkdirAll(dir, 0700)
	if err := writePrivate(filepath.Join(dir, key), data); err != nil {
		t.Fatal(err)
	}
	w := navRequest(a, c, "/device-icon/box", "", "")
	if w.Code != http.StatusOK || !bytes.Equal(data, w.Body.Bytes()) {
		t.Fatal("cache miss")
	}
}

func TestNativeDeviceIconLuCI(t *testing.T) {
	const sample = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 101 101" onload="bad()"><script>bad()</script><image href="http://bad"/><path d="M16.02 0.06C39.01 0.06 62 0.06 84.99 0.06Z" fill="#16181b" stroke="none" fill-rule="evenodd" stroke-width="0.5" stroke-linejoin="round" onclick="bad()"/></svg>`
	mock := ddnsTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "192.168.1.1" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected request")
		}
		status, body := 200, ""
		switch r.URL.Path {
		case "/favicon.ico":
			status = 404
		case "/":
			body = `<meta http-equiv="refresh" content="0; URL=cgi-bin/luci/" />`
		case "/cgi-bin/luci/":
			status = 403
			body = `<link rel="icon" href="/luci-static/vantage/logo.svg" type="image/svg+xml">`
		case "/luci-static/vantage/logo.svg":
			body = sample
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	data := deviceImage(context.Background(), Service{URL: "http://192.168.1.1/"}, mock)
	if !bytes.Contains(data, []byte("#16181b")) || bytes.Contains(data, []byte("bad")) || !bytes.Equal(data, deviceVector(data)) {
		t.Fatalf("bad geometry %s", data)
	}
	if deviceVector([]byte(strings.Replace(sample, "#16181b", "url(//bad)", 1))) != nil {
		t.Fatal("unsafe reference")
	}
	a, c := navFixture(t)
	dir := a.dataPath("site-icons")
	os.MkdirAll(dir, 0700)
	if err := writePrivate(filepath.Join(dir, a.deviceIconKey(a.services[0])), data); err != nil {
		t.Fatal(err)
	}
	w := navRequest(a, c, "/device-icon/box", "", "")
	if w.Header().Get("Content-Type") != "image/svg+xml" || !bytes.Equal(w.Body.Bytes(), data) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatal("SVG cache")
	}
	os.MkdirAll(a.dataPath("device-icons"), 0700)
	ico := []byte("\x00\x00\x01\x00\x01\x00")
	if err := writePrivate(a.dataPath("device-icons/box.ico"), ico); err != nil {
		t.Fatal(err)
	}
	w = navRequest(a, c, "/device-icon/box", "", "")
	if !bytes.Equal(w.Body.Bytes(), ico) {
		t.Fatal("protected panel local icon")
	}
}

func TestSiteLayoutAcrossBrowsers(t *testing.T) {
	a, c := navFixture(t)
	update := func(body string, want int) {
		t.Helper()
		if w := navRequest(a, c, "/api/layout", body, ""); w.Code != want {
			t.Fatalf("layout %d: %s", w.Code, w.Body)
		}
	}
	if w := navRequest(a, nil, "/api/layout", `{"page":"nav","width":85,"card":160}`, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	update(`{"page":"nav","width":85,"card":160}`, 200)
	update(`{"page":"hub","width":70,"card":330}`, 200)
	if a.site().Hub.Columns != 0 || a.site().Nav.Columns != 0 {
		t.Fatal("legacy layout")
	}
	update(`{"page":"hub","width":70,"card":330,"columns":4}`, 200)
	update(`{"page":"nav","width":85,"card":160,"columns":7}`, 200)
	update(`{"page":"nav","width":85,"card":160,"columns":13}`, 400)
	update(`{"page":"hub","width":70,"card":330,"columns":-1}`, 400)
	update(`{"page":"hub","width":0,"card":330}`, 400)
	update(`{"page":"nav","width":100,"card":380}`, 400)
	update(`{"page":"other","width":100,"card":240}`, 400)
	if w := navRequest(a, c, "/api/site-settings", `{"title":"Site","hubTitle":"Desk & Home"}`, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	public := navRequest(a, nil, "/", "", "").Body.String()
	if !strings.Contains(public, "grid-template-columns:repeat(7,minmax(0,1fr))") || !strings.Contains(public, "--nav-width:85%;--nav-card:160px") || strings.Contains(public, "330px;--") {
		t.Fatal("guest layout")
	}
	other := loginTestRequest(a, "").Result().Cookies()[0]
	hub := navRequest(a, other, "/hub", "", "").Body.String()
	if !strings.Contains(hub, "--hub-tracks:repeat(4,minmax(0,1fr))") || !strings.Contains(hub, "--hub-width:70%;--card-width:330px;") || !strings.Contains(hub, "<span>Desk &amp; Home</span>") || strings.Contains(hub, "<!--brand-title-->") {
		t.Fatal("first paint layout or title")
	}
}

func TestQuickSitesVisibility(t *testing.T) {
	a, c := navFixture(t)
	const api = "/api/quick-sites"
	if w := navRequest(a, nil, api, "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	const data = `{"groups":[{"name":"main"},{"name":"personal","hub":true,"visibility":"signed"},{"name":"hide","visibility":"hidden"}],
	"items":[{"group":"main","title":"Public","url":"https://public.example"},
	{"group":"main","title":"Member","url":"https://member.example","visibility":"signed"},
	{"group":"main","title":"Guest","url":"https://guest.example","visibility":"guest"},
	{"group":"main","title":"Hidden","url":"https://item.example","visibility":"hidden"},
	{"group":"hide","title":"Hidden","url":"https://hidden.example"},
	{"group":"personal","title":"Private","url":"http://192.168.1.2/secret"}]}`
	_, rev, _ := a.bookmarks()
	if w := navRequest(a, c, "/api/bookmarks", data, rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	w := navRequest(a, c, api, "", "")
	var sites []bookmark
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(w.Body.Bytes(), &sites) != nil || len(sites) != 2 ||
		sites[0].Title != "Public" || sites[1].Title != "Member" || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("invalid search scope")
	}
}
