package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// A self-signed end-entity cert, not a CA. Each call creates a new key.
func manualTrustFixtureLeaf(t *testing.T, dns string) nativeLaneTestPEM {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(17), Subject: pkix.Name{CommonName: dns},
		DNSNames: []string{dns}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return nativeLaneTestPEM{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
	}
}

// Exercise each production adapter's actual HTTP transport against a TLS
// server on loopback. The fixture receives no request until identity is verified.
func TestNativeManualTrustHandshake(t *testing.T) {
	const host = "device.fixture.test"
	signed, otherCA := laneFixturePEM(t, host), laneFixturePEM(t, host)
	leaf, replacement := manualTrustFixtureLeaf(t, host), manualTrustFixtureLeaf(t, host)
	front := netip.MustParseAddrPort("127.0.0.2:28111")
	for _, device := range []string{"qbittorrent", "jellyfin"} {
		for _, tt := range []struct {
			name, tlsName string
			server        nativeLaneTestPEM
			devicePEM     []byte
			want          string
		}{
			{"selected-CA", host, signed, signed.ca, "ok"},
			{"selected-self-signed-leaf", host, leaf, leaf.cert, "ok"},
			{"same-name-replacement", host, replacement, leaf.cert, "verify-fail"},
			{"other-device-CA", host, otherCA, signed.ca, "verify-fail"},
			{"wrong-SAN-with-trusted-CA", "wrong.fixture.test", signed, signed.ca, "wrong-name"},
			{"wrong-SAN-with-selected-leaf", "wrong.fixture.test", leaf, leaf.cert, "wrong-name"},
			{"expired-after-enrollment", host, leaf, leaf.cert, "expired"},
			{"missing-own-trust", host, leaf, nil, "missing"},
		} {
			t.Run(device+"/"+tt.name, func(t *testing.T) {
				pair, err := tls.X509KeyPair(tt.server.cert, tt.server.key)
				if err != nil {
					t.Fatal(err)
				}
				var hits atomic.Int32
				server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.WriteHeader(http.StatusNoContent)
				}))
				server.Config.ErrorLog = log.New(io.Discard, "", 0)
				server.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
				server.StartTLS()
				defer server.Close()

				dir := t.TempDir()
				otherFile := "qbittorrent-ca.pem"
				if device == "qbittorrent" {
					otherFile = "jellyfin-ca.pem"
				}
				// Give the sibling adapter a cert that would validate this peer.
				// It must never become a fallback for the selected device.
				siblingTrust := tt.server.ca
				if len(siblingTrust) == 0 {
					siblingTrust = tt.server.cert
				}
				laneTestWrite(t, dir, otherFile, siblingTrust, 0600)
				name := device + "-ca.pem"
				if tt.devicePEM != nil {
					laneTestWrite(t, dir, name, tt.devicePEM, 0600)
				}
				root, err := os.OpenRoot(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer root.Close()
				target := nativeLaneTarget{address: server.Listener.Addr().String(), name: tt.tlsName}
				reg, err := target.backend(root, front, name)
				if tt.want == "missing" {
					if err == nil {
						t.Fatal("missing device trust unexpectedly loaded")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var c *http.Client
				var origin string
				if device == "qbittorrent" {
					q, err := reg.qbit()
					if err != nil {
						t.Fatal(err)
					}
					c, origin = q.http, q.origin
				} else {
					j, err := reg.jellyfin()
					if err != nil {
						t.Fatal(err)
					}
					c, origin = j.client, j.origin
				}
				defer c.CloseIdleConnections()
				if tt.want == "expired" {
					// Let a previously valid certificate expire without moving
					// the system clock or sleeping. Only the new client is affected.
					cert, err := x509.ParseCertificate(pair.Certificate[0])
					if err != nil {
						t.Fatal(err)
					}
					c.Transport.(*http.Transport).TLSClientConfig.Time = func() time.Time { return cert.NotAfter.Add(time.Second) }
				}
				resp, err := c.Get(origin + "/")
				if resp != nil {
					defer resp.Body.Close()
				}
				if tt.want == "ok" {
					if err != nil || resp == nil || resp.StatusCode != http.StatusNoContent || hits.Load() != 1 {
						t.Fatalf("authenticated request failed: err=%v hits=%d", err, hits.Load())
					}
					return
				}
				var verify *tls.CertificateVerificationError
				if !errors.As(err, &verify) || hits.Load() != 0 {
					t.Fatalf("expected certificate rejection before HTTP: err=%v hits=%d", err, hits.Load())
				}
				if tt.want == "wrong-name" {
					var mismatch x509.HostnameError
					if !errors.As(err, &mismatch) {
						t.Fatalf("expected SAN mismatch, got %v", err)
					}
				}
				if tt.want == "expired" {
					var invalid x509.CertificateInvalidError
					if !errors.As(err, &invalid) || invalid.Reason != x509.Expired {
						t.Fatalf("expected certificate expiry, got %v", err)
					}
				}
			})
		}
	}
}
