package main

import (
	"bytes"
	"io"
	"log"
	"os"
	"time"
)

const diagnosticEventLimit = 500

func (a *App) pruneDiagnostics(now time.Time) {
	if a.file == "" {
		return
	}
	days := a.getRuntimeConfig().LogDays
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	diagMu.Lock()
	defer diagMu.Unlock()
	base := a.dataPath("diagnostics.jsonl")
	for _, path := range []string{base + ".1", base} {
		data, err := readDiagnosticFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				log.Print("HomeHub: unable to read diagnostics for cleanup")
			}
			continue
		}
		var keep bytes.Buffer
		for line := range bytes.SplitSeq(data, []byte{'\n'}) {
			if _, _, ok := validEvent(line, cutoff); ok {
				keep.Write(line)
				keep.WriteByte('\n')
			}
		}
		if !bytes.Equal(data, keep.Bytes()) {
			if err := replaceDiagnostics(path, keep.Bytes()); err != nil {
				log.Print("HomeHub: unable to prune expired diagnostic events")
			}
		}
	}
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
	return writeBytes(path, ".diagnostics-*", data)
}
func (a *App) diagnosticRetentionLoop() {
	a.pruneDiagnostics(time.Now())
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for now := range ticker.C {
		a.pruneDiagnostics(now)
	}
}
