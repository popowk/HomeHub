package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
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
	return len(a.lanHTTPAdaptClients) > 0 || a.lanHTTPAdaptSubnet.IsValid() ||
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

func (a *App) appLANRequest(r *http.Request, c lanHTTPSettings) (ip netip.Addr, ok bool) {
	listen, listenPort, subnet, valid := c.parse()
	if !valid || a.disableSharedProxy || a.secure || r.TLS != nil || forwardingMetadata(r.Header) || a.appLANManagedByEnv() ||
		(a.origin != "" && normalizedOrigin(a.origin, false) != c.Origin) {
		return netip.Addr{}, false
	}
	host, port, valid := privateHTTPAuthority(r.Host)
	if !valid || host != listen || port != listenPort {
		return netip.Addr{}, false
	}
	raw, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	peer, valid := privateIPv4(raw)
	return peer, valid && peer != listen && subnet.Contains(peer)
}

func (a *App) trustedLANHTTPOrigin(r *http.Request) string {
	c := a.appLANSettings()
	if _, ok := a.appLANRequest(r, c); ok {
		return c.Origin
	}
	return ""
}

// Offer the smallest prefix containing the direct socket peer and portal, not
// an asserted LAN netmask. This never persists a policy or authorizes a request.
func (a *App) appLANSuggestion(r *http.Request) *lanHTTPSettings {
	host, _, ok := privateHTTPAuthority(r.Host)
	if !ok || !a.localDeviceEntry(r) {
		return nil
	}
	c := lanHTTPSettings{
		Origin: normalizedOrigin("http://"+r.Host, false),
		Subnet: netip.PrefixFrom(host, 24).Masked().String(),
	}
	peer, ok := a.appLANRequest(r, c)
	if !ok {
		return nil
	}
	for bits := 31; bits >= 24; bits-- {
		p := netip.PrefixFrom(host, bits).Masked()
		if p.Contains(peer) {
			c.Subnet = p.String()
			return &c
		}
	}
	return nil
}

func (a *App) appLANHTTPSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "GET" {
		current := a.appLANSettings()
		out := map[string]any{"settings": current, "managed_by_env": a.appLANManagedByEnv(), "available": !a.secure && !a.disableSharedProxy, "totp_required": len(a.totpSecret) > 0}
		if current == (lanHTTPSettings{}) {
			if suggestion := a.appLANSuggestion(r); suggestion != nil {
				out["suggestion"] = suggestion
			}
		}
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
		if !req.LANOnly {
			http.Error(w, "LAN-only confirmation required", 400)
			return
		}
		if _, ok := a.appLANRequest(r, req.Settings); !ok {
			http.Error(w, "Use the exact private HTTP address from that trusted subnet. Proxy forwarding or container policy may prevent this setting.", 400)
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
