//go:build linux

package main

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"syscall"
)

// Linux rtnetlink UAPI values not exposed by syscall.
const (
	rtaMark        = 16
	rtaVia         = 18
	rtaUID         = 25
	rtaIPProto     = 27
	rtaSourcePort  = 28
	rtaDestPort    = 29
	rtaNextHopID   = 30
	ndaDestination = 1
)

// One bounded, non-blocking read of data returned by the local kernel.
// This IPC never sends an IP/ARP packet or requests a route/neighbor change.
func queryLocalRoute(req, want uint16, request []byte) ([]byte, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	b := make([]byte, syscall.NLMSG_HDRLEN, syscall.NLMSG_HDRLEN+len(request))
	binary.NativeEndian.PutUint32(b, uint32(syscall.NLMSG_HDRLEN+len(request)))
	binary.NativeEndian.PutUint16(b[4:], req)
	binary.NativeEndian.PutUint16(b[6:], syscall.NLM_F_REQUEST)
	binary.NativeEndian.PutUint32(b[8:], 1)
	b = append(b, request...)
	if err = syscall.Sendto(fd, b, syscall.MSG_DONTWAIT, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return nil, err
	}
	var response [4096]byte
	n, sa, err := syscall.Recvfrom(fd, response[:], syscall.MSG_DONTWAIT|syscall.MSG_TRUNC)
	if err != nil {
		return nil, err
	}
	sender, ok := sa.(*syscall.SockaddrNetlink)
	if !ok || sender.Pid != 0 || sender.Groups != 0 || n < syscall.NLMSG_HDRLEN || n > len(response) {
		return nil, syscall.EINVAL
	}
	msgs, err := syscall.ParseNetlinkMessage(response[:n])
	if err != nil {
		return nil, err
	}
	for _, m := range msgs {
		if m.Header.Seq != 1 {
			continue
		}
		if m.Header.Type == want {
			return m.Data, nil
		}
		if m.Header.Type == syscall.NLMSG_ERROR && len(m.Data) >= 4 {
			if n := int32(binary.NativeEndian.Uint32(m.Data)); n < 0 {
				return nil, syscall.Errno(-n)
			}
		}
	}
	return nil, syscall.EINVAL
}

func appendRouteAttr(buf []byte, typ uint16, value []byte) []byte {
	n := syscall.SizeofRtAttr + len(value)
	start := len(buf)
	buf = append(buf, make([]byte, (n+3)&^3)...)
	binary.NativeEndian.PutUint16(buf[start:], uint16(n))
	binary.NativeEndian.PutUint16(buf[start+2:], typ)
	copy(buf[start+syscall.SizeofRtAttr:], value)
	return buf
}

func sampleLocalRoute(src, dst netip.AddrPort, mark uint32, e *tcpConnectEvidence) {
	s, d := src.Addr(), dst.Addr()
	family, bits := byte(syscall.AF_INET), byte(32)
	if d.Is6() {
		family, bits = syscall.AF_INET6, 128
	}
	q := make([]byte, syscall.SizeofRtMsg, 112)
	q[0], q[1], q[2] = family, bits, bits
	q = appendRouteAttr(q, syscall.RTA_SRC, s.AsSlice())
	q = appendRouteAttr(q, syscall.RTA_DST, d.AsSlice())
	q = appendRouteAttr(q, rtaIPProto, []byte{syscall.IPPROTO_TCP})
	q = appendRouteAttr(q, rtaSourcePort, binary.BigEndian.AppendUint16(nil, src.Port()))
	q = appendRouteAttr(q, rtaDestPort, binary.BigEndian.AppendUint16(nil, dst.Port()))
	q = appendRouteAttr(q, rtaUID, binary.NativeEndian.AppendUint32(nil, uint32(os.Geteuid())))
	if mark != 0 {
		q = appendRouteAttr(q, rtaMark, binary.NativeEndian.AppendUint32(nil, mark))
	}
	r, err := queryLocalRoute(syscall.RTM_GETROUTE, syscall.RTM_NEWROUTE, q)
	if err != nil {
		return
	}
	route, hop, index := classifyLocalRoute(r, family, d)
	e.LocalRoute = route
	if route == "local" {
		e.NextHopNeighbor = "not_applicable"
		return
	}
	if index == 0 || !hop.IsValid() {
		return
	}
	// RTM_GETNEIGH reads an existing neighbor cache entry; it does not
	// create/probe a neighbor. Match the selected next hop, not always NAS.
	n := make([]byte, 12, 32) // struct ndmsg.
	n[0] = family
	binary.NativeEndian.PutUint32(n[4:], index)
	n = appendRouteAttr(n, ndaDestination, hop.AsSlice())
	want, err := queryLocalRoute(syscall.RTM_GETNEIGH, syscall.RTM_NEWNEIGH, n)
	if errors.Is(err, syscall.ENOENT) {
		e.NextHopNeighbor = "not_in_cache"
		return
	}
	if err != nil || len(want) < 12 || want[0] != family || binary.NativeEndian.Uint32(want[4:]) != index {
		return
	}
	e.NextHopNeighbor = classifyNeighbor(binary.NativeEndian.Uint16(want[8:]))
}

// This is a fresh kernel lookup for the attempted pre-NAT tuple, not proof
// the route was identical earlier, or that a packet left the host.
func classifyLocalRoute(data []byte, family byte, dst netip.Addr) (string, netip.Addr, uint32) {
	unknown := netip.Addr{}
	if len(data) < syscall.SizeofRtMsg || data[0] != family {
		return "unknown", unknown, 0
	}
	if data[7] == syscall.RTN_LOCAL {
		return "local", unknown, 0
	}
	if data[7] != syscall.RTN_UNICAST || len(data[syscall.SizeofRtMsg:])%4 != 0 {
		return "unknown", unknown, 0
	}
	attrs, err := syscall.ParseNetlinkRouteAttr(&syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: syscall.RTM_NEWROUTE}, Data: data})
	if err != nil {
		return "unknown", unknown, 0
	}
	hop := dst
	var index uint32
	route := "on_link"
	for _, a := range attrs {
		switch a.Attr.Type {
		case syscall.RTA_OIF:
			if len(a.Value) != 4 {
				return "unknown", unknown, 0
			}
			index = binary.NativeEndian.Uint32(a.Value)
		case syscall.RTA_GATEWAY:
			ip, ok := netip.AddrFromSlice(a.Value)
			if !ok || ip.BitLen() != dst.BitLen() || ip.IsUnspecified() {
				return "unknown", unknown, 0
			}
			hop, route = ip, "via_gateway"
		case syscall.RTA_MULTIPATH, rtaVia, rtaNextHopID:
			// Never guess the effective next hop for a complex route.
			return "unknown", unknown, 0
		}
	}
	if index == 0 {
		return "unknown", unknown, 0
	}
	return route, hop, index
}

func classifyNeighbor(state uint16) string {
	switch state {
	case 0x01:
		return "incomplete"
	case 0x02:
		return "reachable"
	case 0x04:
		return "stale"
	case 0x08, 0x10:
		return "checking"
	case 0x20:
		return "failed"
	case 0x40, 0x80:
		return "static_or_noarp"
	default:
		return "unknown"
	}
}
