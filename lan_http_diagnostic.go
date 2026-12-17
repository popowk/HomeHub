package main

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Authorization says "not_configured" when there is no policy yet. Report
// why the one-click setup is blocked without storing any IP/port or header.
type lanSetupDiagnostic struct {
	Reason        string         `json:"reason"`
	Entry         string         `json:"entry"`
	Peer          string         `json:"socket_peer"`
	Relation      string         `json:"peer_vs_entry"`
	HasForwarding bool           `json:"forwarding_metadata"`
	SocketPath    *lanSocketPath `json:"socket_path,omitempty"`
}

func requestHostIP(authority string) netip.Addr {
	host, _, err := net.SplitHostPort(authority)
	if err != nil {
		host = strings.Trim(authority, "[]")
	}
	ip, _ := netip.ParseAddr(host)
	return ip
}

func lanRemoteIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	ip, _ := netip.ParseAddr(host)
	return ip
}

func lanIPKind(ip netip.Addr) string {
	switch {
	case !ip.IsValid():
		return "not_literal_ip"
	case ip.Is4In6():
		return "mapped_ipv4"
	case ip.IsLoopback():
		return "loopback"
	case !ip.Is4():
		return "ipv6"
	case ip.IsPrivate():
		return "private_ipv4"
	default:
		return "other_ipv4"
	}
}

func appLANSetupDiagnostic(r *http.Request, reason string) lanSetupDiagnostic {
	if reason == "" {
		reason = "ready"
	}
	entry, peer := requestHostIP(r.Host), lanRemoteIP(r.RemoteAddr)
	d := lanSetupDiagnostic{Reason: reason, Entry: lanIPKind(entry), Peer: lanIPKind(peer), Relation: "unknown", HasForwarding: forwardingMetadata(r.Header)}
	if !peer.IsValid() {
		d.Peer = "invalid"
	}
	if entry.Is4() && peer.Is4() {
		d.Relation = "outside_24"
		if entry == peer {
			d.Relation = "same_address"
		} else if netip.PrefixFrom(entry, 24).Contains(peer) {
			d.Relation = "same_24"
		}
	}
	// Summaries are polled by the logs and settings screens. Read local
	// network facts only on a failed setup operation or explicit ZIP export.
	if r.URL.Path == "/api/lan-http" || r.URL.Path == "/api/diagnostics.zip" {
		switch reason {
		case "peer_outside_auto_scope", "peer_outside_configured_subnet", "peer_is_listener", "peer_is_loopback", "peer_not_private_ipv4":
			d.SocketPath = captureLANSocketPath(r)
		}
	}
	return d
}

func (a *App) recordLANSetupFailure(kind string, status int, d lanSetupDiagnostic) {
	if d.Reason == "ready" || d.Reason == "managed_by_container" || d.Reason == "https_entry" {
		return
	}
	// Share the fixed-category auth-event throttle without logging every
	// view of the setup screen. No request values are used as map keys.
	key := kind + ":" + d.Reason
	detail := d.Reason + ";entry=" + d.Entry + ";socket_peer=" + d.Peer + ";peer_vs_entry=" + d.Relation + ";forwarding=" + strconv.FormatBool(d.HasForwarding)
	if p := d.SocketPath; p != nil {
		// Keep distinct failure paths within the throttle window.
		key += ":" + p.PeerRelation + ":" + p.GatewayRelation
		detail += ";socket_local=" + p.LocalAddr + ";entry_vs_socket_local=" + p.EntryRelation + ";local_interface=" + p.InterfaceKind + ";peer_vs_interface=" + p.PeerRelation + ";peer_vs_default_gateway=" + p.GatewayRelation
	}
	a.authDiagMu.Lock()
	if a.authDiag == nil {
		a.authDiag = map[string]time.Time{}
	}
	if time.Since(a.authDiag[key]) < 30*time.Second {
		a.authDiagMu.Unlock()
		return
	}
	a.authDiag[key] = time.Now()
	a.authDiagMu.Unlock()
	a.event(kind, "", status, 0, detail)
}
