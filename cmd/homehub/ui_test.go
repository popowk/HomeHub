package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	groups := c.sections(false, false)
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
