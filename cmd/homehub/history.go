package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

const snapshotTime = "20060102T150405.000000000"

var snapshotRE = regexp.MustCompile(`^([0-9]{8}T[0-9]{6}\.[0-9]{9})-(daily|manual|change)\.json$`)
var historyKinds = []string{"bookmarks", "site", "services", "runtime"}
var badSnapshot = errors.New("invalid backup")

type snapshotInfo struct {
	ID      string `json:"id"`
	Created string `json:"created"`
	Reason  string `json:"reason"`
	Size    int64  `json:"size"`
}

func (a *App) historyDir(kind string) string { return filepath.Join(a.backupDir(), kind) }

// One section lock covers reading, version checking, snapshotting and publishing.
// No history operation takes two section locks at once.
func (a *App) lockHistory(kind string) func() {
	switch kind {
	case "bookmarks", "site":
		a.bookMu.Lock()
		return a.bookMu.Unlock
	case "services":
		a.mu.Lock()
		return a.mu.Unlock
	case "runtime":
		a.runtimeMu.Lock()
		return a.runtimeMu.Unlock
	}
	return nil
}
func (a *App) currentSection(kind string) ([]byte, error) {
	switch kind {
	case "services":
		return json.Marshal(a.services)
	case "bookmarks":
		raw, err := os.ReadFile(a.dataPath("bookmarks.json"))
		if os.IsNotExist(err) {
			return initialBookmarks, nil
		}
		return raw, err
	case "site":
		if raw, e := os.ReadFile(a.dataPath("site.json")); !os.IsNotExist(e) {
			var s siteSettings
			if e != nil || json.Unmarshal(raw, &s) != nil {
				return nil, badSnapshot
			}
		}
		return json.Marshal(a.site())
	case "runtime":
		if a.runtimeReady {
			return json.Marshal(a.runtimeConfig)
		}
		return json.Marshal(defaultRuntime())
	}
	return nil, badSnapshot
}

