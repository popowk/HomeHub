package main

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
)

// Auto's proxy leg uses exactly the same checks, URL adaptation, and
// per-device cookie handling as an explicitly selected adaptive proxy.
func adaptiveDeviceMode(mode string) bool {
	return mode == adaptiveMode || mode == "auto"
}

// localDeviceEntry is only a UI routing hint, never an authorization grant.
// A reverse proxy's private socket address alone does not place the browser
// on the device LAN, and browser-supplied forwarding headers are not trusted.
func (a *App) localDeviceEntry(r *http.Request) bool {
	if decision, configured := a.lanHTTPRelayDecision(r); configured {
		return decision == "allowed_subnet"
	}
	if forwardingMetadata(r.Header) {
		return false
	}
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	origin := normalizedOrigin(scheme+r.Host, false)
	if origin == "" || origin != a.expectedOrigin(r) {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host, err := netip.ParseAddr(u.Hostname())
	if err != nil || !host.IsPrivate() || host.Zone() != "" {
		return false
	}
	raw, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	peer, err := netip.ParseAddr(raw)
	if err != nil || !peer.Unmap().IsPrivate() || peer.Zone() != "" || peer.Unmap() == host.Unmap() {
		return false
	}
	if a.allowLANHTTPAdapt(r) {
		return true // A saved LAN policy already verified the direct ingress.
	}
	host = host.Unmap()
	peer = peer.Unmap()
	bits := 64
	if host.Is4() {
		bits = 24
	}
	prefix, err := host.Prefix(bits)
	return err == nil && prefix.Contains(peer)
}
