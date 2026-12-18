package main

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"sync/atomic"
)

// Only the monitoring round sees the local address; neither logs, probe JSON
// nor previous rounds retain it. HTTP may cancel before its dial goroutine exits.
type probeSource struct {
	atomic.Pointer[probeDialObservation]
}

func (o *probeSource) observe(d net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		peer, parseErr := netip.ParseAddrPort(addr)
		if parseErr != nil || d.Control != nil || d.ControlContext != nil {
			return d.DialContext(ctx, network, addr)
		}
		dialer := d
		finish := watchDialSocket(&dialer)
		conn, err := dialer.DialContext(ctx, network, addr)
		var timedOut bool
		if err != nil {
			switch tcpFailureResult(err) {
			case "no_connection_before_deadline", "kernel_timeout":
				timedOut = true
			}
		}
		sample := finish(peer, timedOut)
		if err == nil {
			if local, ok := conn.LocalAddr().(*net.TCPAddr); ok {
				sample.src = local.AddrPort().Addr().Unmap()
			}
		}
		if (sample.src.IsValid() && !sample.src.IsUnspecified()) || sample.connect != nil {
			o.Store(&sample)
		}
		return conn, err
	}
}

type tcpPathSummary struct {
	Consecutive int            `json:"consecutive_timeouts"`
	FirstAt     string         `json:"first_timeout_at"`
	LastAt      string         `json:"last_timeout_at"`
	Source      string         `json:"local_tcp_source"`
	Same        map[string]int `json:"same_source,omitempty"`
	Different   map[string]int `json:"different_source,omitempty"`
	Unknown     map[string]int `json:"unknown_source,omitempty"`
}

func tcpTimeout(p Probe) bool {
	return p.ErrorStage == "tcp_connect" && p.Error == "timeout" &&
		(p.TCPResult == "no_connection_before_deadline" || p.TCPResult == "kernel_timeout")
}

// Report transport milestones, not application health. Even HTTP 403 proves
// the peer sent a response. A bad certificate proves TCP reached TLS.
func peerStage(p Probe) string {
	switch {
	case p.Status > 0:
		return "received_http"
	case p.ErrorStage == "http_response":
		return "waiting_http"
	case p.ErrorStage == "http_send":
		return "sending_http"
	case p.ErrorStage == "tls_handshake":
		return "tls_handshake"
	case tcpTimeout(p):
		return "tcp_timeout"
	case p.ErrorStage == "tcp_connect":
		return "tcp_failed"
	default:
		return ""
	}
}

func monitorEndpoint(s Service) netip.Addr {
	u, err := url.Parse(s.URL)
	if err != nil {
		return netip.Addr{}
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return ip.Unmap()
}

// Only compare other host IPs from this same bounded round (max 64 services).
// Never infer the post-NAT source, a shared next hop, or a firewall verdict.
func summarizeTCPPaths(next, previous map[string]monitorEntry, sources map[string]netip.Addr) {
	hosts := make(map[string]netip.Addr, len(next))
	for id, entry := range next {
		hosts[id] = monitorEndpoint(entry.Target)
	}
	for id, entry := range next {
		if !tcpTimeout(entry.Result) {
			continue
		}
		source := sources[id]
		out := &tcpPathSummary{
			Consecutive: 1, FirstAt: entry.CheckedAt, LastAt: entry.CheckedAt,
			Source:    routeSourceClass(source),
			Same:      make(map[string]int),
			Different: make(map[string]int),
			Unknown:   make(map[string]int),
		}
		if old, ok := previous[id]; ok && old.Target == entry.Target && tcpTimeout(old.Result) && old.Result.TCPPath != nil {
			out.Consecutive += old.Result.TCPPath.Consecutive
			out.FirstAt = old.Result.TCPPath.FirstAt
		}
		for peerID, peer := range next {
			if !hosts[id].IsValid() || !hosts[peerID].IsValid() || hosts[id] == hosts[peerID] || hosts[id].BitLen() != hosts[peerID].BitLen() {
				continue
			}
			stage := peerStage(peer.Result)
			if stage == "" {
				continue
			}
			other := sources[peerID]
			switch {
			case !source.IsValid() || !other.IsValid():
				out.Unknown[stage]++
			case source == other:
				out.Same[stage]++
			default:
				out.Different[stage]++
			}
		}
		entry.Result.TCPPath = out
		next[id] = entry
	}
}
