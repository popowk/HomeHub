package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Opt in only when replacing the standalone LAN relay. Keep the loopback
// server available for local health checks and the updater.
func (a *App) builtinEntry() (*http.Server, error) {
	p := a.lanRelay
	host := strings.TrimPrefix(p.origin, "http://")
	ip, port, ok := privateHTTPAuthority(host)
	if !p.enabled || !ok || ip != p.listener || !p.subnet.Contains(ip) || a.secure {
		return nil, errors.New("built-in entry requires a valid standalone LAN relay configuration")
	}
	return &http.Server{
		Addr:              net.JoinHostPort(ip.String(), strconv.Itoa(port)),
		Handler:           http.HandlerFunc(a.serveBuiltinEntry),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}, nil
}

type directLANClient struct{}

func (a *App) serveBuiltinEntry(w http.ResponseWriter, r *http.Request) {
	p := a.lanRelay
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr().Unmap()
	if err != nil || !p.enabled || ip == p.gateway || !p.subnet.Contains(ip) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	// This listener sees the actual TCP peer. Never accept legacy relay
	// credentials or client identity headers as proof of local access.
	r.Header.Del(lanRelayKeyHeader)
	r.Header.Del(lanRelayIPHeader)
	if ip == p.listener && len(r.Header.Values("X-Forwarded-Proto")) != 0 {
		if origin, reason := a.publicOrigin(r); reason != "" || origin == "" {
			http.Error(w, "HTTPS required", http.StatusForbidden)
			return
		}
	} else {
		if normalizedOrigin("http://"+r.Host, false) != p.origin || forwardingMetadata(r.Header) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if ip != p.listener {
			r = r.WithContext(context.WithValue(r.Context(), directLANClient{}, true))
		}
	}
	a.ServeHTTP(w, r)
}
