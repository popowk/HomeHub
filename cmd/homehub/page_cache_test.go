package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPageCacheAudienceAndChanges(t *testing.T) {
	a, c := navFixture(t)
	get := func(path string, signed bool, encoding string) string {
		r := httptest.NewRequest("GET", a.origin+path, nil)
		r.Header.Set("Accept-Encoding", encoding)
		if signed {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
			t.Fatalf("%s %d %v", path, w.Code, w.Header())
		}
		if encoding != "br, gzip" {
			if w.Header().Get("Content-Encoding") != "" {
				t.Fatal("unexpected compression")
			}
			return w.Body.String()
		}
		if w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatal("no compression")
		}
		n := w.Body.Len()
		z, e := gzip.NewReader(w.Body)
		if e != nil {
			t.Fatal(e)
		}
		defer z.Close()
		b, e := io.ReadAll(z)
		if e != nil || len(b) <= n {
			t.Fatal(e, n, len(b))
		}
		t.Logf("%s %d -> %d bytes", path, len(b), n)
		return string(b)
	}
	const raw = `{"groups":[{"name":"Search"}],"items":[{"group":"Search","title":"MemberOnly","url":"https://example.org/m","visibility":"signed"},{"group":"Search","title":"GuestOnly","url":"https://example.org/g","visibility":"guest"}]}`
	save := func(file, data string) {
		if e := os.WriteFile(a.dataPath(file), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	save("bookmarks.json", raw)
	for _, signed := range []bool{true, false, true, false} {
		page := get("/", signed, "br, gzip")
		if strings.Contains(page, "MemberOnly") != signed || strings.Contains(page, "GuestOnly") == signed || page != get("/", signed, "gzip;q=0") {
			t.Fatal("audience or encoding mismatch")
		}
	}
	save("bookmarks.json", strings.Replace(raw, "GuestOnly", "GuestEdit", 1))
	if !strings.Contains(get("/", false, "br, gzip"), "GuestEdit") {
		t.Fatal("stale bookmarks")
	}
	before := get("/hub", true, "br, gzip")
	if before != get("/hub", true, "identity") {
		t.Fatal("hub body mismatch")
	}
	save("site.json", `{"title":"NavEdit","hubTitle":"HubEdit"}`)
	if !strings.Contains(get("/", false, "br, gzip"), "NavEdit") || !strings.Contains(get("/hub", true, "br, gzip"), "HubEdit") {
		t.Fatal("stale site")
	}
	if w := navRequest(a, nil, "/hub", "", ""); w.Code != 303 || bytes.Contains(w.Body.Bytes(), []byte("HubEdit")) {
		t.Fatal("guest accessed cached hub")
	}
}
