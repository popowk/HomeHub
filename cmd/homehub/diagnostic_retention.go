package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

const diagnosticEventLimit = 500

// Readers enforce the cutoff even between scheduled cleanups. Both files are
// bounded, so pruning can replace each file atomically under the rotation lock.
func (a *App) scanDiagnostics(now time.Time, prune bool) []Event {
	events := []Event{}
	if a.file == "" {
		return events
	}
	days := a.getRuntimeConfig().LogDays
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	diagMu.Lock()
	defer diagMu.Unlock()
	base := filepath.Join(filepath.Dir(a.file), "diagnostics.jsonl")
	for _, path := range []string{base + ".1", base} {
		data, err := readDiagnosticFile(path)
		if err != nil {
			if prune && !os.IsNotExist(err) {
				log.Print("HomeHub: unable to read diagnostics for cleanup")
			}
			continue
		}
		var keep bytes.Buffer
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			var e Event
			if len(line) == 0 || json.Unmarshal(line, &e) != nil || e.Kind == "" {
				continue
			}
			ts, err := time.Parse(time.RFC3339Nano, e.Time)
			if err != nil || !ts.After(cutoff) {
				continue
			}
			if prune {
				keep.Write(line)
				keep.WriteByte('\n')
			} else {
				events = append(events, e)
			}
		}
		if prune && !bytes.Equal(data, keep.Bytes()) {
			if err := replaceDiagnostics(path, keep.Bytes()); err != nil {
				log.Print("HomeHub: unable to prune expired diagnostic events")
			}
		}
	}
	if len(events) > diagnosticEventLimit {
		events = events[len(events)-diagnosticEventLimit:]
	}
	return events
}

func readDiagnosticFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, diagLimit))
}
func replaceDiagnostics(path string, data []byte) error {
	if len(data) == 0 {
		return os.Remove(path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".diagnostics-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func (a *App) recentEvents() []Event          { return a.scanDiagnostics(time.Now(), false) }
func (a *App) pruneDiagnostics(now time.Time) { a.scanDiagnostics(now, true) }
func (a *App) diagnosticRetentionLoop() {
	a.pruneDiagnostics(time.Now())
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for now := range ticker.C {
		a.pruneDiagnostics(now)
	}
}
