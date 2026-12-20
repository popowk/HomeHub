package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogRetention(t *testing.T) {
	dir := t.TempDir()
	a := &App{file: filepath.Join(dir, "services.json"), origin: "http://hub"}
	// Legacy configs have no expiration field.
	if err := os.WriteFile(a.runtimePath(), []byte(`{"monitor_enabled":true,"monitor_seconds":60,"verbose_proxy":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.loadRuntime(); err != nil || a.getRuntimeConfig().LogDays != 7 {
		t.Fatal(err, a.getRuntimeConfig())
	}
	now := time.Now().UTC()
	base := filepath.Join(dir, "diagnostics.jsonl")
	event := func(kind string, age int) []byte {
		b, _ := json.Marshal(Event{Time: now.Add(-time.Duration(age) * 24 * time.Hour).Format(time.RFC3339Nano), Kind: kind})
		return append(b, '\n')
	}
	for _, path := range []string{base + ".1", base} {
		data := bytes.Join([][]byte{event("old", 8), event("boundary", 7), event("middle", 2), event("recent", 0)}, nil)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := a.recentEvents(); len(got) != 4 {
		t.Fatal(got)
	}
	for _, endpoint := range []string{"/api/diagnostics", "/api/diagnostics.zip"} {
		w := httptest.NewRecorder()
		a.diagnostics(w, httptest.NewRequest("GET", endpoint, nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		if endpoint == "/api/diagnostics" && strings.Contains(w.Body.String(), `"kind":"old"`) {
			t.Fatal("expired event visible")
		}
	}
	a.pruneDiagnostics(now)
	for _, path := range []string{base + ".1", base} {
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, append(event("middle", 2), event("recent", 0)...)) {
			t.Fatal(err, string(data))
		}
	}
	save := func(extra string) int {
		r := httptest.NewRequest("POST", "http://hub/api/runtime", strings.NewReader(`{"monitor_enabled":true,"monitor_seconds":60,"verbose_proxy":true`+extra+`}`))
		r.Header.Set("Origin", "http://hub")
		w := httptest.NewRecorder()
		a.runtimeSettings(w, r)
		return w.Code
	}
	for _, bad := range []string{"0", "31", "-1", "1.5"} {
		if save(`,"log_days":`+bad) != 400 {
			t.Fatal(bad)
		}
	}
	if save(`,"log_days":1`) != 200 || save("") != 200 {
		t.Fatal("save")
	}
	b := &App{file: a.file}
	if err := b.loadRuntime(); err != nil || b.getRuntimeConfig().LogDays != 1 || !b.getRuntimeConfig().VerboseProxy {
		t.Fatal(err, b.getRuntimeConfig())
	}
	for _, path := range []string{base + ".1", base} {
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("middle")) || !bytes.Contains(data, []byte("recent")) {
			t.Fatal(err, string(data))
		}
	}
	b.pruneDiagnostics(now.Add(48 * time.Hour))
	for _, path := range []string{base + ".1", base} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal(path, err)
		}
	}
	b.event("too_big", "", 0, 0, strings.Repeat("x", diagLimit))
	if len(b.recentEvents()) != 0 {
		t.Fatal("oversize record")
	}
	if save(`,"log_days":30`) != 200 {
		t.Fatal("maximum retention rejected")
	}
}
