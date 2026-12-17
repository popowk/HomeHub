package main

import (
	"context"
	"crypto/tls"
	"net/http"
	"strings"
	"time"
)

// Explicit, static reference identity. Never use a DNS name supplied by the
// peer or the request. Only the original HTTPS IP is dialled (also for SNI).
const iKuaiTLSName = "ikuai.work"

func iKuaiTLSBinding(s Service) string {
	addr, private := deviceHTTPSAuthority(s.URL)
	if s.ID != "ikuai" || !private || !strings.HasSuffix(addr, ":443") {
		return ""
	}
	return devicePinTarget(s)
}

func (a *App) canUseIKuaiTLS(s Service) bool {
	if s.IKuaiTLSTarget == "" || !validDevicePin(s) {
		return false
	}
	// Keep a dedicated CA in effect. Never overwrite a configured TLS
	// name, a malformed CA, a changed host, or an existing leaf pin.
	t := a.privateTrust[s.ID]
	return t == nil || (t.state == "configured" && t.roots != nil && a.deviceTLS(s.ID, s.URL) != nil)
}

// Called twice on enable: before preflight, and under the configuration
// lock before persisting. Removal never requires a functioning upstream.
func (a *App) applyIKuaiTLS(next []Service, i int, enable bool) bool {
	s := &next[i]
	if enable == (s.IKuaiTLSTarget != "") {
		return false
	}
	if !enable {
		s.IKuaiTLSTarget = ""
		return true
	}
	s.IKuaiTLSTarget = iKuaiTLSBinding(*s)
	return a.canUseIKuaiTLS(*s)
}

func (a *App) preflightIKuai(w http.ResponseWriter, r *http.Request, req devicePinChange) bool {
	a.mu.RLock()
	ss := append([]Service(nil), a.services...)
	a.mu.RUnlock()
	for i, s := range ss {
		if s.ID != req.ID || s.URL != req.URL || !a.applyIKuaiTLS(ss, i, true) {
			continue
		}
		// No HTTP request, cookies, redirect or credentials. Use the same
		// verification policy as the probe, monitor and device proxy.
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		start := time.Now()
		c, err := a.upstreamTransport().DialContext(ctx, "tcp", fixedDeviceHTTPSAuthority(s.URL))
		if err == nil {
			defer c.Close()
			err = tls.Client(c, a.devicePageTLS(ss[i])).HandshakeContext(ctx)
		}
		if err == nil {
			return true
		}
		reason := errorClass(err)
		message := "无法连接设备"
		if reason == "tls_certificate" {
			reason = tlsCertificateProblem(err)
			message = map[string]string{"address_mismatch": "证书不匹配爱快域名", "untrusted_issuer": "证书颁发机构不受信任", "certificate_time": "证书过期或尚未生效"}[reason]
			if message == "" {
				message = "证书验证失败"
			}
		}
		a.event("device_name_check", s.ID, 502, time.Since(start), reason)
		http.Error(w, message+"，未更改验证方式。", 502)
		return false
	}
	http.Error(w, "设备地址已变更或已配置其他验证方式，请刷新后重试。", 409)
	return false
}
