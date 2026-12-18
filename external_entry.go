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
	"regexp"
	"strconv"
	"strings"
	"time"
)

type externalEntry struct {
	Origin string `json:"origin"`
	Peer   string `json:"proxy_ip"`
}

var entryDomain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (c externalEntry) valid() bool {
	if c == (externalEntry{}) {
		return true
	}
	u, err := url.Parse(c.Origin)
	if err != nil || len(c.Origin) > 300 || u.Scheme != "https" || c.Origin != normalizedOrigin(c.Origin, false) {
		return false
	}
	host := u.Hostname()
	ip, ipErr := netip.ParseAddr(host)
	if ipErr != nil && !entryDomain.MatchString(host) {
		return false
	}
	if ipErr == nil && (!ip.IsGlobalUnicast() || ip.IsPrivate()) {
		return false
	}
	if raw := u.Port(); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != raw {
			return false
		}
	}
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	peer, err := netip.ParseAddr(c.Peer)
	return err == nil && peer.Zone() == "" && !peer.Is4In6() && (peer.IsPrivate() || peer.IsLoopback()) && peer.String() == c.Peer
}

func (a *App) externalEntryPath() string {
	return filepath.Join(filepath.Dir(a.file), "external-entry.json")
}
func (a *App) externalEntryConfig() externalEntry {
	a.runtimeMu.RLock()
	defer a.runtimeMu.RUnlock()
	return a.publicEntry
}
func (a *App) putExternalEntry(c externalEntry, persist bool) error {
	if !c.valid() {
		return errors.New("invalid external entry")
	}
	a.runtimeMu.Lock()
	defer a.runtimeMu.Unlock()
	if persist {
		f, err := os.CreateTemp(filepath.Dir(a.file), ".external-entry-")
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
		if err = os.Rename(f.Name(), a.externalEntryPath()); err != nil {
			return err
		}
	}
	a.publicEntry = c
	return nil
}
func (a *App) loadExternalEntry() error {
	f, err := os.Open(a.externalEntryPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 4096))
	d.DisallowUnknownFields()
	var c externalEntry
	if err = d.Decode(&c); err != nil {
		return err
	}
	var trail any
	if d.Decode(&trail) != io.EOF {
		return errors.New("external entry has trailing data")
	}
	return a.putExternalEntry(c, false)
}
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

// Match an explicitly configured HTTPS ingress, never infer one from an
// untrusted request header. Scheme and forwarded host are useful only when
// supplied by the exact configured socket peer, with no header chains.
func (a *App) publicOrigin(r *http.Request) (origin, reason string) {
	if native := nativeRequestOrigin(r); native != "" {
		return native, ""
	}
	c := a.externalEntryConfig()
	if c.Origin == "" {
		return "", ""
	}
	want := c.Origin
	host := normalizedOrigin("https://"+r.Host, false)
	fwd, validHost := oneProxyValue(r, "X-Forwarded-Host")
	var forwarded string
	if fwd != "" {
		forwarded = normalizedOrigin("https://"+fwd, false)
	}
	// A request to the configured host with inconsistent metadata always
	// fails closed, rather than silently dropping into the LAN login mode.
	target := host == want || forwarded == want
	if !target {
		if raw := r.Header.Get("Origin"); normalizedOrigin(raw, false) == want {
			return "", "external_host_mismatch"
		}
		return "", ""
	}
	if !validHost || (fwd != "" && forwarded != want) {
		return "", "external_host_mismatch"
	}
	if r.TLS != nil && host == want && fwd == "" && !forwardingMetadata(r.Header) {
		return want, ""
	}
	rawPeer, _, e := net.SplitHostPort(r.RemoteAddr)
	peer, ipErr := netip.ParseAddr(rawPeer)
	if e != nil || ipErr != nil || peer.Zone() != "" || peer.Unmap().String() != c.Peer {
		return "", "external_proxy_untrusted"
	}
	proto, ok := oneProxyValue(r, "X-Forwarded-Proto")
	if !ok || proto != "https" {
		return "", "external_https_required"
	}
	return want, ""
}
func (a *App) requestUsesSecureCookies(r *http.Request) bool {
	if a.secure {
		return true
	}
	if r == nil {
		return false
	}
	origin, err := a.publicOrigin(r)
	return origin != "" && err == ""
}

func (a *App) externalEntrySettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case "GET":
		c := a.externalEntryConfig()
		_ = json.NewEncoder(w).Encode(map[string]any{"settings": c, "totp_required": len(a.totpSecret) > 0})
	case "POST":
		if !a.sameOrigin(r) {
			http.Error(w, "Forbidden", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var req struct {
			Settings externalEntry `json:"settings"`
			Password string        `json:"password"`
			OTP      string        `json:"otp"`
		}
		var trail any
		if d.Decode(&req) != nil || d.Decode(&trail) != io.EOF || len(req.Password) > 1024 || !req.Settings.valid() {
			http.Error(w, "请输入完整 HTTPS 入口和可信反代的局域网 IP，或两个字段都留空。", 400)
			return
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
		changed := req.Settings != a.externalEntryConfig()
		if changed {
			if err := a.putExternalEntry(req.Settings, true); err != nil {
				http.Error(w, "Unable to save settings", 500)
				return
			}
			err := a.revokeAllSessions()
			a.expireCookie(w, r)
			if err != nil {
				http.Error(w, "设置已保存，旧会话已清除，但磁盘写入失败。", 500)
				return
			}
		}
		a.failures = 0
		a.event("external_entry_settings_saved", "", 200, 0, "")
		_ = json.NewEncoder(w).Encode(map[string]bool{"login_again": changed})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", 405)
	}
}
