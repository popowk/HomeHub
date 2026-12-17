//go:build linux

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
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
	app := &App{services: []Service{
		{ID: "nas", URL: "http://" + ln.Addr().String(), Mode: "direct"},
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
	rec := httptest.NewRecorder()
	app.diagnostics(rec, httptest.NewRequest("GET", "http://hub/api/diagnostics", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !json.Valid(rec.Body.Bytes()) || !strings.Contains(body, "\"same_source\":{\"received_http\":1}") || strings.Contains(body, "127.0.0.") || hits.Load() != 1 {
		t.Fatal("missing or unsafe diagnostic result, or redundant connection")
	}
}
