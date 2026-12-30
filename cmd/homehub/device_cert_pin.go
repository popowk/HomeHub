package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

var errDevicePinMismatch = errors.New("device certificate pin mismatch")

// A pin belongs to one saved device ID and one literal HTTPS IP:port.
// Changing a service address in a stale form must never retarget it.
func devicePinTarget(s Service) string {
	endpoint := fixedDeviceHTTPSAuthority(s.URL)
	if endpoint == "" || !idRE.MatchString(s.ID) {
		return ""
	}
	return s.ID + "@" + endpoint
}

func canonicalPin(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, ":") {
		parts := strings.Split(raw, ":")
		if len(parts) != sha256.Size {
			return ""
		}
		for _, part := range parts {
			if len(part) != 2 {
				return ""
			}
		}
		raw = strings.Join(parts, "")
	}
	if len(raw) != sha256.Size*2 {
		return ""
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return ""
	}
	return strings.ToLower(raw)
}

func validDevicePin(s Service) bool {
	if s.IKuaiTLSTarget != "" {
		return s.TLSPin == "" && s.TLSPinTarget == "" && s.IKuaiTLSTarget == iKuaiTLSBinding(s)
	}
	if s.TLSPin == "" {
		return s.TLSPinTarget == ""
	}
	return canonicalPin(s.TLSPin) == s.TLSPin && s.TLSPinTarget != "" && s.TLSPinTarget == devicePinTarget(s)
}

// Ordinary config updates (including backup imports) cannot grant, replace
// or erase certificate trust. Device pin changes require fresh credentials.
func (a *App) preservePinsLocked(next []Service) error {
	old := make(map[string]Service)
	for _, s := range a.services {
		if s.TLSPin != "" || s.IKuaiTLSTarget != "" {
			old[s.ID] = s
		}
	}
	for i := range next {
		s := &next[i]
		prev := old[s.ID]
		if (s.TLSPin != "" || s.TLSPinTarget != "") && (s.TLSPin != prev.TLSPin || s.TLSPinTarget != prev.TLSPinTarget) {
			return errors.New("请在设备的「证书验证」中单独核对并设置指纹")
		}
		if s.IKuaiTLSTarget != "" && s.IKuaiTLSTarget != prev.IKuaiTLSTarget {
			return errors.New("请在设备卡片上选择「使用爱快证书」")
		}
		if prev.TLSPin != "" || prev.IKuaiTLSTarget != "" {
			s.TLSPin, s.TLSPinTarget = prev.TLSPin, prev.TLSPinTarget
			s.IKuaiTLSTarget = prev.IKuaiTLSTarget
			if !validDevicePin(*s) {
				return errors.New("修改地址前请先在设备高级选项中恢复默认验证")
			}
			delete(old, s.ID)
		}
	}
	if len(old) > 0 {
		return errors.New("删除设备或修改设备 ID 前请先在设备高级选项中恢复默认验证")
	}
	return nil
}

// This policy is used exclusively for the device-page proxy and the
// corresponding connection test, never metrics, the updater, or webhooks.
func (a *App) devicePageTLS(s Service) *tls.Config {
	cfg := a.deviceTLS(s.ID, s.URL)
	if s.IKuaiTLSTarget != "" {
		if !a.canUseIKuaiTLS(s) {
			// Reject stale or conflicting persisted profiles, even across restarts.
			return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: x509.NewCertPool()}
		}
		if cfg == nil {
			cfg = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		cfg.ServerName = iKuaiTLSName
		return cfg
	}
	if s.TLSPin == "" && s.TLSPinTarget == "" {
		return cfg
	}
	if cfg == nil {
		// The administrator verified an out-of-band leaf identity, not its IP
		// SAN. Replace default CA/hostname checks ONLY with the strict verifier
		// below. Existing explicit CA / DNS rules remain additional conditions.
		cfg = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}
	}
	cfg.SessionTicketsDisabled = true
	expected, err := hex.DecodeString(s.TLSPin)
	valid := err == nil && len(expected) == sha256.Size && validDevicePin(s)
	if trust := a.privateTrust[s.ID]; trust != nil && trust.state == "invalid" {
		valid = false
	}
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		bad := func(e error) error {
			return &tls.CertificateVerificationError{UnverifiedCertificates: state.PeerCertificates, Err: e}
		}
		if !valid || len(state.PeerCertificates) == 0 {
			return bad(errDevicePinMismatch)
		}
		leaf := state.PeerCertificates[0]
		digest := sha256.Sum256(leaf.Raw)
		if subtle.ConstantTimeCompare(expected, digest[:]) != 1 {
			return bad(errDevicePinMismatch)
		}
		// Only this exact leaf is a trust anchor. Go still validates time,
		// server usage and critical extensions. No issuer is added globally.
		roots := x509.NewCertPool()
		roots.AddCert(leaf)
		if _, e := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); e != nil {
			return bad(e)
		}
		return nil
	}
	return cfg
}

