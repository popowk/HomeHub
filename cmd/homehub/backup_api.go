package main

import (
	"encoding/json"
	"net/http"
	"regexp"
)

var backupNameRE = regexp.MustCompile("^\\d{8}T\\d{6}\\.\\d{9}-services\\.json$")

type backupInfo struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	Size      int64  `json:"size"`
}

func (a *App) listBackups(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	// Keep the old response shape for clients using the device-only API.
	entries, e := a.snapshots("services")
	if e != nil {
		http.Error(w, "Unable to list backups", 500)
		return
	}
	out := make([]backupInfo, 0, len(entries))
	for _, entry := range entries {
		if backupNameRE.MatchString(entry.ID) && entry.Size <= 128<<10 {
			out = append(out, backupInfo{entry.ID, entry.Created, entry.Size})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
func (a *App) readBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	id := r.URL.Query().Get("id")
	if !backupNameRE.MatchString(id) {
		http.Error(w, "Invalid backup ID", 400)
		return
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	data, e := a.readSnapshot("services", id)
	if e != nil || len(data) > 128<<10 {
		http.NotFound(w, r)
		return
	}
	var ss []Service
	if json.Unmarshal(data, &ss) != nil || ss == nil || validate(ss) != nil {
		http.Error(w, "Invalid backup", 422)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ss)
}
