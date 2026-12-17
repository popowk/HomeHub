//go:build linux

package main

import (
	"net"
	"net/netip"
	"syscall"
)

// Keep a short-lived, close-on-exec reference to the monitor's OWN socket.
// After an unsuccessful DialContext the Go descriptor is already closed;
// getsockname on this reference can still tell us the pre-NAT source of a
// pending TCP connect. Never bind, send, retry, or open a second connection.
// Failure to observe must not change whether the real connection succeeds.
func watchDialSocket(d *net.Dialer) func(netip.AddrPort, bool) probeDialObservation {
	fd := -1
	d.Control = func(_, _ string, raw syscall.RawConn) error {
		// Targets are literal IPs, so there are no concurrent address races.
		// Release the prior reference if the dialer retries a local bind.
		if fd >= 0 {
			_ = syscall.Close(fd)
			fd = -1
		}
		_ = raw.Control(func(s uintptr) {
			n, _, errno := syscall.Syscall(syscall.SYS_FCNTL, s, syscall.F_DUPFD_CLOEXEC, 0)
			if errno == 0 {
				fd = int(n)
			}
		})
		return nil
	}
	return func(peer netip.AddrPort, timedOut bool) probeDialObservation {
		if fd < 0 {
			return probeDialObservation{}
		}
		var source netip.AddrPort
		s, _ := syscall.Getsockname(fd)
		switch a := s.(type) {
		case *syscall.SockaddrInet4:
			source = netip.AddrPortFrom(netip.AddrFrom4(a.Addr), uint16(a.Port))
		case *syscall.SockaddrInet6:
			source = netip.AddrPortFrom(netip.AddrFrom16(a.Addr).Unmap(), uint16(a.Port))
		}
		result := probeDialObservation{src: source.Addr()}
		if !timedOut {
			_ = syscall.Close(fd)
			return result
		}
		evidence := unknownTCPConnectEvidence()
		readSocketTCPInfo(fd, &evidence)
		mark, markErr := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_MARK)
		_ = syscall.Close(fd)
		destination := peer.Addr().Unmap()
		if markErr == nil && source.Port() != 0 && result.src.IsValid() && !result.src.IsUnspecified() &&
			result.src.BitLen() == destination.BitLen() && peer.Addr().Zone() == "" &&
			(destination.IsPrivate() || destination.IsLoopback()) {
			sampleLocalRoute(source, netip.AddrPortFrom(destination, peer.Port()), uint32(mark), &evidence)
		}
		result.connect = &evidence
		return result
	}
}
