//go:build linux

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Fill a private loopback listener's accept queue, not a real LAN device.
// The regular monitor must see the timed-out socket's pre-NAT source and a
// different loopback host's completed HTTP response in the very same round.
func TestMonitorTCPRealTimeout(t *testing.T) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 2)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	raw, err := ln.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var listenErr error
	if err := raw.Control(func(fd uintptr) { listenErr = syscall.Listen(int(fd), 0) }); err != nil || listenErr != nil {
		t.Fatalf("listen %v: %v", err, listenErr)
	}
	blocker, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	var hits atomic.Int32
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(200)
	}))
	defer ok.Close()
	app := &App{file: filepath.Join(t.TempDir(), "services.json"), key: []byte("test"), password: sha256.Sum256([]byte("1")), services: []Service{
		{ID: "nas", Name: "private-fixture-name", URL: "http://" + ln.Addr().String(), Mode: "direct"},
		{ID: "lan", URL: ok.URL, Mode: "direct"},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app.monitorRound(ctx)
	states := app.monitorSnapshot()
	if len(states) != 2 || hits.Load() != 1 {
		t.Fatalf("unexpected monitored request count: %d", hits.Load())
	}
	path := states[0].Probe.TCPPath
	if path == nil || path.Source != "loopback" || path.Same["received_http"] != 1 || states[0].State != "unreachable" || states[1].State != "reachable" {
		t.Fatalf("unexpected live classification: %+v, %+v", states, path)
	}
	evidence := states[0].Probe.TCPConnect
	if evidence == nil || (runtime.GOARCH != "386" && (evidence.KernelState != "syn_sent" || evidence.SynTimeouts == nil || *evidence.SynTimeouts < 1)) {
		t.Fatalf("unexpected timeout evidence: %+v", evidence)
	}
	if evidence.LocalRoute != "local" && evidence.LocalRoute != "unknown" {
		t.Fatalf("unexpected loopback route: %+v", evidence)
	}
	if evidence.LocalRoute == "local" && evidence.NextHopNeighbor != "not_applicable" {
		t.Fatalf("loopback cannot have an L2 next hop: %+v", evidence)
	}
	if states[1].Probe.TCPConnect != nil {
		t.Fatal("successful peer carried failure evidence")
	}
	// Follow the user-facing authenticated export path, including its ZIP.
	const base = "http://192.168.2.1:8098"
	request := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", base+"/api/diagnostics.zip", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}
	if unauthorized := request(nil); unauthorized.Code != 401 {
		t.Fatalf("unprotected diagnostics endpoint: %d", unauthorized.Code)
	}
	login := loginFlowRequest(app, base, "", "", "1")
	if login.Code != 303 {
		t.Fatal("login failed", login.Code)
	}
	cookie := login.Result().Cookies()[0]
	rec := request(cookie)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" || hits.Load() != 1 {
		t.Fatal("unsafe diagnostics export or redundant connection")
	}
	z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string][]string{
		"report.json": {"tcp_connect_evidence", "same_source", "received_http", evidence.KernelState, evidence.LocalRoute},
		"events.json": {"monitor_state", "stage=tcp_connect", "kernel_tcp=" + evidence.KernelState},
	}
	for _, file := range z.File {
		want, ok := expected[file.Name]
		if !ok {
			t.Fatal("unexpected diagnostics file", file.Name)
		}
		r, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		r.Close()
		if err != nil || !json.Valid(body) {
			t.Fatal("invalid export", file.Name)
		}
		for _, private := range []string{"127.0.0.", "192.168.2.1", "private-fixture-name", cookie.Value} {
			if bytes.Contains(body, []byte(private)) {
				t.Fatal("private data in", file.Name)
			}
		}
		for _, x := range want {
			if !strings.Contains(string(body), x) {
				t.Fatal("missing", x, "in", file.Name)
			}
		}
		delete(expected, file.Name)
	}
	if len(expected) != 0 || hits.Load() != 1 {
		t.Fatal("missing export or extra request")
	}
	t.Logf("kernel TCP=%s, local route=%s, next hop neighbor=%s", evidence.KernelState, evidence.LocalRoute, evidence.NextHopNeighbor)
}
