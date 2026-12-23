package main

import (
	"encoding/json"
	"net/http"
	"os"
	"time"
)

const (
	defaultSessionHours = 12
	maxSessionHours     = 30 * 24
)

type sessionPolicy struct {
	Hours int `json:"hours"`
}

func (p sessionPolicy) valid() bool { return p.Hours >= 1 && p.Hours <= maxSessionHours }

// Keep policy independent of revocable session state. Older versions can
// still read session-state.json during rollback. Only new logins use the policy.
func (a *App) sessionLifetime() time.Duration {
	if a.file != "" {
		if f, err := os.Open(a.dataPath("session-policy.json")); err == nil {
			defer f.Close()
			var policy sessionPolicy
			if decodeSettings(f, &policy) && policy.valid() {
				return time.Duration(policy.Hours) * time.Hour
			}
		}
	}
	return defaultSessionHours * time.Hour
}

func (a *App) saveSessionPolicy(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !a.sameOrigin(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	var p sessionPolicy
	r.Body = http.MaxBytesReader(w, r.Body, 512)
	if !decodeSettings(r.Body, &p) || !p.valid() {
		http.Error(w, "会话有效期应为 1 至 720 小时", 400)
		return
	}
	data, err := json.Marshal(p)
	if a.file == "" || err != nil || writePrivate(a.dataPath("session-policy.json"), data) != nil {
		http.Error(w, "无法保存会话有效期", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}
