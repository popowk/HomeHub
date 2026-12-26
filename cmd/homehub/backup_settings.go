package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

var backupZone = time.FixedZone("UTC+8", 8*3600)

type backupSettings struct {
	Frequency string `json:"frequency"`
	Clock     string `json:"clock"`
	Automatic int    `json:"automatic"`
	Manual    int    `json:"manual"`
	Changes   int    `json:"changes"`
	Devices   int    `json:"devices"`
}

func defaultBackups() backupSettings {
	return backupSettings{"daily", "08:00", 7, 5, 15, 5}
}

func (p backupSettings) valid() bool {
	if p.Frequency != "daily" && p.Frequency != "weekly" && p.Frequency != "off" {
		return false
	}
	t, err := time.Parse("15:04", p.Clock)
	if err != nil || t.Format("15:04") != p.Clock {
		return false
	}
	for _, n := range []int{p.Automatic, p.Manual, p.Changes, p.Devices} {
		if n < 1 || n > 60 {
			return false
		}
	}
	return true
}

// The settings file is replaced atomically. Snapshot writers read it without
// taking the scheduler lock while they hold their own section lock.
func (a *App) backupPolicy() (backupSettings, error) {
	b, err := os.ReadFile(a.dataPath("backup-settings.json"))
	if os.IsNotExist(err) {
		return defaultBackups(), nil
	}
	var p backupSettings
	if err != nil || json.Unmarshal(b, &p) != nil || !p.valid() {
		return p, badSnapshot
	}
	return p, nil
}

func (p backupSettings) revision() string {
	b, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Only today's completed marker suppresses a run. If a run is overdue,
// the scheduler will catch up on its next tick instead of skipping a day.
func (p backupSettings) nextRun(now time.Time, last string) string {
	if p.Frequency == "off" {
		return ""
	}
	local := now.In(backupZone)
	clock, _ := time.Parse("15:04", p.Clock)
	next := time.Date(local.Year(), local.Month(), local.Day(), clock.Hour(), clock.Minute(), 0, 0, backupZone)
	if last == local.Format(time.DateOnly) {
		next = next.AddDate(0, 0, 1)
	}
	if p.Frequency == "weekly" {
		next = next.AddDate(0, 0, (8-int(next.Weekday()))%7)
	}
	if next.Before(local) {
		return "pending"
	}
	return next.Format(time.RFC3339)
}

func (a *App) backupSettingsAPI(w http.ResponseWriter, r *http.Request) {
	a.scheduleMu.Lock()
	defer a.scheduleMu.Unlock()
	p, err := a.backupPolicy()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	if r.Method != "GET" {
		if r.Method != "POST" || !a.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			w.WriteHeader(403)
			return
		}
		if r.Header.Get("If-Match") != p.revision() {
			w.WriteHeader(409)
			return
		}
		var next backupSettings
		if !decodeSettings(http.MaxBytesReader(w, r.Body, 512), &next) || !next.valid() {
			w.WriteHeader(400)
			return
		}
		raw, _ := json.Marshal(next)
		if writePrivate(a.dataPath("backup-settings.json"), raw) != nil {
			w.WriteHeader(500)
			return
		}
		p = next
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(a.backupSummary(p))
}

func (a *App) backupSummary(p backupSettings) map[string]any {
	last, e := os.ReadFile(a.dataPath("backup-last-run"))
	next := p.nextRun(time.Now(), string(last))
	if e != nil && !os.IsNotExist(e) {
		next = "unknown"
	}
	return map[string]any{"settings": p, "revision": p.revision(), "next": next}
}

// A completed run is recorded separately so removing its files does not
// recreate the user's deleted backup on the next tick or restart.
func (a *App) scheduledBackup(now time.Time) {
	a.scheduleMu.Lock()
	defer a.scheduleMu.Unlock()
	p, err := a.backupPolicy()
	if err != nil {
		a.event("backup_failed", "", 500, 0, "settings")
		return
	}
	local := now.In(backupZone)
	if p.Frequency == "off" || local.Format("15:04") < p.Clock || (p.Frequency == "weekly" && local.Weekday() != time.Monday) {
		return
	}
	date := local.Format(time.DateOnly)
	path := a.dataPath("backup-last-run")
	last, err := os.ReadFile(path)
	if err == nil && string(last) == date {
		return
	}
	if err != nil && !os.IsNotExist(err) {
		a.event("backup_failed", "", 500, 0, "schedule")
		return
	}
	if len(a.snapshotSet(now, "daily")) == 0 && writePrivate(path, []byte(date)) != nil {
		a.event("backup_failed", "", 500, 0, "schedule")
	}
}

func (a *App) historyLoop() {
	a.scheduledBackup(time.Now())
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for now := range ticker.C {
		a.scheduledBackup(now)
	}
}
