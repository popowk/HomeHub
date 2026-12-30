package main

import (
	"bytes"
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
const maxBackupBytes = 5 << 20

var snapshotRE = regexp.MustCompile(`^([0-9]{8}T[0-9]{6}\.[0-9]{9})-(daily|manual|change|restore)\.json$`)
var historyKinds = []string{"bookmarks", "site", "services", "runtime"}
var badSnapshot = errors.New("invalid backup")

// One file holds only the four supported configurations. Credentials, session
// state, encryption keys, certificates and integration secrets stay local.
type globalConfig struct {
	Version   int             `json:"version"`
	Bookmarks bookmarkCatalog `json:"bookmarks"`
	Site      siteSettings    `json:"site"`
	Services  []Service       `json:"services"`
	Runtime   RuntimeConfig   `json:"runtime"`
}

type snapshotInfo struct {
	ID      string   `json:"id"`
	Created string   `json:"created"`
	Reason  string   `json:"reason"`
	Size    int64    `json:"size"`
	Legacy  []string `json:"legacy,omitempty"`
	Token   string   `json:"token,omitempty"`
}

func (a *App) historyDir(kind string) string { return filepath.Join(a.backupDir(), kind) }

// All callers hold configMu. No service read lock here: saving a device may
// already hold the write lock. Never mutate a cached catalog or service slice.
func (a *App) captureConfig() (globalConfig, error) {
	var c globalConfig
	if _, err := os.Lstat(a.dataPath(restoreJournal)); !os.IsNotExist(err) {
		return c, badSnapshot
	}
	catalog, err := a.readCatalog()
	if err != nil {
		return c, err
	}
	raw, err := readRestoreFile(a.dataPath("site.json"))
	if err != nil {
		return c, err
	}
	if raw == nil {
		c.Site = parseSite(nil)
	} else {
		if !decodeSettings(bytes.NewReader(raw), &c.Site) {
			return c, badSnapshot
		}
		c.Site = c.Site.withLayoutDefaults()
	}
	c.Version = 1
	c.Bookmarks = catalog.catalog
	c.Services = a.services
	if c.Services == nil {
		c.Services = []Service{}
	}
	c.Runtime = a.getRuntimeConfig()
	if !c.valid() {
		return c, badSnapshot
	}
	return c, nil
}

func (c globalConfig) valid() bool {
	return c.Version == 1 && c.Services != nil && validate(c.Services) == nil && c.Runtime.valid() && validSnapshotSite(c.Site)
}

func (a *App) snapshots(kind string) ([]snapshotInfo, error) {
	rows := []snapshotInfo{}
	scan := func(dir string, legacy bool) error {
		st, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil || !st.IsDir() {
			return badSnapshot
		}
		entries, err := os.ReadDir(dir)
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
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() > maxBackupBytes {
				continue
			}
			row := snapshotInfo{ID: id, Created: stamp.Format(time.RFC3339Nano), Reason: match[2], Size: info.Size()}
			row.Token = fmt.Sprintf("%s-%d-%d", id, info.Size(), info.ModTime().UnixNano())
			rows = append(rows, row)
		}
		return nil
	}
	if st, err := os.Lstat(a.backupDir()); !os.IsNotExist(err) && (err != nil || !st.IsDir()) {
		return nil, badSnapshot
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

// Only group legacy files with the exact same operation ID. Missing sections
// are never filled from a nearby time or written back during a legacy restore.
func (a *App) legacySnapshots() ([]snapshotInfo, error) {
	rows := []snapshotInfo{}
	group := map[string]int{}
	for _, kind := range historyKinds {
		items, err := a.snapshots(kind)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			i, ok := group[item.ID]
			if !ok {
				i = len(rows)
				group[item.ID] = i
				rows = append(rows, snapshotInfo{ID: "old-" + item.ID, Created: item.Created, Reason: item.Reason})
			}
			rows[i].Size += item.Size
			rows[i].Legacy = append(rows[i].Legacy, kind)
			rows[i].Token = contentRevision([]byte(rows[i].Token + kind + ":" + item.Token))
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
	return rows, nil
}

func legacyRevision(rows []snapshotInfo) string {
	if len(rows) == 0 {
		return ""
	}
	var tokens strings.Builder
	for _, row := range rows {
		tokens.WriteString(row.Token)
	}
	return contentRevision([]byte(tokens.String()))
}

// Explicit user action only. Bind confirmation to the exact legacy file set
// displayed. Never pass a client path to the filesystem or remove directories.
func (a *App) cleanLegacy(w http.ResponseWriter, id, revision string) {
	rows, err := a.legacySnapshots()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	if id != "old-all" {
		i := slices.IndexFunc(rows, func(row snapshotInfo) bool { return row.ID == id })
		if i < 0 {
			w.WriteHeader(404)
			return
		}
		rows = rows[i : i+1]
		if revision == "" || revision != rows[0].Token {
			w.WriteHeader(409)
			return
		}
	} else if revision == "" || revision != legacyRevision(rows) {
		w.WriteHeader(409)
		return
	}
	// A new-format fallback must already exist. Cleanup never creates or
	// prunes any global backups, including when retention is set to one.
	current, err := a.captureConfig()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	global, err := a.snapshots("global")
	if err != nil || !slices.ContainsFunc(global, func(item snapshotInfo) bool {
		_, err := a.restoreTarget(item, current)
		return err == nil
	}) {
		w.WriteHeader(412)
		return
	}
	var paths []string
	for _, row := range rows {
		for _, kind := range row.Legacy {
			path, err := a.snapshotPath(kind, strings.TrimPrefix(row.ID, "old-"))
			if err != nil {
				w.WriteHeader(409)
				return
			}
			paths = append(paths, path)
		}
	}
	removed := 0
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			a.event("legacy_cleanup_failed", "", 500, 0, fmt.Sprintf("removed=%d", removed))
			w.WriteHeader(500)
			return
		}
		removed++
	}
	a.event("legacy_cleanup", "", 200, 0, fmt.Sprintf("removed=%d", removed))
	json.NewEncoder(w).Encode(map[string]int{"removed": removed})
}

func (a *App) backupCurrent(reason string, now time.Time) error {
	c, err := a.captureConfig()
	if err != nil {
		return err
	}
	return a.storeBackup(c, reason, now)
}

func (a *App) storeBackup(c globalConfig, reason string, now time.Time) error {
	p, err := a.backupPolicy()
	if err != nil {
		return err
	}
	rows, err := a.snapshots("global")
	if err != nil {
		return err
	}
	name := now.UTC().Format(snapshotTime) + "-" + reason + ".json"
	if !snapshotRE.MatchString(name) {
		return badSnapshot
	}
	for _, row := range rows {
		if reason == "daily" && row.Reason == "daily" {
			then, _ := time.Parse(time.RFC3339Nano, row.Created)
			if then.In(backupZone).Format(time.DateOnly) == now.In(backupZone).Format(time.DateOnly) {
				return nil
			}
		}
	}
	raw, err := json.Marshal(c)
	if err != nil || len(raw) > maxBackupBytes {
		return badSnapshot
	}
	dir := a.historyDir("global")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		return badSnapshot
	}
	if err = writePrivate(path, raw); err != nil {
		return err
	}
	// Both the source and the undo copy survive the restore, even with keep=1.
	// The next ordinary backup enforces the limit for global files only.
	if reason != "restore" {
		for i := p.Keep - 1; i < len(rows); i++ {
			if err := os.Remove(filepath.Join(dir, rows[i].ID)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func (a *App) saveSection(kind string, next []byte) error {
	path := a.dataPath(kind + ".json")
	if old, err := readRestoreFile(path); err == nil && bytes.Equal(old, next) {
		return nil
	} else if err != nil {
		return err
	}
	if err := a.backupCurrent("change", time.Now()); err != nil {
		return err
	}
	if kind == "bookmarks" {
		defer a.pauseChecks()()
	}
	return writePrivate(path, next)
}

func (a *App) pauseChecks() func() {
	a.checks.Lock()
	if a.checks.cancel != nil {
		a.checks.cancel()
	}
	return a.checks.Unlock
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
	if e != nil || !st.Mode().IsRegular() || st.Size() > maxBackupBytes {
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

func validSnapshotSite(s siteSettings) bool {
	return s.validText() && s.Nav.valid(true) && s.Hub.valid(false) && (len(s.Logo) == 0 || validLogo(s.Logo))
}

func snapshotSite(raw []byte) (siteSettings, error) {
	var s siteSettings
	if !decodeSettings(bytes.NewReader(raw), &s) || !validSnapshotSite(s) {
		return s, badSnapshot
	}
	return s, nil
}

// Decode legacy parts into fresh values. A missing part stays untouched.
// New archives must always contain all four configurations.
func (a *App) restoreTarget(row snapshotInfo, current globalConfig) (globalConfig, error) {
	var c globalConfig
	if len(row.Legacy) == 0 {
		raw, err := a.readSnapshot("global", row.ID)
		if err != nil || !decodeSettings(bytes.NewReader(raw), &c) {
			return c, badSnapshot
		}
	} else {
		c = current
		for _, kind := range row.Legacy {
			raw, err := a.readSnapshot(kind, strings.TrimPrefix(row.ID, "old-"))
			if err != nil {
				return c, badSnapshot
			}
			switch kind {
			case "bookmarks":
				c.Bookmarks, err = parseCatalog(raw)
			case "site":
				c.Site, err = snapshotSite(raw)
			case "services":
				c.Services = nil
				if !decodeSettings(bytes.NewReader(raw), &c.Services) {
					return c, badSnapshot
				}
			case "runtime":
				c.Runtime = RuntimeConfig{}
				if !decodeSettings(bytes.NewReader(raw), &c.Runtime) {
					return c, badSnapshot
				}
			}
			if err != nil {
				return c, badSnapshot
			}
		}
	}
	if !c.valid() {
		return c, badSnapshot
	}
	raw, err := json.Marshal(c.Bookmarks)
	if err != nil {
		return c, err
	}
	if c.Bookmarks, err = parseCatalog(raw); err != nil {
		return c, badSnapshot
	}
	// Restores must not install old trust, remove current pins or mutate
	// the service slice borrowed from the current configuration.
	c.Services = slices.Clone(c.Services)
	for i := range c.Services {
		c.Services[i].TLSPin, c.Services[i].TLSPinTarget, c.Services[i].IKuaiTLSTarget = "", "", ""
	}
	if a.preservePinsLocked(c.Services) != nil {
		return c, badSnapshot
	}
	return c, nil
}

// Only counts and labels leave the server, never an address or a private note.
func backupDiff(old, next globalConfig) []string {
	changes := []string{}
	add := func(label, change string) {
		if change != "" {
			changes = append(changes, label+" "+change)
		}
	}
	add("网站", itemChanges(old.Bookmarks.Items, next.Bookmarks.Items, func(b bookmark) string { return b.URL }))
	add("分类", itemChanges(old.Bookmarks.Groups, next.Bookmarks.Groups, func(g bookmarkGroup) string { return g.Name }))
	was, count := guestURLs(old.Bookmarks), 0
	for url := range guestURLs(next.Bookmarks) {
		if !was[url] {
			count++
		}
	}
	if count > 0 {
		changes = append(changes, fmt.Sprintf("恢复后访客将看到 %d 个此前不可见的网站", count))
	}
	add("设备", itemChanges(old.Services, next.Services, func(s Service) string { return s.ID }))
	x, y := old.Site, next.Site
	if x.Title != y.Title || x.HubTitle != y.HubTitle || x.Subtitle != y.Subtitle ||
		x.Description != y.Description || x.Keywords != y.Keywords || x.Footer != y.Footer {
		changes = append(changes, "站点信息")
	}
	if !bytes.Equal(x.Logo, y.Logo) || x.Look != y.Look || !bytes.Equal(x.Day, y.Day) || !bytes.Equal(x.Night, y.Night) {
		changes = append(changes, "图标、外观或壁纸")
	}
	if !slices.Equal(x.Costs, y.Costs) {
		changes = append(changes, "订阅费用")
	}
	if x.Widgets != y.Widgets || x.Nav != y.Nav || x.Hub != y.Hub {
		changes = append(changes, "页面布局或小组件")
	}
	if old.Runtime != next.Runtime {
		changes = append(changes, "设备监控或日志设置")
	}
	return changes
}

func (a *App) historyAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if kind := r.URL.Query().Get("kind"); kind != "" && kind != "all" {
		w.WriteHeader(400)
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
	a.configMu.Lock()
	defer a.configMu.Unlock()
	out := json.NewEncoder(w)
	if r.Method == "GET" {
		rows, err := a.snapshots("global")
		legacy, e := a.legacySnapshots()
		p, settingsErr := a.backupPolicy()
		if err != nil || e != nil || settingsErr != nil {
			w.WriteHeader(500)
			return
		}
		out.Encode(map[string]any{"items": rows, "legacy": legacy, "legacyRevision": legacyRevision(legacy), "policy": a.backupSummary(p)})
		return
	}
	if in.Action == "backup" && in.ID == "" {
		if err := a.backupCurrent("manual", time.Now()); err != nil {
			w.WriteHeader(500)
			return
		}
		a.event("config_backup", "", 200, 0, "all")
		w.Write([]byte("{}"))
		return
	}
	if in.Action == "cleanup" && strings.HasPrefix(in.ID, "old-") {
		a.cleanLegacy(w, in.ID, r.Header.Get("If-Match"))
		return
	}
	if in.ID == "" || in.Action != "delete" && in.Action != "preview" && in.Action != "restore" {
		w.WriteHeader(400)
		return
	}
	var rows []snapshotInfo
	var err error
	if strings.HasPrefix(in.ID, "old-") {
		rows, err = a.legacySnapshots()
	} else {
		rows, err = a.snapshots("global")
	}
	if err != nil {
		w.WriteHeader(500)
		return
	}
	i := slices.IndexFunc(rows, func(row snapshotInfo) bool { return row.ID == in.ID })
	if i < 0 {
		w.WriteHeader(404)
		return
	}
	row := rows[i]
	if in.Action == "delete" {
		if len(row.Legacy) > 0 || r.Header.Get("If-Match") != row.Token {
			w.WriteHeader(409)
			return
		}
		path, err := a.snapshotPath("global", row.ID)
		if err != nil || os.Remove(path) != nil {
			w.WriteHeader(500)
			return
		}
		a.event("config_delete", "", 200, 0, "all")
		w.Write([]byte("{}"))
		return
	}
	current, err := a.captureConfig()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	target, err := a.restoreTarget(row, current)
	if err != nil {
		w.WriteHeader(422)
		return
	}
	// Bind confirmation to the preview, including legacy membership and both
	// sets of values. A changed source or live configuration needs a new review.
	raw, err := json.Marshal([]any{row.ID, row.Legacy, current, target})
	if err != nil {
		w.WriteHeader(500)
		return
	}
	revision := contentRevision(raw)
	changes := backupDiff(current, target)
	if in.Action == "preview" {
		out.Encode(map[string]any{"revision": revision, "changes": changes})
		return
	}
	if r.Header.Get("If-Match") != revision || len(changes) == 0 {
		w.WriteHeader(409)
		return
	}
	if err = a.restoreConfig(current, target); err != nil {
		a.event("restore_failed", "", 500, 0, "all")
		w.WriteHeader(500)
		return
	}
	a.event("config_restore", "", 200, 0, "all")
	w.Write([]byte("{}"))
}
