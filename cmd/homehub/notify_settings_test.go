package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFeishuSettings(t *testing.T) {
	t.Setenv("HOMEHUB_WEBHOOK_URL", "")
	a, c := navFixture(t)
	const api = "/api/notify"
	if w := navRequest(a, nil, api, "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	const endpoint = "https://open.feishu.cn/open-apis/bot/v2/hook/fixture-only-key"
	set := func(input string, want int) {
		t.Helper()
		w := navRequest(a, c, api, input, "")
		if w.Code != want || strings.Contains(w.Body.String(), "fixture-") {
			t.Fatalf("status %d or unredacted", w.Code)
		}
	}
	set(`{"enabled":true,"endpoint":"https://fake.example.org/fixture-key"}`, 400)
	set(`{"endpoint":"`+endpoint+`","secret":"fixture-key"}`, 200)
	set(`{"threshold":4}`, 400)
	set(`{"restricted":true,"threshold":3}`, 200)
	raw, err := os.ReadFile(a.dataPath("feishu.bin"))
	if err != nil || bytes.Contains(raw, []byte("fixture")) {
		t.Fatal("storage")
	}
	cfg, err := a.readBot()
	if err != nil || cfg.Secret != "fixture-key" || cfg.Endpoint != endpoint || cfg.Threshold != 3 || !cfg.Restricted {
		t.Fatal("round trip")
	}
	set(`{"clearSecret":true}`, 200)
	cfg, err = a.readBot()
	if err != nil || cfg.Secret != "" || cfg.Endpoint != endpoint {
		t.Fatal("clear")
	}
	set(`{"remove":true}`, 200)
	cfg, err = a.readBot()
	if err != nil || cfg != (botSettings{}) {
		t.Fatal("remove")
	}
}
func TestFeishuResponseAndSignature(t *testing.T) {
	n := &Notifier{format: "feishu", secret: "fixture-secret", endpoint: "https://fixture.invalid/"}
	v := Notice{Service: "box", State: "degraded", Status: 503, Time: "2026-12-20T00:15:00Z"}
	raw := n.payload(v, time.Unix(1234567890, 0))
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil || payload["sign"] != "VJyZrMWHyjNpXr6pCE+/jYUGKlheqSAPZR8zKCy2E6c=" || !strings.Contains(string(raw), "08:15:00 北京时间") {
		t.Fatal("signature, body or time")
	}
	for _, tc := range []struct {
		status    int
		body      string
		ok, retry bool
	}{
		{200, `{"code":0}`, true, false}, {200, `{"code":19021,"StatusCode":0}`, false, false}, {200, `{"code":9499}`, false, true}, {200, "", false, false}, {429, "", false, true}, {503, "", false, true},
	} {
		client := &http.Client{Transport: ddnsTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
				t.Fatal("request")
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		if ok, status, retry := n.deliver(client, v); ok != tc.ok || status != tc.status || retry != tc.retry {
			t.Fatal(tc)
		}
	}
}
func TestFeishuStateTransitions(t *testing.T) {
	q := make(chan Notice, 10)
	a := &App{notifier: &Notifier{queue: q}}
	entry := func(code int) monitorEntry { return monitorEntry{Result: Probe{Status: code}} }
	for _, code := range []int{200, 401, 404, 404, 200, 503, 403} {
		a.notifyRound(map[string]monitorEntry{"box": entry(code)})
	}
	if len(q) != 3 || (<-q).State != "restricted" || (<-q).State != "reachable" || (<-q).State != "degraded" {
		t.Fatal("duplicate, missing or premature recovery")
	}
	a.notifyRound(map[string]monitorEntry{"box": entry(200)})
	if len(q) != 1 || (<-q).State != "reachable" {
		t.Fatal("recovery following a restricted response")
	}
}

func TestFeishuThresholdAndRecoveryDuration(t *testing.T) {
	q := make(chan Notice, 8)
	n := &Notifier{format: "feishu", threshold: 2, queue: q}
	a := &App{notifier: n}
	target := Service{ID: "nas", URL: "http://192.168.1.2"}
	at := time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC)
	round := func(code int) {
		a.notifyRound(map[string]monitorEntry{"nas": {
			Target: target, Result: Probe{Status: code}, CheckedAt: at.Format(time.RFC3339),
		}})
		at = at.Add(time.Minute)
	}
	for _, code := range []int{503, 200, 503, 403, 503} {
		round(code)
	}
	target.URL += "/other"
	round(503)
	if len(q) != 0 {
		t.Fatal("outage streak crossed a recovery, skipped probe, or device change")
	}
	round(502)
	round(503)
	if len(q) != 1 || (<-q).State != "degraded" {
		t.Fatal("expected one confirmed outage")
	}
	n.spoolDir = t.TempDir()
	n.persistIncidents()
	n.active = nil
	n.restoreIncidents(map[string]monitorEntry{"nas": {Target: target}})
	n.spoolDir = ""
	round(200)
	if len(q) != 1 {
		t.Fatal("missing recovery after restart")
	}
	got := <-q
	if got.State != "reachable" || !strings.Contains(string(n.payload(got, at)), "异常持续 3 分 0 秒") {
		t.Fatal(got)
	}
}
