package main

import "net/netip"

type tcpConnectEvidence struct {
	KernelState     string  `json:"kernel_tcp_state"`
	SynTimeouts     *uint8  `json:"syn_retry_timeouts,omitempty"`
	SegmentsOut     *uint32 `json:"tcp_segments_out,omitempty"`
	SegmentsIn      *uint32 `json:"tcp_segments_in,omitempty"`
	LocalRoute      string  `json:"local_route_lookup"`
	NextHopNeighbor string  `json:"local_next_hop_neighbor"`
}

func unknownTCPConnectEvidence() tcpConnectEvidence {
	return tcpConnectEvidence{KernelState: "unknown", LocalRoute: "unknown", NextHopNeighbor: "unknown"}
}

// Only safe categories are written to the event file. Counters remain in the
// latest probe snapshot so normal kernel retry jitter does not spam the log.
func (e *tcpConnectEvidence) logDetail() string {
	if e == nil {
		return ""
	}
	return ";kernel_tcp=" + e.KernelState + ";local_route_lookup=" + e.LocalRoute + ";local_next_hop_neighbor=" + e.NextHopNeighbor
}

type probeDialObservation struct {
	src     netip.Addr
	connect *tcpConnectEvidence
}
