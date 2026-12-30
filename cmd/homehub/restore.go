package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"time"
)

// The journal is local and temporary. It preserves the original bytes, including
// whether a file existed, so rollback does not rewrite a legacy configuration.
const restoreJournal = ".homehub-restore.json"

type restoreFile struct {
	Before []byte
	After  string
}

func (a *App) configPath(kind string) string {
	if kind == "services" {
		return a.file
	}
	return a.dataPath(kind + ".json")
}

func readRestoreFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2*maxBackupBytes {
		return nil, badSnapshot
	}
	return os.ReadFile(path)
}

// Called before loading the service list and after any failed publish. Only
// undo files still holding exactly the value this transaction wrote.
func (a *App) recoverRestore() error {
	path := a.dataPath(restoreJournal)
	raw, err := readRestoreFile(path)
	if err != nil || raw == nil {
		return err
	}
	var undo map[string]restoreFile
	if !decodeSettings(bytes.NewReader(raw), &undo) || len(undo) == 0 {
		return badSnapshot
	}
	for kind, f := range undo {
		if !slices.Contains(historyKinds, kind) || !validServiceRevision(f.After) {
			return badSnapshot
		}
	}
	for kind, f := range undo {
		file := a.configPath(kind)
		data, err := readRestoreFile(file)
		if err != nil {
			return err
		}
		if bytes.Equal(data, f.Before) && (data == nil) == (f.Before == nil) {
			continue
		}
		if data == nil || contentRevision(data) != f.After {
			return badSnapshot
		}
		if f.Before == nil {
			err = os.Remove(file)
		} else {
			err = writePrivate(file, f.Before)
		}
		if err != nil {
			return err
		}
	}
	return os.Remove(path)
}

// Services and runtime are held in memory. Never replace a file that was
// edited outside the application while the in-memory copy stayed unchanged.
func (c globalConfig) matchesDisk(kind string, data []byte) bool {
	switch kind {
	case "services":
		var ss []Service
		return decodeSettings(bytes.NewReader(data), &ss) && slices.Equal(ss, c.Services)
	case "runtime":
		if data == nil {
			return c.Runtime == defaultRuntime()
		}
		r := RuntimeConfig{LogDays: defaultRuntime().LogDays}
		return decodeSettings(bytes.NewReader(data), &r) && r == c.Runtime
	}
	return true
}

func (a *App) publishRestore(current globalConfig, files map[string][]byte) error {
	path := a.dataPath(restoreJournal)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return badSnapshot
	}
	undo := make(map[string]restoreFile, len(files))
	for kind, next := range files {
		if !slices.Contains(historyKinds, kind) {
			return badSnapshot
		}
		old, err := readRestoreFile(a.configPath(kind))
		if err != nil {
			return err
		}
		if !current.matchesDisk(kind, old) {
			return badSnapshot
		}
		undo[kind] = restoreFile{old, contentRevision(next)}
	}
	raw, err := json.Marshal(undo)
	if err != nil || len(raw) > 2*maxBackupBytes {
		return badSnapshot
	}
	if err = writePrivate(path, raw); err != nil {
		return err
	}
	for _, kind := range historyKinds {
		if data, ok := files[kind]; ok {
			if err = writePrivate(a.configPath(kind), data); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil {
		if rollbackErr := a.recoverRestore(); rollbackErr != nil {
			return rollbackErr
		}
	}
	return err
}

func (a *App) restoreConfig(old, next globalConfig) error {
	files := make(map[string][]byte)
	for kind, pair := range map[string][2]any{
		"bookmarks": {old.Bookmarks, next.Bookmarks},
		"site":      {old.Site, next.Site},
		"services":  {old.Services, next.Services},
		"runtime":   {old.Runtime, next.Runtime},
	} {
		if reflect.DeepEqual(pair[0], pair[1]) {
			continue
		}
		data, err := json.Marshal(pair[1])
		if err != nil {
			return err
		}
		files[kind] = data
	}
	if len(files) == 0 {
		return nil
	}
	if err := a.storeBackup(old, "restore", time.Now()); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.runtimeMu.Lock()
	defer a.runtimeMu.Unlock()
	if files["bookmarks"] != nil {
		defer a.pauseChecks()()
	}
	if err := a.publishRestore(old, files); err != nil {
		return err
	}
	if files["runtime"] != nil {
		a.runtimeConfig, a.runtimeReady = next.Runtime, true
	}
	if files["services"] != nil {
		// Leave credentials alone. savedLogin only accepts the exact device binding.
		a.useServices(next.Services)
	} else if files["runtime"] != nil {
		a.wakeMonitor()
	}
	if files["bookmarks"] != nil {
		a.pruneBookmarkIcons(next.Bookmarks)
	}
	return nil
}
