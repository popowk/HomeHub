package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

var errNativeRegistration = errors.New("invalid registered HTTPS endpoint")

// Shared, fixed-address transport for native adapters. Only server-owned device
// registration supplies these values, never request headers, paths or forms.
// DNS names identify the certificate; they are never resolved at dial time.
type nativeRegisteredHTTPS struct {
	origin, host string
	http         *http.Client
}

func newNativeRegisteredHTTPS(ap netip.AddrPort, name string, roots *x509.CertPool) (*nativeRegisteredHTTPS, error) {
	ip := ap.Addr().Unmap()
	if !ip.IsValid() || ap.Port() == 0 || ip.Zone() != "" || !(ip.IsPrivate() || ip.IsLoopback()) {
		return nil, errNativeRegistration
	}
	host := strings.ToLower(name)
	if host == "" {
		host = ip.String()
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Zone() != "" || a.Unmap() != ip {
			return nil, errNativeRegistration
		}
		host = ip.String()
	} else if !nativeRegisteredDNSName(host) {
		return nil, errNativeRegistration
	}
	port := strconv.Itoa(int(ap.Port()))
	authority := net.JoinHostPort(host, port)
	fixed := net.JoinHostPort(ip.String(), port)
	var pool *x509.CertPool
	if roots != nil {
		pool = roots.Clone()
	}
	d := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy: nil, DisableCompression: true, MaxIdleConns: 2, MaxIdleConnsPerHost: 2,
		MaxConnsPerHost: 4, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 4 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: pool},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != authority {
				return nil, errNativeRegistration
			}
			return d.DialContext(ctx, "tcp", fixed)
		},
	}
	return &nativeRegisteredHTTPS{origin: "https://" + authority, host: host, http: &http.Client{
		Transport: tr, Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func nativeRegisteredDNSName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