type devicePinChange struct {
	UseIKuai    *bool  `json:"use_ikuai,omitempty"`
	ID          string `json:"id"`
	URL         string `json:"url"`
	Previous    string `json:"previous"`
	Fingerprint string `json:"fingerprint"`
	Verified    bool   `json:"verified"`
	Remove      bool   `json:"remove"`
	Password    string `json:"password"`
	OTP         string `json:"otp"`
}

func (a *App) devicePinSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !a.sameOrigin(r) {
		http.Error(w, "Forbidden", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var req devicePinChange
	var trailing any
	if d.Decode(&req) != nil || d.Decode(&trailing) != io.EOF || !idRE.MatchString(req.ID) || len(req.Password) > 1024 {
		http.Error(w, "证书设置格式无效", 400)
		return
	}
	digest := canonicalPin(req.Fingerprint)
	if req.UseIKuai != nil {
		if req.Previous != "" || req.Remove || req.Verified || req.Fingerprint != "" || iKuaiTLSBinding(Service{ID: req.ID, URL: req.URL}) == "" {
			http.Error(w, "请从已保存的爱快 HTTPS 设备操作", 400)
			return
		}
	} else if _, ok := deviceHTTPSAuthority(req.URL); !ok || (!req.Remove && (!req.Verified || digest == "")) || (req.Remove && (req.Fingerprint != "" || req.Previous == "")) {
		http.Error(w, "请核对 HTTPS 地址及 SHA-256 指纹", 400)
		return
	}
	if !a.verifyDeviceAdmin(w, r, req) {
		return
	}
	// Never hold a configuration or login lock during a network handshake.
	if req.UseIKuai != nil && *req.UseIKuai && !a.preflightIKuai(w, r, req) {
		return
	}
	a.attempts.Lock()
	defer a.attempts.Unlock()
	if !a.authenticated(r) {
		http.Error(w, "登录已失效", 401)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	next := append([]Service(nil), a.services...)
	for i, s := range next {
		if s.ID != req.ID || s.URL != req.URL || s.TLSPin != req.Previous {
			continue
		}
		if req.UseIKuai != nil {
			if !a.applyIKuaiTLS(next, i, *req.UseIKuai) {
				break
			}
			if err := a.saveLocked(next); err != nil {
				http.Error(w, "保存设备证书设置失败", 500)
				return
			}
			a.failures = 0
			reason := "removed"
			if *req.UseIKuai {
				reason = "verified"
			}
			a.event("device_name_changed", s.ID, 200, 0, reason)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"ikuai_tls_target": next[i].IKuaiTLSTarget})
			return
		}
		if s.IKuaiTLSTarget != "" {
			break
		}
		if !req.Remove {
			if trust := a.privateTrust[s.ID]; trust != nil && trust.state == "invalid" {
				http.Error(w, "请先修复设备 CA 配置", 409)
				return
			}
		}
		next[i].TLSPin, next[i].TLSPinTarget = digest, ""
		reason := "removed"
		if digest != "" {
			next[i].TLSPinTarget = devicePinTarget(s)
			reason = "verified"
		}
		if err := a.saveLocked(next); err != nil {
			http.Error(w, "保存设备证书设置失败", 500)
			return
		}
		a.failures = 0
		a.event("device_pin_changed", s.ID, 200, 0, reason)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"tls_pin": digest, "tls_pin_target": next[i].TLSPinTarget})
		return
	}
	http.Error(w, "设备地址或验证方式已变化，请刷新后重试", 409)
}

func (a *App) verifyDeviceAdmin(w http.ResponseWriter, r *http.Request, req devicePinChange) bool {
	// Follow the same session recheck, TOTP and shared throttle as password changes.
	a.attempts.Lock()
	defer a.attempts.Unlock()
	if !a.authenticated(r) {
		http.Error(w, "登录已失效", 401)
		return false
	}
	if time.Now().After(a.reset) {
		a.failures = 0
		a.reset = time.Now().Add(time.Minute)
	}
	if a.failures >= 10 {
		http.Error(w, "尝试次数过多，请稍后再试", 429)
		return false
	}
	if req.Password == "" || !a.verifyPassword(req.Password) || (len(a.totpSecret) > 0 && !a.consumeTOTP(req.OTP, time.Now())) {
		a.failures++
		http.Error(w, "管理密码或验证码不正确", 401)
		return false
	}
	return true
}
