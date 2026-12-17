//go:build linux && !386

package main

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

// Linux UAPI struct tcp_info prefix through tcpi_segs_in. The kernel returns
// the supported length. No metrics beyond that fixed prefix are collected.
func readSocketTCPInfo(fd int, out *tcpConnectEvidence) {
	var info [144]byte
	n := uint32(len(info))
	_, _, err := syscall.Syscall6(syscall.SYS_GETSOCKOPT, uintptr(fd), syscall.IPPROTO_TCP, syscall.TCP_INFO,
		uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&n)), 0)
	if err != 0 || n < 3 || n > uint32(len(info)) {
		return
	}
	state := info[0]
	switch state {
	case 1:
		out.KernelState = "established"
	case 2:
		out.KernelState = "syn_sent"
	case 3:
		out.KernelState = "syn_received"
	case 7:
		out.KernelState = "closed"
	default:
		out.KernelState = "other"
	}
	// The retransmission timer's retry count is not an on-the-wire count.
	if state == 2 || state == 3 {
		v := info[2]
		out.SynTimeouts = &v
	}
	if n >= 144 {
		sent := binary.NativeEndian.Uint32(info[136:140])
		received := binary.NativeEndian.Uint32(info[140:144])
		out.SegmentsOut = &sent
		out.SegmentsIn = &received
	}
}
