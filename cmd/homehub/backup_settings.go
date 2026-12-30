package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

var backupZone = time.FixedZone("UTC+8", 8*3600)

type backupSettings struct {
	Frequency string `json:"frequency"`
	Clock     string `json:"clock"`
	Keep      int    `json:"keep"`
}

func defaultBackups() backupSettings {
	return backupSettings{"daily", "08:00", 15}
}

func (p backupSettings) valid() bool {
	t, err := time.Parse("15:04", p.Clock)
	return err == nil && t.Format("15:04") == p.Clock && p.Keep >= 1 && p.Keep <= 60 &&
		(p.Frequency == "daily" || p.Frequency == "weekly" || p.Frequency == "off")
}

func (a *App) backupPolicy() (backupSettings, error) {
	b, err := os.ReadFile(a.dataPath("backup-settings.json"))
	if os.IsNotExist(err) {
		return defaultBackups(), nil
	}
	// Read v1 settings without rewriting them or pruning any v1 files.
	var disk struct {
		backupSettings
		Automatic, Manual, Changes, Devices int
	}
	if err != nil || json.Unmarshal(b, &disk) != nil {
		return backupSettings{}, badSnapshot
	}
	p := disk.backupSettings
	if p.Keep == 0 && disk.Automatic > 0 && disk.Manual > 0 && disk.Changes > 0 && disk.Devices > 0 {
		p.Keep = max(disk.Automatic, disk.Manual, disk.Changes, disk.Devices)
	}
	if !p.valid() {
		return p, badSnapshot
	}
	return p, nil
}

func (p backupSettings) revision() string {
	b, _ := json.Marshal(p)
	return contentRevision(b)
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
	a.configMu.Lock()
	defer a.configMu.Unlock()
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
	a.configMu.Lock()
	defer a.configMu.Unlock()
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
	if a.backupCurrent("daily", now) != nil || writePrivate(path, []byte(date)) != nil {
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
