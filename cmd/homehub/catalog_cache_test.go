package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func BenchmarkCachedSiteIcon(b *testing.B) {
	a := &App{file: filepath.Join(b.TempDir(), "services.json")}
	if err := writePrivate(a.dataPath("bookmarks.json"), initialBookmarks); err != nil {
		b.Fatal(err)
	}
	c, _, err := a.bookmarks()
	if err != nil {
		b.Fatal(err)
	}
	key := c.Items[len(c.Items)-1].IconKey()
	if err := os.Mkdir(a.dataPath("site-icons"), 0700); err != nil {
		b.Fatal(err)
	}
	if err := writePrivate(filepath.Join(a.dataPath("site-icons"), key), []byte("\x89PNG\r\n\x1a\n")); err != nil {
		b.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/site-icon/"+key, nil)
	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		a.serveBookmarkIcon(w, r, false)
		if w.Code != 200 || w.Body.Len() == 0 {
			b.Fatal(w.Code)
		}
	}
}

func TestCatalogCacheVisibilityAndRestore(t *testing.T) {
	a := &App{file: filepath.Join(t.TempDir(), "services.json")}
	path := a.dataPath("bookmarks.json")
	set := func(v string) {
		t.Helper()
		raw := `{"groups":[{"name":"news","visibility":"` + v + `"},{"name":"private","visibility":"signed","hub":true}],"items":[{"group":"news","title":"News","url":"https://example.org/"},{"group":"private","title":"Hidden","url":"https://example.com/"}]}`
		if err := writePrivate(path, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(1700000000, 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	set("signed")
	first, err := a.readCatalog()
	if err != nil {
		t.Fatal(err)
	}
	key := first.catalog.Items[0].IconKey()
	if len(first.icons[false]) != 0 || len(first.icons[true]) != 1 || first.icons[true][key].public {
		t.Fatal("signed icon leaked")
	}
	c, _, err := a.bookmarks()
	if err != nil {
		t.Fatal(err)
	}
	c.Groups[0].Visibility = ""
	c.Items[0].Title = "draft"
	cached, err := a.readCatalog()
	if err != nil || cached != first || cached.catalog.Groups[0].Visibility != "signed" || cached.catalog.Items[0].Title != "News" {
		t.Fatal("draft mutated shared catalog")
	}
	set("hidden") // same byte length and timestamp
	for _, signed := range []bool{false, true} {
		w := httptest.NewRecorder()
		a.serveBookmarkIcon(w, httptest.NewRequest("GET", "/site-icon/"+key, nil), signed)
		if w.Code != 404 {
			t.Fatal("stale icon after visibility change", w.Code)
		}
	}
	set("guest")
	g, err := a.readCatalog()
	if err != nil || len(g.icons[true]) != 0 || len(g.icons[false]) != 1 || g.icons[false][key].public {
		t.Fatal("guest-only icon policy")
	}
	if err := writePrivate(path, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.readCatalog(); err == nil {
		t.Fatal("invalid config served from cache")
	}
	set("signed")
	restored, err := a.readCatalog()
	if err != nil || restored.revision != first.revision || len(restored.icons[false]) != 0 {
		t.Fatal("failed restore")
	}
}

func TestParallelCatalogReads(t *testing.T) {
	a := &App{file: filepath.Join(t.TempDir(), "services.json")}
	for i := 0; i < 12; i++ {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			for j := 0; j < 10; j++ {
				c, _, err := a.bookmarks()
				if err != nil {
					t.Fatal(err)
				}
				if c.Items[0].Title == "" {
					t.Fatal("concurrent draft escaped")
				}
				c.Items[0].Title = ""
			}
		})
	}
}

func TestIconSnapshotTracksInlineEditAndRemoval(t *testing.T) {
	a := &App{file: filepath.Join(t.TempDir(), "services.json")}
	path := a.dataPath("bookmarks.json")
	content := func(visibility string) []byte {
		return []byte(`{"groups":[{"name":"test","visibility":"` + visibility + `"}],"items":[{"title":"A","group":"test","url":"https://example.org/"}]}`)
	}
	if err := os.WriteFile(path, content("signed"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := a.readCatalog()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if snap, err := a.catalogFor(true); err != nil || snap != first {
			t.Fatal("unchanged icon burst did not reuse the snapshot")
		}
	}
	time.Sleep(15 * time.Millisecond)
	if err := os.WriteFile(path, content("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if next, err := a.catalogFor(true); err != nil || next == first || len(next.icons[true]) != 0 {
		t.Fatal("stale visibility after in-place edit")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if next, err := a.catalogFor(true); err != nil || next.revision != contentRevision(initialBookmarks) {
		t.Fatal("failed to restore built-in catalog")
	}
}
