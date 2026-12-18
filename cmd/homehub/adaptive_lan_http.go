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
const lanHTTPSubnetEnv = "HOMEHUB_LAN_HTTP_ADAPT_SUBNET"

var lanPrivateIPv4Ranges = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

func parseLANHTTPSubnet(raw string) (netip.Prefix, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return netip.Prefix{}, nil
	}
	subnet, err := netip.ParsePrefix(value)
	if err == nil && subnet.Addr().Is4() && subnet == subnet.Masked() {
		for _, network := range lanPrivateIPv4Ranges {
			// Check the entire range, not just the first address.
			if subnet.Bits() >= network.Bits() && network.Contains(subnet.Addr()) {
				return subnet, nil
			}
		}
	}
	return netip.Prefix{}, errors.New("invalid private LAN HTTP subnet")
}

func (a *App) lanHTTPAdaptConfigured() bool {
	return a.lanRelay.enabled || a.lanRelay.invalid || len(a.lanHTTPAdaptClients) > 0 || a.lanHTTPAdaptSubnet.IsValid() || a.appLANSettings().Origin!=""
}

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

// Return fixed reasons from the same checks which authorize LAN HTTP.
func (a *App) lanHTTPAdaptDecision(r *http.Request) string {
	if a.secure {
		return "secure_cookie_enabled"
	}
	if reason, configured := a.lanHTTPRelayDecision(r); configured {
		return reason
	}
	if !a.lanHTTPAdaptConfigured() {
		if a.lanHTTPClientConfigInvalid || a.lanHTTPSubnetConfigInvalid {
			return "invalid_lan_config"
		}
		return "not_configured"
	}
	if r.TLS != nil {
		return "request_uses_tls"
	}
	if !a.appLANManagedByEnv()&&a.appLANSettings().Origin!="" {
		if a.trustedLANHTTPOrigin(r)!=""{return "allowed_subnet"}
		return "app_lan_policy_unmet"
	}
	if forwardingMetadata(r.Header) {
		return "forwarding_headers_present"
	}
	origin, err := url.Parse(a.origin)
	if err != nil || origin.Scheme != "http" || origin.User != nil || origin.Opaque != "" ||
		origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return "origin_not_private_http"
	}
	listenerIP, listenerPort, ok := privateHTTPAuthority(origin.Host)
	if !ok {
		return "origin_not_private_http"
	}
	hostIP, hostPort, ok := privateHTTPAuthority(r.Host)
	if !ok || hostIP != listenerIP || hostPort != listenerPort {
		return "request_host_mismatch"
	}
	// Evaluate only the socket peer, never an address supplied by headers.
	rawPeer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "invalid_socket_peer"
	}
	peer, ok := privateIPv4(rawPeer)
	if !ok {
		return "peer_not_private_ipv4"
	}
	if peer == listenerIP {
		return "peer_is_listener"
	}
	if _, allowed := a.lanHTTPAdaptClients[peer]; allowed {
		return "allowed_client"
	}
	if a.lanHTTPAdaptSubnet.IsValid() {
		if !a.lanHTTPAdaptSubnet.Contains(listenerIP) {
			return "origin_outside_configured_subnet"
		}
		if a.lanHTTPAdaptSubnet.Contains(peer) {
			return "allowed_subnet"
		}
		return "peer_outside_configured_subnet"
	}
	return "peer_not_allowlisted"
}

func (a *App) allowLANHTTPAdapt(r *http.Request) bool {
	decision := a.lanHTTPAdaptDecision(r)
	return decision == "allowed_client" || decision == "allowed_subnet"
}

func (a *App) adaptiveDiagnostic(r *http.Request) map[string]any {
	_, reason := a.appLANSetup(r, a.appLANSettings())
	return map[string]any{
		"lan_http_setup": appLANSetupDiagnostic(r, reason),
		"status": a.adaptiveProxyStatus(r), "lan_http_decision": a.lanHTTPAdaptDecision(r),
		"local_lan_relay_configured": a.lanRelay.enabled, "local_lan_relay_invalid": a.lanRelay.invalid,
		"subnet_configured": a.lanHTTPAdaptSubnet.IsValid() || a.appLANSettings().Subnet!="", "clients_configured": len(a.lanHTTPAdaptClients) > 0,
		"subnet_config_invalid": a.lanHTTPSubnetConfigInvalid, "clients_config_invalid": a.lanHTTPClientConfigInvalid,
	}
}
