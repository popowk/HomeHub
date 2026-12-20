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
	keep := map[string]int{"daily": 7, "change": 15, "manual": 5}[reason]
	if keep == 0 {
		return badSnapshot
	}
	var old []string
	for _, row := range rows {
		if row.Reason != reason {
			continue
		}
		if reason == "daily" && row.ID[:8] == stamp[:8] {
			return nil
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
func (a *App) dailySnapshots(now time.Time) {
	for _, kind := range historyKinds {
		unlock := a.lockHistory(kind)
		data, e := a.currentSection(kind)
		if e == nil {
			e = a.snapshot(kind, "daily", data, now)
		}
		unlock()
		if e != nil {
			a.event("backup_failed", "", 500, 0, kind)
		}
	}
}
func (a *App) historyLoop() {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	a.dailySnapshots(time.Now())
	for now := range ticker.C {
		a.dailySnapshots(now)
	}
}
func (a *App) readSnapshot(kind, id string) ([]byte, error) {
	if st, e := os.Lstat(a.backupDir()); e != nil || !st.IsDir() {
		return nil, badSnapshot
	}
	dir := a.historyDir(kind)
	if kind == "services" && backupNameRE.MatchString(id) {
		dir = a.backupDir()
	} else if !snapshotRE.MatchString(id) {
		return nil, badSnapshot
	}
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() {
		return nil, badSnapshot
	}
	path := filepath.Join(dir, id)
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
		return nil, badSnapshot
	}
	return os.ReadFile(path)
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
		var s siteSettings
		if !decodeSettings(bytes.NewReader(raw), &s) || !s.validText() || !s.Nav.valid(true) || !s.Hub.valid(false) || len(s.Logo) > 0 && !validLogo(s.Logo) {
			return badSnapshot
		}
		return a.saveSection(kind, raw)
	case "runtime":
		var c RuntimeConfig
		if !decodeSettings(bytes.NewReader(raw), &c) || !c.valid() {
			return badSnapshot
		}
		return a.saveRuntimeLocked(c)
	}
	return badSnapshot
}

func (a *App) historyAPI(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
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
	case "restore":
		data, e := a.readSnapshot(kind, in.ID)
		if e != nil {
			w.WriteHeader(404)
			return
		}
		if kind == "services" {
			// Always use the existing draft editor and its pin/credential safeguards.
			var ss []Service
			if !decodeSettings(bytes.NewReader(data), &ss) || ss == nil || validate(ss) != nil {
				w.WriteHeader(422)
				return
			}
			for i := range ss {
				ss[i].TLSPin = ""
				ss[i].TLSPinTarget = ""
				ss[i].IKuaiTLSTarget = ""
			}
			if a.preservePinsLocked(ss) != nil {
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
