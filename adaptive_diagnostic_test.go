package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"net/netip"
	"strings"
	"syscall"
	"testing"
)

func TestAdaptiveDiagnosticReasons(t *testing.T) {
	for _, c := range []struct {
		name, origin, host, peer, subnet, expected string
		forwarded, invalid, allowed                bool
	}{
		{"not set", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.9:40400", "", "not_configured", false, false, false},
		{"invalid", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.9:40400", "", "invalid_lan_config", false, true, false},
		{"proxy", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.9:40400", "192.168.2.0/24", "forwarding_headers_present", true, false, false},
		{"host", "http://192.168.2.1:8098", "192.168.2.1:8099", "192.168.2.9:40400", "192.168.2.0/24", "request_host_mismatch", false, false, false},
		{"rewritten to listener", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.1:40400", "192.168.2.0/24", "peer_is_listener", false, false, false},
		{"bridge source", "http://192.168.2.1:8098", "192.168.2.1:8098", "172.17.0.1:40400", "192.168.2.0/24", "peer_outside_configured_subnet", false, false, false},
		{"accepted", "http://192.168.2.1:8098", "192.168.2.1:8098", "192.168.2.9:40400", "192.168.2.0/24", "allowed_subnet", false, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &App{origin: c.origin, lanHTTPSubnetConfigInvalid: c.invalid}
			a.lanHTTPAdaptSubnet, _ = netip.ParsePrefix(c.subnet)
			r := httptest.NewRequest("GET", "http://"+c.host+"/api/diagnostics", nil)
			r.RemoteAddr = c.peer
			if c.forwarded {
				r.Header.Set("X-Forwarded-For", "marker-private-header")
			}
			w := httptest.NewRecorder()
			a.diagnostics(w, r)
			var data struct {
				Report struct {
					Adaptive map[string]any `json:"adaptive_proxy"`
				}
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
				t.Fatal(w.Code)
			}
			if data.Report.Adaptive["lan_http_decision"] != c.expected || a.allowLANHTTPAdapt(r) != c.allowed {
				t.Fatal(data.Report.Adaptive)
			}
			for _, secret := range []string{"192.168.2.", "172.17.0.1", "marker-private-header", ":40400"} {
				if strings.Contains(w.Body.String(), secret) {
					t.Fatalf("diagnostic leaked %s", secret)
				}
			}
		})
	}
}

func TestSafeTransportDiagnosticCategories(t *testing.T) {
	leaf := &x509.Certificate{DNSNames: []string{"private-name.invalid"}}
	e := fmt.Errorf("wrapped: %w", &tls.CertificateVerificationError{UnverifiedCertificates: []*x509.Certificate{leaf}, Err: x509.HostnameError{Certificate: leaf, Host: "192.168.2.1"}})
	if got := tlsNameShape(e); got != "dns_san_only" {
		t.Fatal(got)
	}
	if got := tcpFailureResult(&net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH}); got != "host_unreachable" {
		t.Fatal(got)
	}
	if got := tcpFailureResult(context.DeadlineExceeded); got != "no_connection_before_deadline" {
		t.Fatal(got)
	}
	if got := tcpFailureResult(syscall.ETIMEDOUT); got != "kernel_timeout" {
		t.Fatal(got)
	}
}