func (a *App) snapshots(kind string) ([]snapshotInfo, error) {
	rows := []snapshotInfo{}
	scan := func(dir string, legacy bool) error {
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			id := entry.Name()
			match := snapshotRE.FindStringSubmatch(id)
			if legacy {
				if !backupNameRE.MatchString(id) {
					continue
				}
				match = []string{id, strings.TrimSuffix(id, "-services.json"), "change"}
			}
			if match == nil || !entry.Type().IsRegular() {
				continue
			}
			stamp, err := time.Parse(snapshotTime, match[1])
			if err != nil {
				continue
			}
			st, err := entry.Info()
			if err != nil || st.Size() > 2<<20 {
				continue
			}
			rows = append(rows, snapshotInfo{id, stamp.Format(time.RFC3339Nano), match[2], st.Size()})
		}
		return nil
	}
	if err := scan(a.historyDir(kind), false); err != nil {
		return nil, err
	}
	if kind == "services" {
		if err := scan(a.backupDir(), true); err != nil {
			return nil, err
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return rows, nil
}
func (a *App) snapshot(kind, reason string, raw []byte, now time.Time) error {
	if len(raw) == 0 || len(raw) > 2<<20 || bytes.Equal(raw, []byte("null")) {
		return badSnapshot
	}
	dir := a.historyDir(kind)
	if err := os.MkdirAll(a.backupDir(), 0700); err != nil {
		return err
	}
	if st, e := os.Lstat(a.backupDir()); e != nil || !st.IsDir() {
		return badSnapshot
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return badSnapshot
	}
	rows, err := a.snapshots(kind)
	if err != nil {
		return err
	}
	stamp := now.UTC().Format(snapshotTime)
	policy, err := a.backupPolicy()
	if err != nil {
		return err
	}
	keep := map[string]int{"daily": policy.Automatic, "change": policy.Changes, "manual": policy.Manual}[reason]
	if keep == 0 {
		return badSnapshot
	}
	var old []string
	for _, row := range rows {
		if row.Reason != reason {
			continue
		}
		if reason == "daily" {
			created, _ := time.Parse(time.RFC3339Nano, row.Created)
			if created.In(backupZone).Format(time.DateOnly) == now.In(backupZone).Format(time.DateOnly) {
				return nil
			}
		}
		old = append(old, row.ID)
	}
	name := stamp + "-" + reason + ".json"
	if err = writePrivate(filepath.Join(dir, name), raw); err != nil {
		return err
	}
	for i := keep - 1; i < len(old); i++ {
		if old[i] != name {
			if err = os.Remove(filepath.Join(dir, old[i])); err != nil {
				return err
			}
		}
	}
	return nil
}
func (a *App) beforeChange(kind string, next []byte) error {
	old, err := a.currentSection(kind)
	if err != nil || bytes.Equal(old, next) {
		return err
	}
	return a.snapshot(kind, "change", old, time.Now())
}
func (a *App) saveSection(kind string, next []byte) error {
	if err := a.beforeChange(kind, next); err != nil {
		return err
	}
	if kind == "bookmarks" {
		// Cancel work queued against public URLs which may just have become private.
		a.checks.Lock()
		defer a.checks.Unlock()
		if a.checks.cancel != nil {
			a.checks.cancel()
		}
	}
	return writePrivate(a.dataPath(kind+".json"), next)
}

// A shared timestamp groups sections without introducing a second file format.
// Keep each lock independent, and report partial failures rather than treating
// the whole set as complete when a write failed.
func (a *App) snapshotSet(now time.Time, reason string) []string {
	failed := []string{}
	for _, kind := range historyKinds {
		unlock := a.lockHistory(kind)
		data, e := a.currentSection(kind)
		if e == nil {
			e = a.snapshot(kind, reason, data, now)
		}
		unlock()
		if e != nil {
			failed = append(failed, kind)
			a.event("backup_failed", "", 500, 0, kind)
		}
	}
	return failed
}
func (a *App) snapshotPath(kind, id string) (string, error) {
	if st, e := os.Lstat(a.backupDir()); e != nil || !st.IsDir() {
		return "", badSnapshot
	}
	dir := a.historyDir(kind)
	if kind == "services" && backupNameRE.MatchString(id) {
		dir = a.backupDir()
	} else if !snapshotRE.MatchString(id) {
		return "", badSnapshot
	}
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() {
		return "", badSnapshot
	}
	path := filepath.Join(dir, id)
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
		return "", badSnapshot
	}
	return path, nil
}
func (a *App) readSnapshot(kind, id string) ([]byte, error) {
	path, err := a.snapshotPath(kind, id)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// Preview returns aggregate differences only. Keep private links, addresses and
// logo bytes on the server until a user explicitly chooses a device draft.
func itemChanges[T comparable](before, after []T, key func(T) string) string {
	old := make(map[string]T, len(before))
	for _, v := range before {
		old[key(v)] = v
	}
	added, edited := 0, 0
	for _, v := range after {
		k := key(v)
		if prev, ok := old[k]; !ok {
			added++
		} else if prev != v {
			edited++
		}
		delete(old, k)
	}
	var parts []string
	for i, n := range []int{added, len(old), edited} {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", []string{"新增", "移除", "修改"}[i], n))
		}
	}
	if len(parts) == 0 && !slices.Equal(before, after) {
		return "顺序变更"
	}
	return strings.Join(parts, "、")
}

func guestURLs(c bookmarkCatalog) map[string]bool {
	out := map[string]bool{}
	sections, _ := c.sections(false)
	for _, section := range sections {
		for _, v := range section.Items {
			out[v.URL] = true
		}
	}
	return out
}

func (a *App) snapshotDevices(data []byte) ([]Service, error) {
	var ss []Service
	if !decodeSettings(bytes.NewReader(data), &ss) || ss == nil || validate(ss) != nil {
		return nil, badSnapshot
	}
	for i := range ss {
		ss[i].TLSPin = ""
		ss[i].TLSPinTarget = ""
		ss[i].IKuaiTLSTarget = ""
	}
	if a.preservePinsLocked(ss) != nil {
		return nil, badSnapshot
	}
	return ss, nil
}

