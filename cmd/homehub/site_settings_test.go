package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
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

func TestPrivateHubRedirect(t *testing.T) {
	a, c := navFixture(t)
	const secret = "https://private.example.org/path?key=sensitive#destination"
	const payload = `{"groups":[{"name":"private","visibility":"signed","hub":true}],"items":[{"title":"Example","url":"` + secret + `","group":"private"}]}`
	_, rev, _ := a.bookmarks()
	if w := navRequest(a, c, "/api/bookmarks", payload, rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/", "/hub", "/api/direct-links", "/api/config"} {
		if strings.Contains(navRequest(a, c, path, "", "").Body.String(), "private.example.org") {
			t.Fatalf("exposed via %s", path)
		}
	}
	var list []hubSection
	if err := json.Unmarshal(navRequest(a, c, "/api/direct-links", "", "").Body.Bytes(), &list); err != nil || len(list) != 1 || len(list[0].Items) != 1 {
		t.Fatal("missing links")
	}
	key := list[0].Items[0].Key
	jump := "/go/" + key
	for _, p := range []string{jump, "/link-icon/" + key, "/device-icon/box"} {
		if w := navRequest(a, nil, p, "", ""); w.Code != 401 || w.Header().Get("Location") != "" {
			t.Fatal("guest access", p)
		}
	}
	if w := navRequest(a, c, jump, "", ""); w.Code != 302 || w.Header().Get("Location") != secret || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "no-store" || w.Body.Len() != 0 {
		t.Fatal("jump", w.Code)
	}
	other := loginTestRequest(a, "").Result().Cookies()[0]
	if w := navRequest(a, other, jump, "", ""); w.Code == 302 {
		t.Fatal("cross session")
	}
	_, rev, _ = a.bookmarks()
	if w := navRequest(a, c, "/api/bookmarks", strings.Replace(payload, "signed", "hidden", 1), rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := navRequest(a, c, jump, "", ""); w.Code != 404 {
		t.Fatal("stale route")
	}
}

func TestNativeDeviceIcon(t *testing.T) {
	u, _ := url.Parse("https://192.168.2.3/dashboard/")
	targets := declaredIcons([]byte(`<link rel=icon href="//bad.example.org/icon.png"><link rel="icon" href="http://192.168.2.3/a.ico"><link rel="shortcut icon" href="images/logo.png?v=1"><link rel=icon href="/bad.js">`), u)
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
