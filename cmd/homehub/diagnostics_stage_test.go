package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeReportsCertificateReasonWithoutExposingAddress(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	device := Service{ID: "router", Name: "Fixture", URL: server.URL, Mode: "direct"}
	p := runProbeTrusted(context.Background(), device, false, nil)
	if p.Error != "tls_certificate" || p.ErrorStage != "tls_handshake" || p.TLSProblem != "untrusted_issuer" {
		t.Fatalf("unexpected untrusted probe: %+v", p)
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	p = runProbeTrusted(context.Background(), device, false, &tls.Config{RootCAs: roots, ServerName: "bad-address.invalid"})
	if p.Error != "tls_certificate" || p.ErrorStage != "tls_handshake" || p.TLSProblem != "address_mismatch" {
		t.Fatalf("unexpected mismatch probe: %+v", p)
	}
	if problem := tlsCertificateProblem(x509.CertificateInvalidError{Reason: x509.Expired}); problem != "certificate_time" {
		t.Fatal(problem)
	}
	b, _ := json.Marshal(p)
	for _, private := range []string{"bad-address", server.URL, "127.0.0.1", "certificate is valid for"} {
		if strings.Contains(string(b), private) {
			t.Fatal("probe leaked raw error or address")
		}
	}
	p = runProbeTrusted(context.Background(), device, false, &tls.Config{RootCAs: roots})
	if p.Status != 200 || p.Error != "" || p.ErrorStage != "" || p.TLSProblem != "" {
		t.Fatalf("trusted probe should succeed: %+v", p)
	}
}

func TestProbeDistinguishesWaitingForHTTPResponse(t *testing.T) {
	var reached atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached.Store(true)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 650*time.Millisecond)
	defer cancel()
	p := runProbeTrusted(ctx, Service{ID: "nas", Name: "Fixture", URL: server.URL, Mode: "direct"}, false, nil)
	if !reached.Load() || p.Error != "timeout" || p.ErrorStage != "http_response" {
		t.Fatalf("expected HTTP response timeout after successful connection: %+v", p)
	}
	trace := &probeTrace{}
	if stage := trace.stage(); stage != "tcp_connect" {
		t.Fatal(stage)
	}
}

func TestTopLevelProbeDoesNotFlagFrameOnlyPolicies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><body>fixture</body></html>"))
	}))
	defer server.Close()
	for _, mode := range []string{"direct", adaptiveMode} {
		p := runProbeTrusted(context.Background(), Service{ID: "nas", Name: "Fixture", URL: server.URL, Mode: mode}, true, nil)
		if p.FrameOptions != "deny" || !p.CSPFrameAncestors {
			t.Fatal("raw frame evidence should be retained")
		}
		hasFrameWarning := false
		for _, issue := range p.Compatibility.Issues {
			if issue == "frame_denied" || issue == "csp_frame_ancestors" {
				hasFrameWarning = true
			}
		}
		if hasFrameWarning != (mode == "direct") {
			t.Fatalf("unexpected frame-specific warnings for %s: %+v", mode, p.Compatibility)
		}
	}
}