func snapshotSite(raw []byte) (siteSettings, error) {
	var s siteSettings
	if !decodeSettings(bytes.NewReader(raw), &s) || !s.validText() || !s.Nav.valid(true) || !s.Hub.valid(false) || len(s.Logo) > 0 && !validLogo(s.Logo) {
		return s, badSnapshot
	}
	return s, nil
}
func snapshotRuntime(raw []byte) (RuntimeConfig, error) {
	var c RuntimeConfig
	if !decodeSettings(bytes.NewReader(raw), &c) || !c.valid() {
		return c, badSnapshot
	}
	return c, nil
}

func (a *App) previewSnapshot(kind string, current, data []byte) ([]string, error) {
	changes := []string{}
	add := func(label, change string) {
		if change != "" {
			changes = append(changes, label+" "+change)
		}
	}
	switch kind {
	case "bookmarks":
		before, e := parseCatalog(current)
		if e != nil {
			return nil, badSnapshot
		}
		after, e := parseCatalog(data)
		if e != nil {
			return nil, badSnapshot
		}
		add("网站", itemChanges(before.Items, after.Items, func(b bookmark) string { return b.URL }))
		add("分类", itemChanges(before.Groups, after.Groups, func(g bookmarkGroup) string { return g.Name }))
		was := guestURLs(before)
		count := 0
		for raw := range guestURLs(after) {
			if !was[raw] {
				count++
			}
		}
		if count > 0 {
			changes = append(changes, fmt.Sprintf("恢复后访客将看到 %d 个此前不可见的网站", count))
		}
	case "services":
		next, e := a.snapshotDevices(data)
		if e != nil {
			return nil, e
		}
		add("设备", itemChanges(a.services, next, func(s Service) string { return s.ID }))
	case "site":
		var old siteSettings
		next, e := snapshotSite(data)
		if e != nil || json.Unmarshal(current, &old) != nil {
			return nil, badSnapshot
		}
		if old.Title != next.Title || old.HubTitle != next.HubTitle || old.Subtitle != next.Subtitle {
			changes = append(changes, "站点标题")
		}
		if old.Description != next.Description || old.Keywords != next.Keywords || old.Footer != next.Footer {
			changes = append(changes, "站点信息")
		}
		if !bytes.Equal(old.Logo, next.Logo) {
			changes = append(changes, "站点图标")
		}
		if old.Look != next.Look || !bytes.Equal(old.Day, next.Day) || !bytes.Equal(old.Night, next.Night) {
			changes = append(changes, "外观与壁纸")
		}
		if costRevision(old.Costs) != costRevision(next.Costs) {
			changes = append(changes, "订阅费用")
		}
		if old.Widgets != next.Widgets {
			changes = append(changes, "书签小组件与地址显示")
		}
		if old.Nav != next.Nav {
			changes = append(changes, "导航布局")
		}
		if old.Hub != next.Hub {
			changes = append(changes, "书签布局")
		}
	case "runtime":
		var old RuntimeConfig
		next, e := snapshotRuntime(data)
		if e != nil || json.Unmarshal(current, &old) != nil {
			return nil, badSnapshot
		}
		state := func(v bool) string {
			if v {
				return "开启"
			}
			return "关闭"
		}
		diff := func(label string, a, b any) {
			if a != b {
				changes = append(changes, fmt.Sprintf("%s %v → %v", label, a, b))
			}
		}
		diff("设备监控", state(old.MonitorEnabled), state(next.MonitorEnabled))
		diff("间隔（秒）", old.MonitorSeconds, next.MonitorSeconds)
		diff("详细日志", state(old.VerboseProxy), state(next.VerboseProxy))
		diff("日志保留（天）", old.LogDays, next.LogDays)
	default:
		return nil, badSnapshot
	}
	return changes, nil
}

