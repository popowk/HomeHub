package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// This is a separate, opt-in ingress setting. It never changes the existing
// login policy, Secure Cookie setting, forwarding policy, or device trust.
type lanHTTPSettings struct {
	Origin string `json:"origin"`
	Subnet string `json:"subnet"`
}

func (c lanHTTPSettings) parse() (netip.Addr, int, netip.Prefix, bool) {
	if c.Origin == "" || c.Origin != normalizedOrigin(c.Origin, false) {
		return netip.Addr{}, 0, netip.Prefix{}, false
	}
	u, err := url.Parse(c.Origin)
	if err != nil || u.Scheme != "http" {
		return netip.Addr{}, 0, netip.Prefix{}, false
	}
	ip, port, ok := privateHTTPAuthority(u.Host)
	subnet, err := parseLANHTTPSubnet(c.Subnet)
	return ip, port, subnet, ok && err == nil && subnet.IsValid() && subnet.Contains(ip) && subnet.Bits() >= 24
}

func (a *App) appLANPath() string {
	return filepath.Join(filepath.Dir(a.file), "lan-http.json")
}

func (a *App) appLANSettings() lanHTTPSettings {
	a.runtimeMu.RLock()
	defer a.runtimeMu.RUnlock()
	return a.localLANHTTP
}

func (a *App) appLANManagedByEnv() bool {
	return a.lanRelay.enabled || a.lanRelay.invalid || len(a.lanHTTPAdaptClients) > 0 || a.lanHTTPAdaptSubnet.IsValid() ||
		a.lanHTTPClientConfigInvalid || a.lanHTTPSubnetConfigInvalid
}

func (a *App) setAppLAN(c lanHTTPSettings, write bool) error {
	if c != (lanHTTPSettings{}) {
		if _, _, _, ok := c.parse(); !ok {
			return errors.New("invalid LAN HTTP settings")
		}
	}
	a.runtimeMu.Lock()
	defer a.runtimeMu.Unlock()
	if write {
		f, err := os.CreateTemp(filepath.Dir(a.file), ".lan-http-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if err = json.NewEncoder(f).Encode(c); err != nil {
			f.Close()
			return err
		}
		if err = f.Sync(); err != nil {
			f.Close()
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
		if err = os.Rename(f.Name(), a.appLANPath()); err != nil {
			return err
		}
	}
	a.localLANHTTP = c
	return nil
}

func (a *App) loadAppLAN() error {
	f, err := os.Open(a.appLANPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 4096))
	d.DisallowUnknownFields()
	var c lanHTTPSettings
	if err = d.Decode(&c); err != nil {
		return err
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return errors.New("invalid LAN HTTP settings")
	}
	return a.setAppLAN(c, false)
}

// Only an empty reason indicates success. An unsaved suggestion does
// not grant trust; the same checks run when saving and on proxy requests.
func (a *App) appLANRequest(r *http.Request, c lanHTTPSettings) (netip.Addr, string) {
	if a.disableSharedProxy {
		return netip.Addr{}, "shared_proxy_disabled"
	}
	if a.secure || r.TLS != nil {
		return netip.Addr{}, "https_entry"
	}
	if a.lanHTTPClientConfigInvalid || a.lanHTTPSubnetConfigInvalid {
		return netip.Addr{}, "invalid_container_lan_policy"
	}
	if a.appLANManagedByEnv() {
		return netip.Addr{}, "managed_by_container"
	}
	if forwardingMetadata(r.Header) {
		return netip.Addr{}, "forwarding_headers_present"
	}
	host, port, valid := privateHTTPAuthority(r.Host)
	if !valid {
		switch lanIPKind(requestHostIP(r.Host)) {
		case "loopback":
			return netip.Addr{}, "loopback_entry"
		case "private_ipv4":
			return netip.Addr{}, "invalid_entry_port"
		default:
			return netip.Addr{}, "entry_not_private_ipv4"
		}
	}
	listen, listenPort, subnet, valid := c.parse()
	if !valid {
		return netip.Addr{}, "invalid_lan_scope"
	}
	if a.origin != "" && normalizedOrigin(a.origin, false) != c.Origin {
		return netip.Addr{}, "configured_origin_mismatch"
	}
	if host != listen || port != listenPort {
		return netip.Addr{}, "request_host_mismatch"
	}
	peer := lanRemoteIP(r.RemoteAddr)
	if !peer.IsValid() {
		return netip.Addr{}, "invalid_socket_peer"
	}
	if peer.IsLoopback() {
		return netip.Addr{}, "peer_is_loopback"
	}
	if !peer.Is4() || !peer.IsPrivate() {
		return netip.Addr{}, "peer_not_private_ipv4"
	}
	if peer == listen {
		return netip.Addr{}, "peer_is_listener"
	}
	if !subnet.Contains(peer) {
		return netip.Addr{}, "peer_outside_configured_subnet"
	}
	return peer, ""
}

