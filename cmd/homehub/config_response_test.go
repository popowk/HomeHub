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
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range [][]byte{plain, uncompressed.Body.Bytes()} {
		var view struct {
			Links []hubSection `json:"direct_links"`
		}
		if json.Unmarshal(body, &view) != nil || len(view.Links) != 1 || len(view.Links[0].Items) != len(catalog.Items) || bytes.Contains(body, []byte("secret annotation")) {
			t.Fatal("incomplete snapshot or private note exposed")
		}
		for i, link := range view.Links[0].Items {
			b := catalog.Items[i]
			if link.URL != b.URL || link.Title != b.Title || !link.HasNote {
				t.Fatalf("unexpected bookmark at index %d", i)
			}
		}
	}
	for _, n := range []int{48, 8200, 16500} {
		expected := bytes.Repeat([]byte("x"), n)
		r := httptest.NewRequest("GET", "/api/config", nil)
		r.Header.Set("X-HomeHub-View", "hub")
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		writeHubResponse(w, r, expected)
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

func TestHubStatusRevalidation(t *testing.T) {
	a, cookie := navFixture(t)
	for i := 1; i < 64; i++ {
		a.services = append(a.services, Service{ID: fmt.Sprintf("test%d", i)})
	}
	get := func(tag, encoding, view string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", a.origin+"/api/status", nil)
		r.AddCookie(cookie)
		r.Header.Set("X-HomeHub-View", view)
		r.Header.Set("If-None-Match", tag)
		r.Header.Set("Accept-Encoding", encoding)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	raw := get("", "", "hub")
	tag := raw.Header().Get("ETag")
	packed := get("", "gzip", "hub")
	if raw.Code != 200 || tag == "" || packed.Header().Get("ETag") != tag ||
		packed.Header().Get("Content-Encoding") != "gzip" || packed.Body.Len() >= raw.Body.Len() {
		t.Fatalf("bad snapshots: %d %d", raw.Body.Len(), packed.Body.Len())
	}
	t.Logf("64 devices: %d bytes plain, %d gzip", raw.Body.Len(), packed.Body.Len())
	z, err := gzip.NewReader(packed.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	body, err := io.ReadAll(z)
	if err != nil || !bytes.Equal(body, raw.Body.Bytes()) {
		t.Fatal("status changed during compression")
	}
	w := get(tag, "gzip", "hub")
	if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != tag || w.Header().Get("Cache-Control") != "no-store" ||
		w.Header().Get("Content-Encoding") != "" || !strings.Contains(w.Header().Get("Vary"), "X-HomeHub-View") {
		t.Fatalf("invalid revalidation: %d %v", w.Code, w.Header())
	}
	legacy := get(tag, "gzip", "")
	var rows []serviceState
	if legacy.Code != 200 || json.Unmarshal(legacy.Body.Bytes(), &rows) != nil || len(rows) != 64 {
		t.Fatal("legacy status must remain an array")
	}
	a.metrics = &DeviceMetrics{targets: map[string]string{"box": "http://metrics.invalid"}}
	w = get(tag, "", "hub")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "pending") || w.Header().Get("ETag") == tag {
		t.Fatal("metrics-only change was missed")
	}
	a.services = a.services[:1]
	if w = get(w.Header().Get("ETag"), "gzip", "hub"); w.Code != 200 || w.Header().Get("Content-Encoding") != "" {
		t.Fatal("device change was missed or small reply compressed")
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
