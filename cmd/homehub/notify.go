package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Notice struct {
	Service string `json:"service"`
	State   string `json:"state"`
	Status  int    `json:"status"`
	Time    string `json:"time"`
	Started string `json:"started,omitempty"`
}
type incident struct {
	target string
	state  string
	since  string
}
type pendingIncident struct {
	target, since string
	count         int
}
type Notifier struct {
	active                 map[string]incident
	streaks                map[string]pendingIncident
	threshold              int
	a                      *App
	secret                 string
	restricted, publicOnly bool
	stop, done             chan struct{}
	endpoint               string
	format                 string
	queue                  chan Notice
	spoolDir               string
	wake                   chan struct{}
	spoolMu                sync.Mutex
	mu                     sync.Mutex
	sent, failed, dropped  uint64
}

func newNotifier(a *App) *Notifier {
	raw := os.Getenv("HOMEHUB_WEBHOOK_URL")
	if raw == "" {
		cfg, e := a.readBot()
		if e != nil {
			a.event("webhook_config_error", "", 0, 0, "unreadable_settings")
			return nil
		}
		n := a.prepareBot(cfg)
		if n != nil {
			n.start()
		} else if cfg.Enabled {
			a.event("webhook_config_error", "", 0, 0, "spool_unavailable")
		}
		return n
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		a.event("webhook_config_error", "", 0, 0, "invalid_endpoint")
		return nil
	}
	format := os.Getenv("HOMEHUB_WEBHOOK_FORMAT")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "dingtalk" && format != "feishu" {
		a.event("webhook_config_error", "", 0, 0, "invalid_format")
		return nil
	}
	n := &Notifier{a: a, endpoint: u.String(), format: format, queue: make(chan Notice, 32)}
	if !n.initSpool() {
		a.event("webhook_config_error", "", 0, 0, "spool_unavailable")
		return nil
	}
	if format == "feishu" {
		n.secret = os.Getenv("HOMEHUB_WEBHOOK_SECRET")
	}
	n.start()
	return n
}
func noticePayload(format string, v Notice) any {
	msg := fmt.Sprintf("HomeHub | %s | %s | HTTP %d | %s", v.Service, v.State, v.Status, v.Time)
	switch format {
	case "dingtalk":
		return map[string]any{"msgtype": "text", "text": map[string]string{"content": msg}}
	case "feishu":
		title := map[string]string{"test": "测试通知", "unreachable": "设备离线", "restricted": "访问受限", "degraded": "服务异常", "reachable": "设备恢复"}[v.State]
		stamp := v.Time
		if t, e := time.Parse(time.RFC3339, v.Time); e == nil {
			stamp = t.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05") + " 北京时间"
		}
		msg = "HomeHub · " + title
		if v.State != "test" {
			msg += "\n设备 " + v.Service
		}
		if v.State == "reachable" && v.Started != "" {
			start, err := time.Parse(time.RFC3339, v.Started)
			end, e := time.Parse(time.RFC3339, v.Time)
			if err == nil && e == nil && !end.Before(start) {
				seconds := int(end.Sub(start).Seconds())
				switch {
				case seconds >= 3600:
					msg += fmt.Sprintf("\n异常持续 %d 小时 %d 分钟", seconds/3600, seconds/60%60)
				case seconds >= 60:
					msg += fmt.Sprintf("\n异常持续 %d 分 %d 秒", seconds/60, seconds%60)
				default:
					msg += fmt.Sprintf("\n异常持续 %d 秒", seconds)
				}
			}
		}
		if v.Status > 0 {
			msg += fmt.Sprintf(" · HTTP %d", v.Status)
		}
		return map[string]any{"msg_type": "text", "content": map[string]string{"text": msg + "\n" + stamp}}
	}
	return v
}
func (n *Notifier) enqueue(v Notice) bool {
	if n.spoolDir != "" {
		return n.enqueueDurable(v)
	}
	select {
	case n.queue <- v:
		return true
	default:
		n.mu.Lock()
		n.dropped++
		n.mu.Unlock()
		return false
	}
}
func (n *Notifier) payload(v Notice, now time.Time) []byte {
	payload := noticePayload(n.format, v)
	if n.format == "feishu" && n.secret != "" {
		ts := strconv.FormatInt(now.Unix(), 10)
		mac := hmac.New(sha256.New, []byte(ts+"\n"+n.secret))
		body := payload.(map[string]any)
		body["timestamp"] = ts
		body["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	raw, _ := json.Marshal(payload)
	return raw
}
func (n *Notifier) deliver(client *http.Client, v Notice) (bool, int, bool) {
	b := n.payload(v, time.Now())
	req, e := http.NewRequest("POST", n.endpoint, bytes.NewReader(b))
	if e != nil {
		return false, 0, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := client.Do(req)
	if e != nil {
		return false, 0, true
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	if status >= 200 && status < 300 {
		if n.format == "json" {
			return true, status, false
		}
		var result struct {
			ErrCode    *int `json:"errcode"`
			Code       *int `json:"code"`
			StatusCode *int `json:"StatusCode"`
		}
		e = json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 64<<10)).Decode(&result)
		if e == nil {
			if n.format == "dingtalk" {
				return result.ErrCode != nil && *result.ErrCode == 0, status, false
			}
			if result.Code != nil {
				return *result.Code == 0, status, *result.Code == 9499 || *result.Code == 11232
			}
			return result.StatusCode != nil && *result.StatusCode == 0, status, false
		}
		return false, status, false
	}
	return false, status, status == 429 || status >= 500
}
func (n *Notifier) recordDelivery(v Notice, status int, ok bool, detail string) {
	n.mu.Lock()
	if ok {
		n.sent++
		detail = "sent"
	} else {
		n.failed++
	}
	n.mu.Unlock()
	n.a.event("webhook_result", v.Service, status, 0, detail)
}

// Store only a fingerprint of the target. Device labels and layout changes
// should not reopen an incident. Each webhook has its own queue directory.
func incidentKey(s Service) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s.ID+"\x00"+s.URL)))
}
func (n *Notifier) restoreIncidents(results map[string]monitorEntry) {
	n.active = make(map[string]incident)
	if n.spoolDir == "" {
		return
	}
	var saved map[string]string
	data, err := os.ReadFile(filepath.Join(n.spoolDir, "incidents.json"))
	if err != nil || json.Unmarshal(data, &saved) != nil {
		return
	}
	for id, m := range results {
		key := incidentKey(m.Target)
		// Older releases stored the state without the first failed probe time.
		state, since, _ := strings.Cut(saved[key], "@")
		switch state {
		case "restricted", "unreachable", "degraded":
			n.active[id] = incident{key, state, since}
		}
	}
}
func (n *Notifier) persistIncidents() {
	if n.spoolDir == "" {
		return
	}
	saved := make(map[string]string, len(n.active))
	for _, v := range n.active {
		saved[v.target] = v.state + "@" + v.since
	}
	data, _ := json.Marshal(saved)
	if writePrivate(filepath.Join(n.spoolDir, "incidents.json"), data) != nil {
		n.a.event("webhook_state_failed", "", 500, 0, "")
	}
}
func (a *App) notifyRound(results map[string]monitorEntry) {
	a.notifyMu.Lock()
	defer a.notifyMu.Unlock()
	n := a.notifier
	if n == nil {
		return
	}
	if n.active == nil {
		n.restoreIncidents(results)
	}
	if n.streaks == nil {
		n.streaks = make(map[string]pendingIncident)
	}
	for id := range n.streaks {
		if _, ok := results[id]; !ok {
			delete(n.streaks, id)
		}
	}
	changed := false
	for id, old := range n.active {
		if next, ok := results[id]; !ok || old.target != incidentKey(next.Target) {
			delete(n.active, id)
			changed = true
		}
	}
	for id, next := range results {
		state := probeState(next.Result)
		previous, open := n.active[id]
		outage := state == "unreachable" || state == "degraded" ||
			state == "restricted" && (n.restricted || next.Result.Status == 404)
		if !outage {
			delete(n.streaks, id)
			if !open || state != "reachable" {
				continue
			}
		} else if open {
			continue
		}
		now := next.CheckedAt
		if now == "" {
			now = time.Now().UTC().Format(time.RFC3339)
		}
		notice := Notice{Service: id, State: state, Status: next.Result.Status, Time: now}
		if !open {
			key := incidentKey(next.Target)
			streak := n.streaks[id]
			if streak.target != key {
				streak = pendingIncident{target: key, since: now}
			}
			streak.count++
			n.streaks[id] = streak
			if streak.count < n.threshold || !n.enqueue(notice) {
				continue
			}
			delete(n.streaks, id)
			n.active[id] = incident{key, state, streak.since}
		} else {
			if n.format == "feishu" {
				notice.Started = previous.since
			}
			if !n.enqueue(notice) {
				continue
			}
			delete(n.active, id)
		}
		changed = true
	}
	if changed {
		n.persistIncidents()
	}
}
func (a *App) notificationSummary() map[string]any {
	a.notifyMu.RLock()
	defer a.notifyMu.RUnlock()
	return a.notificationSummaryLocked()
}
func (a *App) notificationSummaryLocked() map[string]any {
	if a.notifier == nil {
		return map[string]any{"enabled": false}
	}
	n := a.notifier
	pending := n.pendingCount()
	n.mu.Lock()
	defer n.mu.Unlock()
	return map[string]any{"enabled": true, "format": n.format, "queued": pending, "sent": n.sent, "failed": n.failed, "dropped": n.dropped, "durable": n.spoolDir != ""}
}
func (a *App) testNotification(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || !a.sameOrigin(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	a.notifyMu.RLock()
	defer a.notifyMu.RUnlock()
	n := a.notifier
	if n == nil {
		w.WriteHeader(409)
		return
	}
	notice := Notice{Service: "homehub", State: "test", Time: time.Now().UTC().Format(time.RFC3339)}
	ok, status, retry := n.deliver(n.client(), notice)
	n.recordDelivery(notice, status, ok, "test_failed")
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"delivered": ok, "status": status, "temporary": retry})
}
