package main

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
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

// A toolbar embedded in a proxied device uses the saved launch path.
// Only a user navigation to HA's registered entry may leave HomeHub.
func (a *App) assistantLaunch(r *http.Request, s Service) bool {
	if s.Mode != "auto" || r.Method != "GET" || r.URL.Path != deviceLaunchPath(s) || r.URL.RawQuery != "" || r.URL.RawPath != "" || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return false
	}
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" && d != "document" {
		return false
	}
	match := func(x string) bool {
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "home assistant", "homeassistant", "home_assistant", "home-assistant":
			return true
		}
		return false
	}
	if !match(s.Name) && !match(s.ID) {
		return false
	}
	device, err := url.Parse(s.URL)
	portal, e := url.Parse(a.expectedOrigin(r))
	return err == nil && e == nil && device.Hostname() != portal.Hostname() && a.localDeviceEntry(r)
}
