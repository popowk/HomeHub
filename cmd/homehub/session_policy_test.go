package main

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionPolicyLifetime(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOMEHUB_PERSIST_SESSIONS", "1")
	if err := os.Mkdir(filepath.Join(dir, "update"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update", "session-capable"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	boot := func() *App {
		a := &App{file: filepath.Join(dir, "services.json"), origin: "https://hub.local", secure: true, password: sha256.Sum256([]byte("a-long-test-password"))}
		if err := a.initSessionState(); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := boot()
	login := func(hours int) *http.Cookie {
		w := loginTestRequest(a, "")
		if w.Code != 303 {
			t.Fatal(w.Code)
		}
		c := w.Result().Cookies()[0]
		remaining := time.Until(c.Expires)
		want := time.Duration(hours) * time.Hour
		if remaining > want || remaining < want-5*time.Second || c.MaxAge != hours*3600 || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
			t.Fatal("unexpected cookie lifetime or flags", hours)
		}
		return c
	}
	c := login(12)
	const path = "/api/security/session"
	const full = `{"hours":720}`
	if navRequest(a, nil, path, full, "").Code != 401 {
		t.Fatal("guest changed policy")
	}
	if navRequest(a, c, path, "", "").Code != 405 {
		t.Fatal("GET changed policy")
	}
	req := httptest.NewRequest("POST", a.origin+path, strings.NewReader(full))
	req.AddCookie(c)
	req.Header.Set("Origin", "https://elsewhere.example")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("cross-origin write", w.Code)
	}
	for _, bad := range []string{`{}`, `{"hours":0}`, `{"hours":721}`, `{"hours":1.5}`, `{"hours":-1}`, `{"hours":3,"admin":1}`, full + "{}"} {
		if w := navRequest(a, c, path, bad, ""); w.Code != 400 {
			t.Fatal(bad, w.Code)
		}
	}
	if a.sessionLifetime() != 12*time.Hour {
		t.Fatal("unexpected change")
	}
	if w := navRequest(a, c, path, full, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	a = boot()
	if w := navRequest(a, c, "/api/security", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"session_lifetime_hours":720`) {
		t.Fatal("policy or original login lost")
	}
	long := login(720)
	a = boot()
	if w := navRequest(a, long, path, `{"hours":1}`, ""); w.Code != 200 {
		t.Fatal("30-day login lost", w.Code)
	}
	login(1)
	if w := navRequest(a, long, "/api/security/logout-all", "{}", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	a = boot()
	if navRequest(a, long, "/api/security", "", "").Code != 401 {
		t.Fatal("revoked login survived restart")
	}
	login(1)
}

func TestHubFirstView(t *testing.T) {
	a, c := navFixture(t)
	payload := `{"groups":[{"name":"Private","visibility":"signed","hub":true}],"items":[{"title":"My link","group":"Private","url":"https://private.example.org/path?secret=one"}]}`
	_, rev, _ := a.bookmarks()
	if w := navRequest(a, c, "/api/bookmarks", payload, rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	r := httptest.NewRequest("GET", a.origin+"/api/config", nil)
	r.Header.Set("Origin", a.origin)
	r.Header.Set("X-HomeHub-View", "hub")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("anonymous access")
	}
	a.runtimeConfig = defaultRuntime()
	a.runtimeConfig.VerboseProxy = true
	a.runtimeReady = true
	r.AddCookie(c)
	w = httptest.NewRecorder()
	a.ServeHTTP(w, r)
	var data struct {
		Verbose bool                    `json:"verbose_proxy"`
		Links   []hubSection            `json:"direct_links"`
		Status  []serviceState          `json:"device_status"`
		Metrics map[string]DeviceMetric `json:"device_metrics"`
	}
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private.example.org") || json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Links) != 1 || len(data.Links[0].Items) != 1 || data.Metrics == nil || len(data.Status) != 1 || data.Status[0].ID != "box" {
		t.Fatal("bad initial snapshot", w.Code)
	}
	if !data.Verbose || strings.Contains(w.Body.String(), `"log_days"`) || strings.Contains(w.Body.String(), `"monitor_seconds"`) {
		t.Fatal("hub must include only the log capture flag from runtime settings")
	}
	if w := navRequest(a, c, "/go/"+data.Links[0].Items[0].Key, "", ""); w.Code != 302 {
		t.Fatal("invalid link", w.Code)
	}
	if w := navRequest(a, c, "/api/config", "", ""); strings.Contains(w.Body.String(), "direct_links") || strings.Contains(w.Body.String(), "verbose_proxy") {
		t.Fatal("unrequested private metadata")
	}
}
