package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistorySections(t *testing.T) {
	a, c := navFixture(t)
	now := time.Now().AddDate(0, 0, -10)
	for i := 0; i < 10; i++ {
		a.dailySnapshots(now.AddDate(0, 0, i))
		a.dailySnapshots(now.AddDate(0, 0, i))
	}
	for _, kind := range historyKinds {
		path := "/api/history?kind=" + kind
		if navRequest(a, nil, path, "", "").Code != 401 {
			t.Fatal("anonymous backup")
		}
		list := func() (string, []snapshotInfo) {
			w := navRequest(a, c, path, "", "")
			var body struct {
				Items    []snapshotInfo
				Revision string
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Revision == "" {
				t.Fatal(kind, w.Code)
			}
			return body.Revision, body.Items
		}
		rev, rows := list()
		if len(rows) != 7 {
			t.Fatalf("%s daily %d", kind, len(rows))
		}
		for i := 0; i < 6; i++ {
			if w := navRequest(a, c, path, `{"action":"backup"}`, rev); w.Code != 200 {
				t.Fatal(kind, w.Code)
			}
		}
		_, rows = list()
		if len(rows) != 12 {
			t.Fatal("manual limit", kind, len(rows))
		}
		bad := `{"action":"restore","id":"../password.json"}`
		if navRequest(a, c, path, bad, rev).Code != 404 {
			t.Fatal("path traversal")
		}
		data := fmt.Sprintf(`{"action":"restore","id":%q}`, rows[0].ID)
		switch kind {
		case "services":
			if err := a.save([]Service{{ID: "nas", Name: "New", URL: "https://192.168.2.5/", Mode: "direct"}}); err != nil {
				t.Fatal(err)
			}
		case "runtime":
			if err := a.saveRuntime(RuntimeConfig{MonitorSeconds: 42, LogDays: 2}); err != nil {
				t.Fatal(err)
			}
		case "site":
			if w := navRequest(a, c, "/api/layout", `{"page":"hub","width":65,"card":210}`, ""); w.Code != 200 {
				t.Fatal(w.Code)
			}
		case "bookmarks":
			if w := navRequest(a, c, "/api/bookmarks", `{"items":[],"groups":[]}`, rev); w.Code != 200 {
				t.Fatal(w.Code)
			}
		}
		changed, rows := list()
		if len(rows) != 13 || changed == rev || navRequest(a, c, path, data, rev).Code != 409 {
			t.Fatal(kind, "stale version", len(rows))
		}
		preview := strings.Replace(data, "restore", "preview", 1)
		if navRequest(a, c, path, preview, rev).Code != 409 || navRequest(a, nil, path, preview, changed).Code != 401 {
			t.Fatal("unguarded preview")
		}
		reply := navRequest(a, c, path, preview, changed)
		var diff struct{ Changes []string }
		if reply.Code != 200 || json.Unmarshal(reply.Body.Bytes(), &diff) != nil || len(diff.Changes) == 0 || strings.Contains(reply.Body.String(), "https://") || strings.Contains(reply.Body.String(), "PrivateBox") {
			t.Fatal("invalid preview", kind, reply.Code)
		}
		if check, items := list(); check != changed || len(items) != len(rows) {
			t.Fatal("preview wrote data", kind)
		}
		w := navRequest(a, c, path, data, changed)
		if w.Code != 200 {
			t.Fatal(kind, w.Code)
		}
		after, rows := list()
		if kind == "services" {
			if after != changed || !strings.Contains(w.Body.String(), "PrivateBox") {
				t.Fatal("draft must be reviewed")
			}
		} else if after != rev || len(rows) != 14 {
			t.Fatal(kind, "missing restore point")
		}
	}
	if navRequest(a, c, "/api/history?kind=password", "", "").Code != 400 {
		t.Fatal("disallowed section")
	}
}
func TestHistoryCorruptionAndLimit(t *testing.T) {
	a, c := navFixture(t)
	for i := 0; i < 18; i++ {
		if err := a.saveRuntime(RuntimeConfig{MonitorSeconds: 30 + i, LogDays: 7}); err != nil {
			t.Fatal(err)
		}
	}
	rows, e := a.snapshots("runtime")
	if e != nil || len(rows) != 15 {
		t.Fatal(e, len(rows))
	}
	p := filepath.Join(a.historyDir("runtime"), rows[0].ID)
	if err := os.WriteFile(p, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	r := "/api/history?kind=runtime"
	var h struct{ Revision string }
	json.Unmarshal(navRequest(a, c, r, "", "").Body.Bytes(), &h)
	if navRequest(a, c, r, fmt.Sprintf(`{"action":"restore","id":%q}`, rows[0].ID), h.Revision).Code != 422 || a.getRuntimeConfig().MonitorSeconds != 47 {
		t.Fatal("invalid history applied")
	}
}
func TestSiteChecksGuardAndState(t *testing.T) {
	a, c := navFixture(t)
	cat := bookmarkCatalog{Groups: []bookmarkGroup{{Name: "Public"}, {Name: "Hidden", Visibility: "hidden"}, {Name: "Private", Hub: true, Visibility: "signed"}}}
	for i, name := range []string{"Public", "Public", "Hidden", "Private", "Public", "Public"} {
		b := bookmark{Group: name, Title: "test", URL: fmt.Sprintf("https://example.org/%d", i)}
		if i == 1 {
			b.Visibility = "signed"
		}
		if i == 4 {
			b.URL = "http://example.org:8080/"
		}
		if i == 5 {
			b.Visibility = "hidden"
		}
		cat.Items = append(cat.Items, b)
	}
	targets := checkEligible(cat)
	if len(targets) != 1 || targets[0] == "" {
		t.Fatal(targets)
	}
	raw, _ := json.Marshal(cat)
	if err := a.saveSection("bookmarks", raw); err != nil {
		t.Fatal(err)
	}
	_, rev, _ := a.bookmarks()
	const path = "/api/bookmarks/checks"
	if navRequest(a, nil, path, "", "").Code != 401 || navRequest(a, c, path, `{"action":"run"}`, "bad").Code != 409 {
		t.Fatal("unguarded check")
	}
	for _, act := range []string{"enable", "disable"} {
		w := navRequest(a, c, path, fmt.Sprintf(`{"action":%q}`, act), rev)
		if w.Code != 200 || strings.Contains(w.Body.String(), "example.org") || a.checks.report.Daily != (act == "enable") {
			t.Fatal(act, w.Code)
		}
	}
	for status, want := range map[int]string{200: "ok", 401: "restricted", 403: "restricted", 404: "missing", 410: "missing", 429: "restricted", 503: "uncertain"} {
		count := 0
		client := &http.Client{Transport: ddnsTransport(func(r *http.Request) (*http.Response, error) {
			count++
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		if got := checkLink(context.Background(), client, targets[0]); got.State != want || status == 404 && count != 2 {
			t.Fatal(status, got, count)
		}
		if got := checkLink(context.Background(), client, "http://127.0.0.1/"); got.Code != 0 {
			t.Fatal("internal request")
		}
	}
}
func TestIncidentRestartAndDeliveryOrdering(t *testing.T) {
	a, _ := navFixture(t)
	start := func() {
		a.notifier = &Notifier{a: a, endpoint: "https://example.org/hook", format: "json"}
		if !a.notifier.initSpool() {
			t.Fatal("queue")
		}
	}
	outage := func(code int) {
		a.notifyRound(map[string]monitorEntry{"box": {Target: a.services[0], Result: Probe{Status: code}}})
	}
	start()
	outage(503)
	start()
	outage(404)
	outage(502)
	outage(401)
	n := a.notifier
	if n.pendingCount() != 1 {
		t.Fatal("duplicate outage")
	}
	outage(200)
	outage(200)
	if n.pendingCount() != 2 {
		t.Fatal("recovery")
	}
	calls := 0
	client := &http.Client{Transport: ddnsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	n.drain(client)
	n.drain(client)
	if calls != 1 {
		t.Fatal("recovery overtook queued failure", calls)
	}
	start()
	outage(500)
	if a.notifier.pendingCount() != 3 {
		t.Fatal("new outage missing")
	}
}

func TestBackupDifferencesAndVisibility(t *testing.T) {
	a, _ := navFixture(t)
	before := []byte(`{"groups":[{"name":"A","visibility":"signed"}],"items":[{"group":"A","title":"Secret","url":"https://secret.example.org"}]}`)
	after := []byte(strings.Replace(string(before), `,"visibility":"signed"`, "", 1))
	diff, e := a.previewSnapshot("bookmarks", before, after)
	if e != nil || len(diff) != 2 || !strings.Contains(diff[1], "访客") || strings.Contains(strings.Join(diff, " "), "secret") {
		t.Fatal(diff, e)
	}
	if diff, e = a.previewSnapshot("bookmarks", before, before); e != nil || len(diff) != 0 {
		t.Fatal("identical backup")
	}
	if _, e = a.previewSnapshot("runtime", nil, []byte("{}")); e == nil {
		t.Fatal("invalid configuration")
	}
	if v := itemChanges([]int{1, 2}, []int{2, 1}, func(i int) string { return fmt.Sprint(i) }); v != "顺序变更" {
		t.Fatal(v)
	}
}

func TestManualSnapshotSet(t *testing.T) {
	a, c := navFixture(t)
	const path = "/api/history?kind=all"
	const write = `{"action":"backup"}`
	if w := navRequest(a, nil, path, write, ""); w.Code != 401 {
		t.Fatal("anonymous", w.Code)
	}
	if w := navRequest(a, c, path, `{"action":"restore"}`, ""); w.Code != 400 {
		t.Fatal("bulk restore", w.Code)
	}
	if w := navRequest(a, c, path, write, ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"failed":[]}` {
		t.Fatal(w.Code, w.Body.String())
	}
	id := ""
	for _, kind := range historyKinds {
		rows, e := a.snapshots(kind)
		if e != nil || len(rows) != 1 || rows[0].Reason != "manual" || (id != "" && rows[0].ID != id) {
			t.Fatal(kind, rows, e)
		}
		id = rows[0].ID
	}
	if err := os.WriteFile(a.dataPath("site.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := navRequest(a, c, path, write, ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"failed":["site"]}` {
		t.Fatal(w.Code, w.Body.String())
	}
}
