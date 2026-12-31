package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigResponseCompression(t *testing.T) {
	a, cookie := navFixture(t)
	catalog := bookmarkCatalog{Groups: []bookmarkGroup{{Name: "Private", Visibility: "signed", Hub: true}}}
	for i := 0; i < 100; i++ {
		catalog.Items = append(catalog.Items, bookmark{
			Title: fmt.Sprintf("Bookmark %d", i), Group: "Private",
			URL: fmt.Sprintf("http://192.168.2.123/item/%d", i), Note: "secret annotation",
		})
	}
	raw, _ := json.Marshal(catalog)
	if err := writePrivate(a.dataPath("bookmarks.json"), raw); err != nil {
		t.Fatal(err)
	}
	get := func(enc string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", a.origin+"/api/config", nil)
		r.Header.Set("Origin", a.origin)
		r.Header.Set("X-HomeHub-View", "hub")
		r.Header.Set("Accept-Encoding", enc)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
			t.Fatalf("unexpected headers: %d %v", w.Code, w.Header())
		}
		return w
	}
	uncompressed := get("gzip;q=0")
	packed := get("br, gzip")
	if uncompressed.Header().Get("Content-Encoding") != "" || packed.Header().Get("Content-Encoding") != "gzip" || packed.Body.Len() >= uncompressed.Body.Len() {
		t.Fatalf("unexpected sizes %d, %d", uncompressed.Body.Len(), packed.Body.Len())
	}
	if packed.Header().Get(serviceRevisionHeader) != uncompressed.Header().Get(serviceRevisionHeader) {
		t.Fatal("lost service revision")
	}
	z, err := gzip.NewReader(packed.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	plain, err := io.ReadAll(z)
	if err != nil || !json.Valid(plain) || !bytes.Contains(plain, []byte("Bookmark 99")) || bytes.Contains(plain, []byte("secret annotation")) || bytes.Contains(plain, []byte("192.168.2.123")) {
		t.Fatal("invalid or unsafe snapshot")
	}
	for _, n := range []int{48, 8200, 16500} {
		expected := bytes.Repeat([]byte("x"), n)
		r := httptest.NewRequest("GET", "/api/config", nil)
		r.Header.Set("X-HomeHub-View", "hub")
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		writeConfigResponse(w, r, expected)
		if n < 2048 {
			if !bytes.Equal(w.Body.Bytes(), expected) || w.Header().Get("Content-Encoding") != "" {
				t.Fatal("small response was compressed")
			}
			continue
		}
		reader, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		actual, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || !bytes.Equal(actual, expected) {
			t.Fatal("reused gzip writer produced a different response")
		}
	}
}

func TestLazyHubResources(t *testing.T) {
	shell, admin := hubScript.shell, string(hubModules["admin"].source)
	if strings.Index(shell, hubScript.path) < 0 || strings.Index(shell, hubScript.path) > strings.Index(shell, "<style>") {
		t.Fatal("late script discovery")
	}
	for _, s := range []string{"adminFragment0", "adminStyle", "widgetStyle", "toolStyle", "/*hub-layout*/"} {
		if !strings.Contains(shell, s) {
			t.Fatal("missing shell placeholder", s)
		}
	}
	for _, s := range []string{"cardEditor", "backupPage", "dayPreview", "bookEditor", "importPanel", ".catalog-actions"} {
		if strings.Contains(shell, "id=\""+s+"\"") || !strings.Contains(admin, s) {
			t.Fatal("unexpected settings markup", s)
		}
	}
	if strings.Contains(shell, "<!--admin-fragment-->") || !strings.Contains(index, "id=\"cardEditor\"") || strings.Contains(admin, "<!--brand-title-->") {
		t.Fatal("invalid markup split")
	}
}
