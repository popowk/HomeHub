package main

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeWorkspaceFiveWorkerRegistrationAndIsolation(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	const origin = "https://portal.test:19098"
	c := nativeHTTPSConfig{Origin: origin, Listen: "127.0.0.1:19098"}
	a := &App{file: filepath.Join(dir, "services.json"), origin: origin, disableSharedProxy: true, key: make([]byte, 32)}
	registrations := map[string]any{"origin": origin}
	var hits atomic.Int32
	expected := map[string]string{}
	for _, slot := range nativeWorkspaceSpecs {
		id := slot.config
		landing := ""
		if slot.kind == "pbh" {
			landing = "/dashboard"
		}
		up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); http.NotFound(w, r) }))
		t.Cleanup(up.Close)
		target := up.URL + landing
		a.services = append(a.services, Service{ID: id, Name: id, URL: target, Mode: "auto"})
		write(slot.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: up.Certificate().Raw}))
		registrations[slot.config] = map[string]string{"id": id, "url": target}
		expected[id] = slot.kind
	}
	// These records remain visible, but their original pages and presumed API
	// contracts must not be advertised as a working native worker.
	a.services = append(a.services, Service{ID: "dpanel", Name: "DPanel", URL: "https://192.0.2.20", Mode: "auto"}, Service{ID: "ikuai", Name: "iKuai", URL: "https://192.0.2.21", Mode: "auto"})
	b, e := json.Marshal(registrations)
	if e != nil {
		t.Fatal(e)
	}
	write(nativeWorkspaceConfig, b)
	workspace, e := a.loadNativeWorkspace(c)
	if e != nil || workspace == nil {
		t.Fatalf("five live worker harness: %v", e)
	}
	defer workspace.close()
	a.mu.RLock()
	options := workspace.optionsLocked()
	a.mu.RUnlock()
	if len(a.services) != 7 || len(options) != len(expected) || len(workspace.portal.workers) != 5 {
		t.Fatalf("services/workers: %d/%v", len(a.services), options)
	}
	pids := map[int]bool{os.Getpid(): true}
	for id, kind := range expected {
		if options[id] != kind {
			t.Fatalf("wrong service kind: %s -> %s", id, options[id])
		}
		w := workspace.portal.workers[kind]
		if w == nil || w.cmd.Process == nil || pids[w.cmd.Process.Pid] {
			t.Fatalf("not isolated: %s", kind)
		}
		pids[w.cmd.Process.Pid] = true
		owner := w.scope("synthetic-gateway-owner")
		if got, err := w.call(t.Context(), isolatedCall{Op: "bind", Owner: owner}); err != nil || got.Status != 200 {
			t.Fatalf("%s bind: %+v %v", kind, got, err)
		}
		got, err := w.call(t.Context(), isolatedCall{Op: kind + ".open", Owner: owner})
		if err != nil || got.Status != 200 {
			t.Fatalf("%s prepare: %+v %v", kind, got, err)
		}
		if kind != "q" && kind != "j" && got.State != "auth_required" {
			t.Fatalf("%s tried to authenticate automatically: %+v", kind, got)
		}
		bad := kind + ".unlisted"
		if got, err := w.call(t.Context(), isolatedCall{Op: bad, Owner: owner}); err != nil || got.Status != 400 {
			t.Fatalf("%s accepted arbitrary action: %+v %v", kind, got, err)
		}
	}
	// This handle belongs to the specific fixture-owned worker just spawned
	// above (never PID discovery or a signal by process name).
	failed := workspace.portal.workers["pbh"]
	if e := failed.cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-failed.done:
	case <-time.After(2 * time.Second):
		t.Fatal("fixture child did not exit")
	}
	if _, e := failed.call(t.Context(), isolatedCall{Op: "ready"}); e == nil {
		t.Fatal("failed worker still available")
	}
	for _, kind := range []string{"q", "j", "openwrt", "dsm"} {
		w := workspace.portal.workers[kind]
		if got, e := w.call(t.Context(), isolatedCall{Op: kind + ".open", Owner: w.scope("synthetic-gateway-owner")}); e != nil || got.Status != 200 || !pids[w.cmd.Process.Pid] {
			t.Fatalf("unrelated worker %s failed or restarted: %v", kind, e)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("gateway registration, open or rejected operation sent an unauthorized request upstream")
	}
	workspace.close()
	for kind, w := range workspace.portal.workers {
		select {
		case <-w.done:
		default:
			t.Errorf("%s did not exit on fixture shutdown", kind)
		}
	}
}
