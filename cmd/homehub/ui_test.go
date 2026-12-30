package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHubAssetsAndGroupSymbols(t *testing.T) {
	if strings.Contains(index, "/*ui/") || !strings.Contains(index, "function paintStatus(") || !strings.Contains(index, ".card-target:after") {
		t.Fatal("incomplete hub page")
	}
	c, e := parseCatalog([]byte(`{"groups":[{"name":"AI工具"},{"name":"图标","icon":"⭐"}],"items":[{"group":"图标","title":"test","url":"https://example.org"},{"group":"AI工具","title":"other","url":"https://example.com"}]}`))
	if e != nil {
		t.Fatal(e)
	}
	c.Groups[0], c.Groups[1] = c.Groups[1], c.Groups[0]
	groups, _ := c.sections(false)
	if len(groups) != 2 || groups[0].Icon != "⭐" || groups[1].Symbol() != 3 {
		t.Fatal(groups)
	}
	if _, e := parseCatalog([]byte(`{"groups":[{"name":"x","icon":"abcdx"}],"items":[]}`)); e == nil {
		t.Fatal("oversized symbol")
	}
}

func TestBackupNextRun(t *testing.T) {
	p := defaultBackups()
	monday := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	if p.nextRun(monday, "") != "pending" || p.nextRun(monday, "2026-12-21") != "2026-12-22T08:00:00+08:00" {
		t.Fatal("daily")
	}
	p.Frequency = "weekly"
	if p.nextRun(monday, "2026-12-21") != "2026-12-28T08:00:00+08:00" || p.nextRun(monday.Add(-2*time.Hour), "") != "2026-12-21T08:00:00+08:00" {
		t.Fatal("Monday boundary")
	}
	p.Frequency = "off"
	if p.nextRun(monday, "") != "" {
		t.Fatal("disabled")
	}
}

func TestIconRefreshFallback(t *testing.T) {
	a, _ := navFixture(t)
	const key = "example"
	path := filepath.Join(a.dataPath("site-icons"), key)
	calls := 0
	const png = "\x89PNG\r\n\x1a\nfixture"
	get := func(result string) string {
		w := httptest.NewRecorder()
		a.cachedIcon(w, httptest.NewRequest("GET", "http://hub/site-icon/example", nil), key, func(context.Context) []byte { calls++; return []byte(result) })
		return w.Body.String()
	}
	if get("") != "" || get(png) != "" || calls != 1 {
		t.Fatal("empty response should be temporarily cached")
	}
	if err := writePrivate(path, []byte("invalid")); err != nil {
		t.Fatal(err)
	}
	if get(png) != png || calls != 2 {
		t.Fatal("invalid cache did not recover")
	}
	backdate := func(age time.Duration) {
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	backdate(iconLifetime + time.Second)
	if get("") != png || get("") != png || calls != 3 {
		t.Fatal("failed refresh should preserve icon and back off")
	}
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) < iconLifetime-iconRetry-time.Second {
		t.Fatal("failure deferred retry for a full week")
	}
	backdate(iconLifetime + time.Second)
	if get(png+"2") != png+"2" || calls != 4 {
		t.Fatal("no retry")
	}
}

func TestIconCoalescingAndRevalidation(t *testing.T) {
	a, _ := navFixture(t)
	const png = "\x89PNG\r\n\x1a\nfixture"
	var calls atomic.Int32
	var arrivals sync.WaitGroup
	for range 10 {
		arrivals.Add(1)
		go func() {
			defer arrivals.Done()
			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "http://hub/site-icon/fixture", nil)
			a.cachedIcon(w, req, "fixture", func(context.Context) []byte {
				calls.Add(1)
				return []byte(png)
			})
			if w.Body.String() != png {
				t.Error("unexpected icon")
			}
		}()
	}
	arrivals.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate icon fetch", calls.Load())
	}

	c, _, err := a.bookmarks()
	if err != nil {
		t.Fatal(err)
	}
	groups, _ := c.sections(false)
	key := groups[0].Items[0].IconKey()
	if e := writePrivate(filepath.Join(a.dataPath("site-icons"), key), []byte(png)); e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("GET", "https://hub.local/site-icon/"+key, nil)
	w := httptest.NewRecorder()
	a.serveBookmarkIcon(w, req, false)
	if w.Header().Get("Cache-Control") != "private, max-age=1800" || w.Header().Get("ETag") == "" || w.Body.String() != png {
		t.Fatal("missing public validator")
	}
	req.Header.Set("If-None-Match", w.Header().Get("ETag"))
	w = httptest.NewRecorder()
	a.serveBookmarkIcon(w, req, false)
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("revalidation", w.Code)
	}
}
