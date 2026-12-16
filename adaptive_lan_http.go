package main

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

const lanHTTPClientEnv = "HOMEHUB_LAN_HTTP_ADAPT_CLIENTS"

func privateIPv4(raw string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(raw)
	return ip, err == nil && ip.Is4() && ip.IsPrivate()
}

func parseLANHTTPClients(raw string) (map[netip.Addr]struct{}, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 16 {
		return nil, errors.New("too many LAN HTTP clients")
	}
	clients := make(map[netip.Addr]struct{}, len(parts))
	for _, part := range parts {
		ip, valid := privateIPv4(strings.TrimSpace(part))
		if !valid {
			// No partial acceptance of lists with public, loopback, mapped IPv6,
			// network/prefix, wildcard, or otherwise malformed entries.
			return nil, errors.New("invalid LAN HTTP client")
		}
		clients[ip] = struct{}{}
	}
	return clients, nil
}

func privateHTTPAuthority(authority string) (netip.Addr, int, bool) {
	// In this mode the authority is a literal IPv4 (not a DNS name or IPv6).
	host, port, explicit := strings.Cut(authority, ":")
	ip, ok := privateIPv4(host)
	if !ok {
		return netip.Addr{}, 0, false
	}
	if !explicit {
		return ip, 80, true
	}
	n, err := strconv.Atoi(port)
	return ip, n, err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == port
}

func forwardingMetadata(h http.Header) bool {
	for name := range h {
		n := strings.ReplaceAll(strings.ToLower(name), "_", "-")
		switch n {
		case "forwarded", "via", "x-forwarded", "x-real-ip", "x-client-ip", "client-ip", "true-client-ip",
			"cf-connecting-ip", "cf-connecting-ipv6", "fastly-client-ip", "x-original-forwarded-for", "x-remote-ip",
			"x-original-host", "x-original-url", "x-rewrite-url":
			return true
		}
		if strings.HasPrefix(n, "x-forwarded-") {
			return true
		}
	}
	return false
}

func (a *App) allowLANHTTPAdapt(r *http.Request) bool {
	if a.secure || len(a.lanHTTPAdaptClients) == 0 || r.TLS != nil || forwardingMetadata(r.Header) {
		return false
	}
	origin, err := url.Parse(a.origin)
	if err != nil || origin.Scheme != "http" || origin.User != nil || origin.Opaque != "" ||
		origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return false
	}
	listenerIP, listenerPort, ok := privateHTTPAuthority(origin.Host)
	if !ok {
		return false
	}
	hostIP, hostPort, ok := privateHTTPAuthority(r.Host)
	if !ok || hostIP != listenerIP || hostPort != listenerPort {
		return false
	}
	// Use the remote address supplied by the server socket, never a client or
	// proxy header. A deployment that replaces the browser peer with a bridge
	// or reverse proxy cannot opt that substitute address into the allowlist.
	rawPeer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	peer, ok := privateIPv4(rawPeer)
	if !ok || peer == listenerIP {
		return false
	}
	_, allowed := a.lanHTTPAdaptClients[peer]
	return allowed
}
