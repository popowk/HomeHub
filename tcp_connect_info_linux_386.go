//go:build linux && 386

package main

// Go's linux/386 syscall package does not expose the direct getsockopt number.
// Keep portability and omit only socket statistics on this architecture.
func readSocketTCPInfo(int, *tcpConnectEvidence) {}
