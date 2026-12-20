package main

import (
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

const (
	lanRelayKeyEnv     = "HOMEHUB_LAN_RELAY_KEY"
	lanRelaySubnetEnv  = "HOMEHUB_LAN_RELAY_SUBNET"
	lanRelayGatewayEnv = "HOMEHUB_LAN_RELAY_GATEWAY"
	lanRelayKeyHeader  = "X-HomeHub-LAN-Relay"
	lanRelayIPHeader   = "X-HomeHub-LAN-Client"
)

type lanHTTPRelay struct {
	key      string
	origin   string
	listener netip.Addr
	gateway  netip.Addr
	subnet   netip.Prefix
	enabled  bool
	invalid  bool
}

// This is an explicit, operator-managed exception for a dedicated same-host
// Nginx listener on a trusted LAN. Neither a loopback socket nor an IP
// supplied by a request header is sufficient on its own. Do not configure
// the listener as a public ingress; this does not encrypt HTTP sessions.
func configureLANHTTPRelay(key, scope, gateway, origin string, standalone, loopback, insecure bool) lanHTTPRelay {
	if key == "" && scope == "" && gateway == "" {
		return lanHTTPRelay{}
	}
	invalid := lanHTTPRelay{invalid: true}
	if !standalone || !loopback || !insecure || len(key) != 64 {
		return invalid
	}
	if _, err := hex.DecodeString(key); err != nil || key != strings.ToLower(key) {
		return invalid
	}
	authority, ok := strings.CutPrefix(origin, "http://")
	if !ok || normalizedOrigin(origin, false) != origin {
		return invalid
	}
	ip, _, ok := privateHTTPAuthority(authority)
	prefix, err := parseLANHTTPSubnet(scope)
	gw, gwValid := privateIPv4(gateway)
	if !ok || err != nil || !prefix.IsValid() || !prefix.Contains(ip) || !gwValid || gw == ip || !prefix.Contains(gw) {
		return invalid
	}
	return lanHTTPRelay{key: key, origin: origin, listener: ip, gateway: gw, subnet: prefix, enabled: true}
}

func (a *App) lanHTTPRelayDecision(r *http.Request) (string, bool) {
	p := a.lanRelay
	if !p.enabled && !p.invalid {
		return "", false
	}
	if p.invalid {
		return "invalid_lan_relay_config", true
	}
	if r.TLS != nil || a.secure {
		return "lan_relay_requires_http", true
	}
	if r.Context().Value(directLANClient{}) == true {
		return "allowed_subnet", true
	}
	raw, _, err := net.SplitHostPort(r.RemoteAddr)
	peer, parseErr := netip.ParseAddr(raw)
	if err != nil || parseErr != nil || peer.Zone() != "" || peer.Unmap() != netip.MustParseAddr("127.0.0.1") {
		return "lan_relay_peer_untrusted", true
	}
	if origin := normalizedOrigin("http://"+r.Host, false); origin != p.origin {
		return "request_host_mismatch", true
	}
	if forwardingMetadata(r.Header) {
		return "forwarding_headers_present", true
	}
	key, oneKey := oneProxyValue(r, lanRelayKeyHeader)
	if !oneKey || subtle.ConstantTimeCompare([]byte(key), []byte(p.key)) != 1 {
		return "lan_relay_identity_unverified", true
	}
	client, oneClient := oneProxyValue(r, lanRelayIPHeader)
	ip, valid := privateIPv4(client)
	if !oneClient || !valid || ip == p.listener || ip == p.gateway || !p.subnet.Contains(ip) {
		return "lan_relay_client_out_of_scope", true
	}
	// Reuse the existing proxy-ready path after ingress verification.
	return "allowed_subnet", true
}

func isLANRelayHeader(s string) bool {
	n := strings.ReplaceAll(strings.ToLower(s), "_", "-")
	return n == "x-homehub-lan-relay" || n == "x-homehub-lan-client"
}