func (a *App) restoreSection(kind string, raw []byte) error {
	switch kind {
	case "bookmarks":
		c, e := parseCatalog(raw)
		if e != nil {
			return badSnapshot
		}
		if e = a.saveSection(kind, raw); e != nil {
			return e
		}
		a.pruneBookmarkIcons(c)
		return nil
	case "site":
		if _, e := snapshotSite(raw); e != nil {
			return e
		}
		return a.saveSection(kind, raw)
	case "runtime":
		c, e := snapshotRuntime(raw)
		if e != nil {
			return e
		}
		return a.saveRuntimeLocked(c)
	}
	return badSnapshot
}

// Listings only include metadata. Revisions remain scoped to individual
// sections so a preview, deletion or restore still checks the right version.
func (a *App) historySummary(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	a.scheduleMu.Lock()
	defer a.scheduleMu.Unlock()
	var policy map[string]any
	if p, err := a.backupPolicy(); err == nil {
		policy = a.backupSummary(p)
	}
	histories := make(map[string]any, len(historyKinds))
	for _, kind := range historyKinds {
		unlock := a.lockHistory(kind)
		current, err := a.currentSection(kind)
		rows, scanErr := a.snapshots(kind)
		unlock()
		if err != nil || scanErr != nil {
			w.WriteHeader(500)
			return
		}
		histories[kind] = map[string]any{"revision": fmt.Sprintf("%x", sha256.Sum256(current)), "items": rows}
	}
	json.NewEncoder(w).Encode(map[string]any{"policy": policy, "histories": histories})
}

func (a *App) historyAPI(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind == "all" && r.Method == http.MethodGet {
		a.historySummary(w)
		return
	}
	var in struct{ Action, ID string }
	if r.Method != "GET" {
		if r.Method != "POST" || !a.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			w.WriteHeader(403)
			return
		}
		if !decodeSettings(http.MaxBytesReader(w, r.Body, 512), &in) {
			w.WriteHeader(400)
			return
		}
	}
	// Backup only copies the current state. Restores still require an exact
	// section revision and must go through the scoped handler below.
	if kind == "all" && in.Action == "backup" && in.ID == "" {
		w.Header().Set("Content-Type", "application/json")
		a.scheduleMu.Lock()
		failed := a.snapshotSet(time.Now(), "manual")
		a.scheduleMu.Unlock()
		if len(failed) == 0 {
			a.event("config_backup", "", 200, 0, "all")
		}
		json.NewEncoder(w).Encode(map[string]any{"failed": failed})
		return
	}
	unlock := a.lockHistory(kind)
	if unlock == nil {
		w.WriteHeader(400)
		return
	}
	defer unlock()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	current, err := a.currentSection(kind)
	if err != nil {
		w.WriteHeader(500)
		return
	}
	rev := fmt.Sprintf("%x", sha256.Sum256(current))
	if r.Method == "GET" {
		rows, e := a.snapshots(kind)
		if e != nil {
			w.WriteHeader(500)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"revision": rev, "items": rows})
		return
	}
	if r.Header.Get("If-Match") != rev {
		w.WriteHeader(409)
		return
	}
	switch in.Action {
	case "backup":
		err = a.snapshot(kind, "manual", current, time.Now())
	case "delete":
		path, e := a.snapshotPath(kind, in.ID)
		if e != nil {
			w.WriteHeader(404)
			return
		}
		err = os.Remove(path)
	case "preview", "restore":
		data, e := a.readSnapshot(kind, in.ID)
		if e != nil {
			w.WriteHeader(404)
			return
		}
		if in.Action == "preview" {
			changes, e := a.previewSnapshot(kind, current, data)
			if e != nil {
				w.WriteHeader(422)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"changes": changes})
			return
		}
		if kind == "services" {
			ss, e := a.snapshotDevices(data)
			if e != nil {
				w.WriteHeader(422)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"services": ss, "revision": serviceRevision(a.services)})
			return
		}
		err = a.restoreSection(kind, data)
	default:
		w.WriteHeader(400)
		return
	}
	if errors.Is(err, badSnapshot) {
		w.WriteHeader(422)
		return
	}
	if err != nil {
		w.WriteHeader(500)
		return
	}
	a.event("config_"+in.Action, "", 200, 0, kind)
	w.Write([]byte("{}"))
}
