//go:build !linux

package main

import (
	"net"
	"net/netip"
)

// Do not infer a failed TCP socket's source from a UDP route lookup.
func watchDialSocket(*net.Dialer) func() netip.Addr {
	return func() netip.Addr { return netip.Addr{} }
}
