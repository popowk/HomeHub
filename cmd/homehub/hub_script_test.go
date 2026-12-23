package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestHubBundleIsolation(t *testing.T) {
	a, c := navFixture(t)
	site := siteSettings{Title: "Nav title", HubTitle: "Private hub title", Logo: []byte("\x89PNG\r\n\x1a\nfixture")}
	data, _ := json.Marshal(site)
	if err := os.WriteFile(a.dataPath("site.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder { return navRequest(a, c, path, "", "") }
	hub := get("/hub")
	page := hub.Body.String()
	src := hubScript.path
	if hub.Code != 200 || hub.Header().Get("Cache-Control") != "no-store" || strings.Contains(page, "function paintStatus(") || !strings.Contains(page, site.HubTitle) || !strings.Contains(page, site.LogoPath()) || strings.Count(page, src) != 1 || !strings.Contains(page, "initialHubConfig") {
		t.Fatal("invalid hub shell")
	}
	if w := navRequest(a, nil, src, "", ""); w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("anonymous script access")
	}
	if w := navRequest(a, c, src, "{}", ""); w.Code != 405 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("unexpected script write")
	}
	js := get(src)
	digest := sha256.Sum256(js.Body.Bytes())
	if js.Code != 200 || src != "/api/ui/"+hex.EncodeToString(digest[:])+".js" || !strings.Contains(page, "sha256-"+base64.StdEncoding.EncodeToString(digest[:])) || !strings.Contains(js.Header().Get("Cache-Control"), "immutable") || !strings.Contains(js.Body.String(), "function paintStatus(") || strings.Contains(js.Body.String(), site.HubTitle) || strings.Contains(js.Body.String(), c.Value) {
		t.Fatal("bundle mismatch")
	}
	req := httptest.NewRequest("GET", a.origin+src, nil)
	req.AddCookie(c)
	req.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	z, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	raw, err := io.ReadAll(z)
	if err != nil || !bytes.Equal(raw, js.Body.Bytes()) {
		t.Fatal("compressed asset mismatch")
	}
	if w := get("/"); !strings.Contains(w.Body.String(), site.LogoPath()) || strings.Contains(w.Body.String(), src) {
		t.Fatal("unexpected navigation assets")
	}
	if w := get(site.LogoPath()); w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("versioned logo not cached")
	}
	if w := get("/site-logo?v=old"); w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("obsolete logo cached")
	}
}
