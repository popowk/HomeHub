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

func TestPanelProbeHeaders(t *testing.T) {
	for _, s := range []Service{{ID: "baota"}, {ID: "panel", Name: "宝塔"}, {ID: "nas"}} {
		req := httptest.NewRequest("GET", "http://example.test/entry/", nil)
		setProbeHeaders(req, s)
		panel := s.ID != "nas"
		if !strings.Contains(req.UserAgent(), "HomeHub-Diagnostic") || strings.Contains(req.Header.Get("Accept"), "text/html") != panel || strings.HasPrefix(req.UserAgent(), "Mozilla/") != panel {
			t.Fatalf("wrong probe headers for %s", s.ID)
		}
	}
}
func TestPanelProbeRetainsErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || !strings.Contains(r.Header.Get("Accept"), "text/html") {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/entry/" {
			w.WriteHeader(200)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/entry/", 302)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	for path, expected := range map[string]int{"/entry/": 200, "/redirect": 302, "/gone": 404} {
		p := runProbeTrusted(context.Background(), Service{ID: "baota", URL: server.URL + path}, false, nil)
		if p.Status != expected {
			t.Fatalf("%s: %d", path, p.Status)
		}
	}
}

func TestManualProbeTimings(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	device := Service{ID: "fixture", URL: server.URL, Mode: "direct"}
	ctx := context.Background()

	failed := runProbeTrusted(ctx, device, true, nil)
	if failed.ErrorStage != "tls_handshake" || failed.Timings == nil || failed.Timings.TLS == nil || failed.Timings.HTTP != nil {
		t.Fatalf("unreached HTTP stage for TLS failure: %+v", failed)
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	trust := &tls.Config{RootCAs: roots}
	p := runProbeTrusted(ctx, device, true, trust)
	if p.Status != http.StatusUnauthorized || p.Error != "" || p.Timings == nil || p.Timings.HTTP == nil || p.Timings.TLS == nil {
		t.Fatalf("HTTP authentication challenge: %+v", p)
	}
	sum := p.Timings.TCP + *p.Timings.TLS + *p.Timings.HTTP
	if delta := p.DurationMS - sum; delta < 0 || delta > 2 {
		t.Fatalf("non-overlapping timings: %d ms out of %d ms", sum, p.DurationMS)
	}
	quick := runProbeTrusted(ctx, device, false, trust)
	data, err := json.Marshal(quick)
	if err != nil || quick.Status != http.StatusUnauthorized || strings.Contains(string(data), "timings") {
		t.Fatalf("unexpected background report: %s %v", data, err)
	}
}

func TestSlowHTMLSampleKeepsResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer server.Close()
	start := time.Now()
	p := runProbeTrusted(context.Background(), Service{ID: "fixture", URL: server.URL, Mode: "direct"}, true, nil)
	if elapsed := time.Since(start); elapsed > 3*time.Second || p.Status != http.StatusOK || p.Error != "" {
		t.Fatalf("slow sample changed outcome after %v: %+v", elapsed, p)
	}
	if p.Timings == nil || p.Timings.TLS != nil || p.Timings.HTTP == nil {
		t.Fatalf("HTTP stages: %+v", p.Timings)
	}
	if c := p.Compatibility; c == nil || c.HTMLSampled || !c.SampleIncomplete {
		t.Fatalf("expected incomplete sample: %+v", c)
	}
}
