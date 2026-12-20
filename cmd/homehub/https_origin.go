package main

import (
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var entryDomain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func oneProxyValue(r *http.Request, key string) (string, bool) {
	vals := r.Header.Values(key)
	if len(vals) == 0 {
		return "", true
	}
	if len(vals) != 1 || strings.Contains(vals[0], ",") || strings.TrimSpace(vals[0]) != vals[0] || vals[0] == "" {
		return "", false
	}
	return vals[0], true
}

// Resolve the origin for this request only. No global origin is learned from
// traffic, so visiting the LAN URL cannot change links in an HTTPS tab.
func (a *App) publicOrigin(r *http.Request) (string, string) {
	if native := nativeRequestOrigin(r); native != "" {
		return native, ""
	}
	// Direct TLS keeps its own origin and cookie policy. Only infer the
	// browser-facing address on the HTTP hop behind a TLS terminator.
	if r.TLS != nil {
		return "", ""
	}
	proto, ok := oneProxyValue(r, "X-Forwarded-Proto")
	if !ok {
		return "", "proxy_protocol_invalid"
	}
	if !strings.EqualFold(proto, "https") {
		return "", ""
	}
	// Only internal reverse proxies can attest to TLS. The dedicated plain
	// HTTP relay is never a TLS terminator, even if a client adds headers.
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr().Unmap()
	if err != nil || !(ip.IsLoopback() || ip.IsPrivate()) || len(r.Header.Values(lanRelayKeyHeader)) != 0 {
		return "", "proxy_transport_invalid"
	}
	host := httpsAuthority(r.Host)
	fwd, ok := oneProxyValue(r, "X-Forwarded-Host")
	if !ok || host == "" {
		return "", "proxy_host_invalid"
	}
	if fwd != "" {
		origin := httpsAuthority(fwd)
		if origin == "" {
			return "", "proxy_host_invalid"
		}
		if origin != host {
			// Some proxies send their internal upstream IP as Host.
			u, _ := url.Parse(host)
			addr, err := netip.ParseAddr(u.Hostname())
			if err != nil || !(addr.IsPrivate() || addr.IsLoopback()) {
				return "", "proxy_host_mismatch"
			}
		}
		host = origin
	}
	return host, ""
}

func httpsAuthority(authority string) string {
	if authority == "" || len(authority) > 300 || strings.ContainsAny(authority, "/?#@%\\, \t\r\n") || strings.HasSuffix(authority, ":") {
		return ""
	}
	u, err := url.Parse("https://" + authority)
	if err != nil {
		return ""
	}
	name := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(name); err == nil {
		if ip.Is6() && !strings.HasPrefix(authority, "[") {
			return ""
		}
		if ip.Is4() && strings.HasPrefix(authority, "[") {
			return ""
		}
	} else if strings.HasPrefix(authority, "[") || validatedTLSName(name) == "" {
		return ""
	}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != p {
			return ""
		}
	}
	return normalizedOrigin("https://"+authority, false)
}
func (a *App) requestUsesSecureCookies(r *http.Request) bool {
	if a.secure {
		return true
	}
	if r == nil {
		return false
	}
	origin, reason := a.publicOrigin(r)
	return origin != "" && reason == ""
}
