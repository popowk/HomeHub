package main

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strings"
	"testing"
)

func TestLANDefaultRoutesReportOnlyUsableIPv4Gateways(t *testing.T) {
	const header = "Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT\n"
	gateway := netip.MustParseAddr("172.17.0.1").As4()
	wire := fmt.Sprintf("%08X", binary.NativeEndian.Uint32(gateway[:]))
	rows := header + "fixture-in 00000000 " + wire + " 0003 0 0 110 00000000 0 0 0\n" +
		"fixture-off 00000000 " + wire + " 0002 0 0 200 00000000 0 0 0\n" +
		"fixture-reject 00000000 " + wire + " 0203 0 0 300 00000000 0 0 0\n" +
		"fixture-on-link 00000000 00000000 0001 0 0 400 00000000 0 0 0\n" +
		"fixture-dest 00000000 " + wire + " 0003 0 0 500 000000FF 0 0 0\n" +
		"fixture-route 0100000A " + wire + " 0003 0 0 500 00000000 0 0 0\n"
	got, ok := parseLANDefaultRoutes(strings.NewReader(rows))
	if !ok || len(got) != 1 || got[0].iface != "fixture-in" || got[0].ip != netip.AddrFrom4(gateway) {
		t.Fatal("unexpected route fixture", got, ok)
	}
	for _, bad := range []string{"", "arbitrary input", header + "invalid", header + "iface 00000000 NOTHEX 0003 0 0 110 00000000 0 0 0\n", rows + strings.Repeat("fixture-route 0100000A "+wire+" 0003 0 0 500 00000000 0 0 0\n", 4000)} {
		if r, ok := parseLANDefaultRoutes(strings.NewReader(bad)); ok || len(r) != 0 {
			t.Fatal("partially read or invalid route data must stay unknown")
		}
	}
}
