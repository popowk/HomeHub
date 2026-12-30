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

func TestGlobalBackupAndRestore(t *testing.T) {
	a, c := navFixture(t)
	const path = "/api/history"
	const backup = `{"action":"backup"}`
	if navRequest(a, nil, path, "", "").Code != 401 || navRequest(a, c, path+"?kind=services", backup, "").Code != 400 {
		t.Fatal("unexpected access or partial backup")
	}
	before, err := a.captureConfig()
	if err != nil {
		t.Fatal(err)
	}
	if w := navRequest(a, c, path, backup, ""); w.Code != 200 {
		t.Fatal("backup", w.Code)
	}
	var list struct{ Items, Legacy []snapshotInfo }
	w := navRequest(a, c, path, "", "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Items) != 1 || len(list.Legacy) != 0 || strings.Contains(w.Body.String(), "PrivateBox") {
		t.Fatal("expected one global file", w.Code, w.Body.String())
	}
	id := list.Items[0].ID
	raw, err := a.readSnapshot("global", id)
	var archived globalConfig
	if err != nil || json.Unmarshal(raw, &archived) != nil || !archived.valid() || len(archived.Services) != 1 || archived.Bookmarks.Items == nil {
		t.Fatal("incomplete archive", err)
	}
	preview := fmt.Sprintf(`{"action":"preview","id":%q}`, id)
	restore := strings.Replace(preview, "preview", "restore", 1)
	review := func() (string, string) {
		t.Helper()
		w := navRequest(a, c, path, preview, "")
		var v struct {
			Revision string
			Changes  []string
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Revision == "" || strings.Contains(w.Body.String(), "192.168.") || strings.Contains(w.Body.String(), "secret") {
			t.Fatal("preview", w.Code, w.Body.String())
		}
		return v.Revision, strings.Join(v.Changes, " ")
	}
	rev, diff := review()
	if diff != "" || navRequest(a, c, path, restore, rev).Code != 409 {
		t.Fatal("no-op restore", diff)
	}
	if err := a.saveSection("bookmarks", []byte(`{"groups":[{"name":"Mine"}],"items":[{"title":"Secret","group":"Mine","url":"https://secret.example.org"}]}`)); err != nil {
		t.Fatal(err)
	}
	if w := navRequest(a, c, "/api/layout", `{"page":"hub","width":65,"card":210}`, ""); w.Code != 200 {
		t.Fatal("layout", w.Code)
	}
	if err := a.save([]Service{{ID: "nas", Name: "New", URL: "https://192.168.2.5/", Mode: "direct"}}); err != nil {
		t.Fatal(err)
	}
	rev, _ = review()
	if err := a.saveRuntime(RuntimeConfig{MonitorSeconds: 42, LogDays: 2}); err != nil {
		t.Fatal(err)
	}
	if navRequest(a, nil, path, preview, "").Code != 401 || navRequest(a, c, path, restore, rev).Code != 409 || navRequest(a, c, path, restore, "").Code != 409 {
		t.Fatal("unguarded or stale restore")
	}
	rev, diff = review()
	for _, label := range []string{"网站", "布局", "设备", "日志"} {
		if !strings.Contains(diff, label) {
			t.Fatal("missing changes", diff)
		}
	}
	if a.backupCount() != 5 {
		t.Fatal("expected one file per change and none for previews")
	}
	sentinel := a.fillPath("nas")
	if err := os.MkdirAll(filepath.Dir(sentinel), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(sentinel, []byte("unchanged")); err != nil {
		t.Fatal(err)
	}
	if w = navRequest(a, c, path, restore, rev); w.Code != 200 {
		t.Fatal("restore", w.Code)
	}
	got, err := a.captureConfig()
	if err != nil || len(backupDiff(before, got)) != 0 || len(a.services) != 1 || a.services[0].Name != "PrivateBox" {
		t.Fatal("global state mismatch", err)
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "unchanged" {
		t.Fatal("credentials touched")
	}
	reopened := &App{file: a.file}
	data, err := os.ReadFile(a.file)
	if err != nil || json.Unmarshal(data, &reopened.services) != nil || reopened.loadRuntime() != nil {
		t.Fatal("saved settings", err)
	}
	if disk, err := reopened.captureConfig(); err != nil || len(backupDiff(before, disk)) != 0 {
		t.Fatal("restart mismatch", err)
	}
	rows, err := a.snapshots("global")
	if err != nil || len(rows) != 6 || rows[0].Reason != "restore" {
		t.Fatal("missing recovery copy", err)
	}
	if undo, err := a.restoreTarget(rows[0], got); err != nil || undo.Runtime.LogDays != 2 || undo.Services[0].ID != "nas" || undo.Site.Hub.Width != 65 {
		t.Fatal("wrong recovery copy", err)
	}
}

func TestHistoryCorruptionAndLimit(t *testing.T) {
	a, c := navFixture(t)
	for i := 0; i < 18; i++ {
		if err := a.saveRuntime(RuntimeConfig{MonitorSeconds: 30 + i, LogDays: 7}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := a.snapshots("global")
	if err != nil || len(rows) != 15 {
		t.Fatal(err, len(rows))
	}
	p := filepath.Join(a.historyDir("global"), rows[0].ID)
	if err := writePrivate(p, []byte(`{"version":1,"services":[]}`)); err != nil {
		t.Fatal(err)
	}
	action := fmt.Sprintf(`{"action":"restore","id":%q}`, rows[0].ID)
	if navRequest(a, c, "/api/history", action, "bad").Code != 422 || a.getRuntimeConfig().MonitorSeconds != 47 || len(a.services) != 1 {
		t.Fatal("invalid archive applied")
	}
	if err := writePrivate(a.dataPath("site.json"), []byte("{")); err != nil {
		t.Fatal(err)
	}
	if navRequest(a, c, "/api/history", `{"action":"backup"}`, "").Code != 500 || a.backupCount() != 15 {
		t.Fatal("invalid current state created a partial backup")
	}
	link := filepath.Join(a.historyDir("global"), "20261219T110000.000000000-change.json")
	if err := os.Symlink(a.file, link); err != nil {
		t.Skip(err)
	}
	if _, err := a.readSnapshot("global", filepath.Base(link)); err == nil || a.backupCount() != 15 {
		t.Fatal("followed symlink")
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
	before := []byte(`{"groups":[{"name":"A","visibility":"signed"}],"items":[{"group":"A","title":"Secret","url":"https://secret.example.org"}]}`)
	after := []byte(strings.Replace(string(before), `,"visibility":"signed"`, "", 1))
	x, err := parseCatalog(before)
	if err != nil {
		t.Fatal(err)
	}
	y, err := parseCatalog(after)
	diff := backupDiff(globalConfig{Bookmarks: x}, globalConfig{Bookmarks: y})
	if err != nil || len(diff) != 2 || !strings.Contains(diff[1], "访客") || strings.Contains(strings.Join(diff, " "), "secret") {
		t.Fatal(diff, err)
	}
	if v := itemChanges([]int{1, 2}, []int{2, 1}, func(i int) string { return fmt.Sprint(i) }); v != "顺序变更" {
		t.Fatal(v)
	}
}

func TestBackupScheduleAndDeletion(t *testing.T) {
	a, c := navFixture(t)
	const settings = "/api/history/settings"
	const history = "/api/history"
	var initial struct {
		Settings backupSettings
		Revision string
	}
	if w := navRequest(a, nil, settings, "", ""); w.Code != 401 {
		t.Fatal("no auth", w.Code)
	}
	if w := navRequest(a, c, settings, "", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &initial) != nil || initial.Settings != defaultBackups() || initial.Revision != initial.Settings.revision() {
		t.Fatal("defaults", w.Code)
	}
	p := initial.Settings
	save := func(rev string, want int) {
		t.Helper()
		body, _ := json.Marshal(p)
		if w := navRequest(a, c, settings, string(body), rev); w.Code != want {
			t.Fatal("settings", w.Code, w.Body.String())
		}
	}
	p.Clock = "25:00"
	save(initial.Revision, 400)
	p.Clock = "09:15"
	p.Keep = 0
	save(initial.Revision, 400)
	p.Keep = 61
	save(initial.Revision, 400)
	p.Keep = 2
	p.Frequency = "weekly"
	save("", 409)
	save(initial.Revision, 200)
	save(initial.Revision, 409)
	if stored, err := (&App{file: a.file}).backupPolicy(); err != nil || stored != p {
		t.Fatal("not persisted")
	}
	monday := time.Date(2026, 12, 21, 1, 15, 0, 0, time.UTC)
	rows := func(n int) []snapshotInfo {
		t.Helper()
		list, err := a.snapshots("global")
		if err != nil || len(list) != n {
			t.Fatalf("expected %d, got %v, %v", n, list, err)
		}
		return list
	}
	a.scheduledBackup(monday.Add(-time.Minute))
	rows(0)
	a.scheduledBackup(monday)
	item := rows(1)[0]
	a.scheduledBackup(monday.AddDate(0, 0, 1))
	rows(1)
	del := fmt.Sprintf(`{"action":"delete","id":%q}`, item.ID)
	if navRequest(a, nil, history, del, item.Token).Code != 401 || navRequest(a, c, history, del, "stale").Code != 409 {
		t.Fatal("unguarded deletion")
	}
	if navRequest(a, c, history, `{"action":"delete","id":"../services.json"}`, item.Token).Code != 404 {
		t.Fatal("accepted path")
	}
	rows(1)
	if navRequest(a, c, history, del, item.Token).Code != 200 || navRequest(a, c, history, del, item.Token).Code != 404 {
		t.Fatal("delete failed")
	}
	(&App{file: a.file}).scheduledBackup(monday.Add(time.Hour))
	rows(0)
	for i := 1; i <= 3; i++ {
		a.scheduledBackup(monday.AddDate(0, 0, 7*i))
	}
	rows(2)
	rev := p.revision()
	p.Frequency = "off"
	save(rev, 200)
	a.scheduledBackup(monday.AddDate(0, 0, 28))
	if rows(2)[0].Created != monday.AddDate(0, 0, 21).Format(time.RFC3339Nano) {
		t.Fatal("disabled schedule")
	}
	if err := a.backupCurrent("manual", monday.AddDate(0, 0, 29)); err != nil {
		t.Fatal(err)
	}
	if rows(2)[0].Reason != "manual" || a.backupCount() != 2 {
		t.Fatal("shared retention")
	}
}

func TestLegacyBackupCompatibility(t *testing.T) {
	a, c := navFixture(t)
	policy := `{"clock":"04:35","frequency":"weekly","manual":5,"automatic":7,"changes":12,"devices":20}`
	path := a.dataPath("backup-settings.json")
	if err := writePrivate(path, []byte(policy)); err != nil {
		t.Fatal(err)
	}
	if p, err := a.backupPolicy(); err != nil || p != (backupSettings{"weekly", "04:35", 20}) {
		t.Fatal("legacy policy", p, err)
	}
	const id = "20261219T110000.000000000-manual.json"
	for k, data := range map[string]string{"bookmarks": `{"groups":[],"items":[]}`, "runtime": `{"monitor_enabled":false,"monitor_seconds":42,"log_days":4}`} {
		if err := os.MkdirAll(a.historyDir(k), 0700); err != nil {
			t.Fatal(err)
		}
		if err := writePrivate(filepath.Join(a.historyDir(k), id), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	const api = "/api/history"
	var list struct{ Items, Legacy []snapshotInfo }
	if w := navRequest(a, c, api, "", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Items) != 0 || len(list.Legacy) != 1 || len(list.Legacy[0].Legacy) != 2 {
		t.Fatal("legacy list", w.Code, w.Body.String())
	}
	preview := fmt.Sprintf(`{"action":"preview","id":%q}`, list.Legacy[0].ID)
	var v struct{ Revision string }
	if w := navRequest(a, c, api, preview, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatal(w.Code)
	}
	if navRequest(a, c, api, strings.Replace(preview, "preview", "delete", 1), v.Revision).Code != 409 {
		t.Fatal("legacy deletion")
	}
	if w := navRequest(a, c, api, strings.Replace(preview, "preview", "restore", 1), v.Revision); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if a.getRuntimeConfig().MonitorSeconds != 42 || a.services[0].ID != "box" || a.backupCount() != 1 {
		t.Fatal("legacy scope")
	}
	if _, err := os.Stat(a.dataPath("site.json")); !os.IsNotExist(err) {
		t.Fatal("created unrelated setting")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != policy {
		t.Fatal("rewrote user policy")
	}
	if rows, err := a.legacySnapshots(); err != nil || len(rows) != 1 || len(rows[0].Legacy) != 2 {
		t.Fatal("legacy originals", err)
	}
}

func TestRestoreProtectsIndependentEdit(t *testing.T) {
	a, _ := navFixture(t)
	current, err := a.captureConfig()
	if err != nil {
		t.Fatal(err)
	}
	next := current
	next.Site.Title = "Other"
	next.Services = []Service{}
	external := []byte(`[{"id":"lan","name":"LAN","mode":"direct","url":"http://192.168.1.10"}]`)
	if err := writePrivate(a.file, external); err != nil {
		t.Fatal(err)
	}
	if a.restoreConfig(current, next) == nil || a.site().Title != current.Site.Title {
		t.Fatal("partial restore over an independent edit")
	}
	if got, err := os.ReadFile(a.file); err != nil || string(got) != string(external) {
		t.Fatal("external change lost")
	}
}

func TestInterruptedRestore(t *testing.T) {
	a, _ := navFixture(t)
	old, next := []byte("original bytes\n"), []byte("replacement")
	undo := map[string]restoreFile{"bookmarks": {Before: old, After: contentRevision(next)}, "site": {After: contentRevision(next)}}
	b, _ := json.Marshal(undo)
	for file, data := range map[string][]byte{restoreJournal: b, "bookmarks.json": next, "site.json": next} {
		if err := writePrivate(a.dataPath(file), data); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.recoverRestore(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(a.dataPath("bookmarks.json")); err != nil || string(got) != string(old) {
		t.Fatal("original bytes not restored", err)
	}
	for _, file := range []string{restoreJournal, "site.json"} {
		if _, err := os.Stat(a.dataPath(file)); !os.IsNotExist(err) {
			t.Fatal("left partial files", file)
		}
	}
	if err := writePrivate(a.dataPath(restoreJournal), b); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(a.dataPath("bookmarks.json"), []byte("independent edit")); err != nil {
		t.Fatal(err)
	}
	if a.recoverRestore() == nil {
		t.Fatal("ignored concurrent edit")
	}
	if got, err := os.ReadFile(a.dataPath("bookmarks.json")); err != nil || string(got) != "independent edit" {
		t.Fatal("lost user edit")
	}
}

func TestManualLegacyCleanup(t *testing.T) {
	a, cookie := navFixture(t)
	const api = "/api/history"
	const filename = "20261219T110000.000000000-manual.json"
	const single = "20261219T090000.000000000-services.json"
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := writePrivate(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	batch := filepath.Join(a.historyDir("site"), filename)
	part := filepath.Join(a.historyDir("bookmarks"), filename)
	root := filepath.Join(a.backupDir(), single)
	other := filepath.Join(a.historyDir("site"), "notes.json")
	write(batch, "{}")
	write(part, "[]")
	write(root, "[]")
	write(other, "keep me")
	type listing struct {
		Items, Legacy  []snapshotInfo
		LegacyRevision string
	}
	list := func() listing {
		t.Helper()
		var data listing
		w := navRequest(a, cookie, api, "", "")
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code)
		}
		return data
	}
	remove := func(id, token string, code int) {
		t.Helper()
		w := navRequest(a, cookie, api, fmt.Sprintf(`{"action":"cleanup","id":%q}`, id), token)
		if w.Code != code {
			t.Fatal("cleanup", id, w.Code, w.Body.String())
		}
	}
	v := list()
	if len(v.Legacy) != 2 || v.LegacyRevision == "" || v.Legacy[0].Token == "" {
		t.Fatal(v)
	}
	remove("old-all", v.LegacyRevision, 412)
	if err := a.backupCurrent("manual", time.Now()); err != nil {
		t.Fatal(err)
	}
	global := list().Items[0]
	if navRequest(a, nil, api, `{"action":"cleanup","id":"old-all"}`, v.LegacyRevision).Code != 401 {
		t.Fatal("anonymous cleanup")
	}
	remove("", "", 400)
	remove(global.ID, global.Token, 400)
	remove("old-../services.json", v.LegacyRevision, 404)
	remove("old-all", "", 409)
	remove("old-all", v.Legacy[0].Token, 409)
	write(batch, "external edit")
	remove("old-all", v.LegacyRevision, 409)
	remove("old-"+filename, v.Legacy[0].Token, 409)
	if b, err := os.ReadFile(part); err != nil || string(b) != "[]" {
		t.Fatal("stale preview removed file")
	}
	v = list()
	remove(v.Legacy[0].ID, v.Legacy[0].Token, 200)
	if left := list(); len(left.Legacy) != 1 || left.Legacy[0].ID != "old-"+single {
		t.Fatal("failed single group removal")
	}
	remove("old-all", v.LegacyRevision, 409)
	remove("old-all", list().LegacyRevision, 200)
	for _, target := range []string{batch, part, root} {
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatal("file not cleaned", target)
		}
	}
	if left := list(); len(left.Legacy) != 0 || len(left.Items) != 1 || left.Items[0].Token != global.Token {
		t.Fatal("global changed")
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "keep me" {
		t.Fatal("unrelated file touched")
	}
	write(root, "[]")
	write(filepath.Join(a.historyDir("global"), global.ID), "{")
	remove("old-all", list().LegacyRevision, 412)
	if b, err := os.ReadFile(root); err != nil || string(b) != "[]" {
		t.Fatal("cleaned without a valid global backup")
	}
	if err := os.Symlink(a.file, batch); err != nil {
		t.Skip(err)
	}
	if len(list().Legacy) != 1 {
		t.Fatal("included symlink")
	}
	if err := a.backupCurrent("manual", time.Now()); err != nil {
		t.Fatal(err)
	}
	remove("old-all", list().LegacyRevision, 200)
	if info, err := os.Lstat(batch); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink touched")
	}
	if b, err := os.ReadFile(a.file); err != nil || !strings.Contains(string(b), "PrivateBox") {
		t.Fatal("services changed")
	}
}
