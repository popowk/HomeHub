package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiagnosticFeed(t *testing.T) {
	a := &App{file: filepath.Join(t.TempDir(), "services.json")}
	type page struct {
		Events []Event
		Cursor string
		Keep   int
	}
	read := func(cursor string) page {
		w := httptest.NewRecorder()
		a.diagnostics(w, httptest.NewRequest("GET", "/api/diagnostics?cursor="+cursor, nil))
		var p page
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Cursor == "" || p.Events == nil {
			t.Fatal(w.Code, w.Body.String())
		}
		return p
	}
	empty := read("")
	a.event("first", "", 200, 0, "")
	first := read(empty.Cursor)
	if len(first.Events) != 1 || first.Keep != 0 {
		t.Fatal(first)
	}
	if idle := read(first.Cursor); len(idle.Events) != 0 || idle.Keep != 1 || idle.Cursor != first.Cursor {
		t.Fatal(idle)
	}
	a.event("second", "", 201, 0, "")
	second := read(first.Cursor)
	if len(second.Events) != 1 || second.Events[0].Kind != "second" || second.Keep != 1 {
		t.Fatal(second)
	}
	for i := 0; i < 499; i++ {
		a.event("tail", "", 200, 0, "")
	}
	tail := read(second.Cursor)
	if tail.Keep != 1 || len(tail.Events) != 499 || len(read("bad").Events) != 500 {
		t.Fatal("window drift")
	}
	base := a.dataPath("diagnostics.jsonl")
	if err := os.Rename(base, base+".1"); err != nil {
		t.Fatal(err)
	}
	a.event("rotated", "", 200, 0, "")
	rotated := read(tail.Cursor)
	if rotated.Keep != 0 || len(rotated.Events) != 500 || rotated.Events[499].Kind != "rotated" {
		t.Fatal("rotation")
	}
	if err := os.Remove(base + ".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(base); err != nil {
		t.Fatal(err)
	}
	if gone := read(rotated.Cursor); gone.Keep != 0 || len(gone.Events) != 0 || gone.Cursor == rotated.Cursor {
		t.Fatal(gone)
	}
}

func TestDiagnosticFeedExpiry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	now := time.Now().UTC()
	data, _ := json.Marshal(Event{Time: now.Format(time.RFC3339Nano), Kind: "expires"})
	if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	var d diagnosticFeed
	if err := d.refresh(path, 1, now); err != nil || len(d.events) != 1 {
		t.Fatal(err)
	}
	if err := d.refresh(path, 1, now.Add(24*time.Hour)); err != nil || len(d.events) != 0 {
		t.Fatal("expired log retained", err)
	}
}

func BenchmarkIdleLogPage(b *testing.B) {
	a := &App{file: filepath.Join(b.TempDir(), "services.json")}
	for i := 0; i < 2400; i++ {
		a.event("fixture", "sample", 200, time.Second, "sample")
	}
	_, cursor, _ := a.logPage("")
	b.ReportAllocs()
	for b.Loop() {
		if events, _, keep := a.logPage(cursor); len(events) != 0 || keep != 500 {
			b.Fatal(keep)
		}
	}
}
