package main

import (
	"bufio"
	"encoding/binary"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

func readLANDefaultRoutes() ([]lanDefaultRoute, bool) {
	f, err := os.Open("/proc/self/net/route")
	if err != nil {
		return nil, false
	}
	defer f.Close()
	return parseLANDefaultRoutes(f)
}

// Linux exposes the namespace's IPv4 main route table here. It does not
// identify upstream routing rules or the browser's source before forwarding.
func parseLANDefaultRoutes(r io.Reader) ([]lanDefaultRoute, bool) {
	const maxRouteTable = 64 << 10
	limited := &io.LimitedReader{R: r, N: maxRouteTable + 1}
	scanner := bufio.NewScanner(limited)
	if !scanner.Scan() {
		return nil, false
	}
	head := strings.Fields(scanner.Text())
	if len(head) < 8 || head[0] != "Iface" || head[1] != "Destination" || head[2] != "Gateway" || head[7] != "Mask" {
		return nil, false
	}
	var routes []lanDefaultRoute
	for scanner.Scan() {
		row := strings.Fields(scanner.Text())
		if len(row) < 8 {
			return nil, false
		}
		if row[1] != "00000000" || row[7] != "00000000" {
			continue
		}
		flags, e1 := strconv.ParseUint(row[3], 16, 32)
		gateway, e2 := strconv.ParseUint(row[2], 16, 32)
		if e1 != nil || e2 != nil {
			return nil, false
		}
		const up, viaGateway, reject = 1, 2, 0x0200
		if flags&(up|viaGateway|reject) != up|viaGateway || gateway == 0 {
			continue
		}
		var bytes [4]byte
		binary.NativeEndian.PutUint32(bytes[:], uint32(gateway))
		routes = append(routes, lanDefaultRoute{iface: row[0], ip: netip.AddrFrom4(bytes)})
	}
	if scanner.Err() != nil || limited.N <= 0 {
		return nil, false
	}
	return routes, true
}
