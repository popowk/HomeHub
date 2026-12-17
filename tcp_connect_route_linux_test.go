//go:build linux

package main

import (
	"encoding/binary"
	"net/netip"
	"syscall"
	"testing"
)

func TestClassifyLocalRouteAndNeighbor(t *testing.T) {
	family := byte(syscall.AF_INET)
	dst := netip.MustParseAddr("192.168.2.5")
	gw := netip.MustParseAddr("172.20.0.1")
	h := make([]byte, syscall.SizeofRtMsg)
	h[0], h[7] = family, syscall.RTN_UNICAST
	onLink := appendRouteAttr(h, syscall.RTA_OIF, binary.NativeEndian.AppendUint32(nil, 13))
	offLink := appendRouteAttr(onLink, syscall.RTA_GATEWAY, gw.AsSlice())
	cases := []struct {
		data  []byte
		route string
		hop   netip.Addr
		index uint32
	}{
		{h, "unknown", netip.Addr{}, 0},
		{onLink, "on_link", dst, 13},
		{offLink, "via_gateway", gw, 13},
		{appendRouteAttr(onLink, rtaNextHopID, []byte{1, 0, 0, 0}), "unknown", netip.Addr{}, 0},
		{appendRouteAttr(onLink, syscall.RTA_GATEWAY, []byte{1, 2}), "unknown", netip.Addr{}, 0},
		{onLink[:len(onLink)-4], "unknown", netip.Addr{}, 0},
		{nil, "unknown", netip.Addr{}, 0},
	}
	for _, tc := range cases {
		if kind, hop, i := classifyLocalRoute(tc.data, family, dst); kind != tc.route || hop != tc.hop || i != tc.index {
			t.Fatalf("got route %q, wants %q", kind, tc.route)
		}
	}
	for state, want := range map[uint16]string{0x00: "unknown", 0x01: "incomplete", 0x02: "reachable", 0x04: "stale", 0x08: "checking", 0x10: "checking", 0x20: "failed", 0x40: "static_or_noarp", 0x80: "static_or_noarp", 0x03: "unknown"} {
		if kind := classifyNeighbor(state); kind != want {
			t.Fatal(state, kind, want)
		}
	}
}
