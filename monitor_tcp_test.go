package main

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
)

func TestMonitorTCPComparisonAndReset(t *testing.T) {
	monitor := func(url string, result Probe) monitorEntry {
		return monitorEntry{Target: Service{URL: url}, Result: result, CheckedAt: "2026-12-17T08:16:39Z"}
	}
	timeout := Probe{Error: "timeout", ErrorStage: "tcp_connect", TCPResult: "no_connection_before_deadline"}
	next := map[string]monitorEntry{
		"nas":     monitor("http://192.168.2.5:5000", timeout),
		"alias":   monitor("http://192.168.2.5:5000/", Probe{Status: 200}),
		"router":  monitor("https://192.168.2.1", Probe{Error: "tls_certificate", ErrorStage: "tls_handshake"}),
		"lan":     monitor("http://192.168.2.2", Probe{Status: 403}),
		"other":   monitor("http://192.168.3.1", Probe{Status: 200}),
		"unknown": monitor("http://192.168.3.2", Probe{Error: "timeout", ErrorStage: "http_response"}),
		"v6":      monitor("http://[fd00::1]", Probe{Status: 200}),
	}
	src := netip.MustParseAddr("172.28.1.34")
	addrs := map[string]netip.Addr{
		"nas": src, "alias": src, "router": src, "lan": src,
		"other": netip.MustParseAddr("172.28.1.35"),
	}
	summarizeTCPPaths(next, nil, addrs)
	got := next["nas"].Result.TCPPath
	if got == nil || got.Source != "private" || got.Consecutive != 1 || got.Same["tls_handshake"] != 1 || got.Same["received_http"] != 1 || got.Different["received_http"] != 1 || got.Unknown["waiting_http"] != 1 || len(got.Unknown) != 1 {
		t.Fatalf("wrong peer classification: %+v", got)
	}
	if next["unknown"].Result.TCPPath != nil {
		t.Fatal("HTTP wait treated as connect failure")
	}
	b, _ := json.Marshal(next["nas"].Result)
	for _, val := range []string{"172.28", "192.168", "fd00", "nas", "router"} {
		if strings.Contains(string(b), val) {
			t.Fatal("peer or address leaked")
		}
	}
	entry := next["nas"]
	entry.CheckedAt = "2026-12-17T08:17:43Z"
	entry.Result = timeout
	again := map[string]monitorEntry{"nas": entry, "lan": next["lan"]}
	delete(addrs, "nas")
	summarizeTCPPaths(again, next, addrs)
	second := again["nas"].Result.TCPPath
	if second.Consecutive != 2 || second.FirstAt != got.FirstAt || second.LastAt != entry.CheckedAt || second.Source != "unknown" || len(second.Same) != 0 || second.Unknown["received_http"] != 1 || got.Consecutive != 1 {
		t.Fatalf("bad streak: %+v", second)
	}

	for _, prev := range []monitorEntry{
		monitor("http://192.168.2.5:5000", Probe{Status: 200}),
		monitor("http://192.168.2.5:5000", Probe{ErrorStage: "tcp_connect", Error: "connection_refused"}),
		monitor("http://192.168.2.5:5000", Probe{ErrorStage: "http_response", Error: "timeout"}),
		monitor("http://192.168.2.6:5000", next["nas"].Result),
	} {
		fresh := map[string]monitorEntry{"nas": entry}
		summarizeTCPPaths(fresh, map[string]monitorEntry{"nas": prev}, nil)
		if p := fresh["nas"].Result.TCPPath; p.Consecutive != 1 || p.FirstAt != entry.CheckedAt {
			t.Fatalf("stale streak: %+v", p)
		}
	}
}