func (a *App) trustedLANHTTPOrigin(r *http.Request) string {
	c := a.appLANSettings()
	if _, reason := a.appLANRequest(r, c); reason == "" {
		return c.Origin
	}
	return ""
}

// Offer the smallest prefix containing the direct socket peer and portal, not
// an asserted LAN netmask. This never persists a policy or authorizes a request.
func (a *App) appLANSetup(r *http.Request, current lanHTTPSettings) (*lanHTTPSettings, string) {
	if current != (lanHTTPSettings{}) {
		_, reason := a.appLANRequest(r, current)
		return nil, reason
	}
	host, _, valid := privateHTTPAuthority(r.Host)
	var c lanHTTPSettings
	if valid {
		c = lanHTTPSettings{Origin: normalizedOrigin("http://"+r.Host, false), Subnet: netip.PrefixFrom(host, 24).Masked().String()}
	}
	peer, reason := a.appLANRequest(r, c)
	if reason == "peer_outside_configured_subnet" {
		reason = "peer_outside_auto_scope"
	}
	if reason != "" {
		return nil, reason
	}
	if c.Origin != a.expectedOrigin(r) {
		return nil, "configured_origin_mismatch"
	}
	for bits := 31; bits >= 24; bits-- {
		p := netip.PrefixFrom(host, bits).Masked()
		if p.Contains(peer) {
			c.Subnet = p.String()
			return &c, ""
		}
	}
	return nil, "peer_outside_auto_scope"
}

func (a *App) appLANHTTPSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "GET" {
		current := a.appLANSettings()
		out := map[string]any{"settings": current, "managed_by_env": a.appLANManagedByEnv(), "available": !a.secure && !a.disableSharedProxy, "totp_required": len(a.totpSecret) > 0}
		suggestion, reason := a.appLANSetup(r, current)
		diagnostic := appLANSetupDiagnostic(r, reason)
		out["setup"] = diagnostic
		if reason == "peer_outside_configured_subnet" || reason == "request_host_mismatch" {
			// Another client on this same /24 can propose an updated scope.
			// This must not inherit evidence from the saved allowed subnet.
			suggestion, _ = a.appLANSetup(r, lanHTTPSettings{})
		}
		if suggestion != nil {
			out["suggestion"] = suggestion
		}
		// Only link to the configured address from the authenticated
		// loopback portal, never to a forwarded or request-chosen host.
		if reason == "loopback_entry" && a.loopbackPortalOrigin(r) != "" {
			out["lan_entry_url"] = normalizedOrigin(a.origin, false)
		}
		a.recordLANSetupFailure("lan_http_setup_blocked", 0, diagnostic)
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	if r.Method != "POST" || !a.sameOrigin(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var req struct {
		Settings lanHTTPSettings `json:"settings"`
		Password string          `json:"password"`
		OTP      string          `json:"otp"`
		LANOnly  bool            `json:"lan_only"`
	}
	var trailing any
	if d.Decode(&req) != nil || d.Decode(&trailing) != io.EOF || len(req.Password) > 1024 {
		http.Error(w, "Invalid settings", 400)
		return
	}
	if req.Settings != (lanHTTPSettings{}) {
		reason := "lan_only_confirmation_required"
		if req.LANOnly {
			_, reason = a.appLANRequest(r, req.Settings)
		}
		if reason != "" {
			diagnostic := appLANSetupDiagnostic(r, reason)
			a.recordLANSetupFailure("lan_http_save_rejected", 400, diagnostic)
			w.Header().Set("X-HomeHub-LAN-Reason", reason)
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]lanSetupDiagnostic{"setup": diagnostic})
			return
		}
	}
	a.attempts.Lock()
	defer a.attempts.Unlock()
	if !a.authenticated(r) {
		http.Error(w, "Login required", 401)
		return
	}
	if time.Now().After(a.reset) {
		a.failures = 0
		a.reset = time.Now().Add(time.Minute)
	}
	if a.failures >= 10 {
		http.Error(w, "Too many attempts", 429)
		return
	}
	if !a.verifyPassword(req.Password) || (len(a.totpSecret) > 0 && !a.consumeTOTP(req.OTP, time.Now())) {
		a.failures++
		http.Error(w, "Wrong credentials", 401)
		return
	}
	if err := a.setAppLAN(req.Settings, true); err != nil {
		http.Error(w, "Unable to save settings", 500)
		return
	}
	a.failures = 0
	a.event("lan_http_settings_saved", "", 200, 0, "")
	_ = json.NewEncoder(w).Encode(req.Settings)
}
