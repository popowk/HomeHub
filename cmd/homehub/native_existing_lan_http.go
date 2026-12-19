// This is a separate transport for services explicitly registered as existing
// plaintext LAN installations. It is never constructed from a TLS error, client
// request or redirect; the HTTPS clients and portal keep their own policies.
package main

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"time"
)

var errExistingLANHTTP = errors.New("native lane: existing HTTP service requires a fixed private IP and port")

type existingLANTransport struct {
	*http.Transport
	authority string
}

func (t *existingLANTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL == nil || r.URL.Scheme != "http" || r.URL.Host != t.authority || r.URL.User != nil || r.URL.Opaque != "" ||
		(r.Host != "" && r.Host != t.authority) {
		return nil, errExistingLANHTTP
	}
	return t.Transport.RoundTrip(r)
}

func newExistingLANClient(ap netip.AddrPort) (*http.Client, error) {
	ip := ap.Addr()
	if !ap.IsValid() || ap.Port() == 0 || ip.Zone() != "" || ip.Is4In6() || !ip.IsPrivate() {
		return nil, errExistingLANHTTP
	}
	fixed := ap.String()
	d := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy: nil, DisableCompression: true, MaxIdleConns: 2, MaxIdleConnsPerHost: 2,
		MaxConnsPerHost: 4, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 5 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		DialContext: func(ctx context.Context, network, authority string) (net.Conn, error) {
			if network != "tcp" || authority != fixed {
				return nil, errExistingLANHTTP
			}
			return d.DialContext(ctx, "tcp", fixed) // never resolve a name or accept another destination
		},
	}
	return &http.Client{Transport: &existingLANTransport{tr, fixed}, Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

type nativeLaneBackend struct {
	addr  netip.AddrPort
	name  string
	roots *x509.CertPool
	plain *http.Client
}

func (t *nativeLaneTarget) backend(root *os.Root, front netip.AddrPort, caFile string) (b nativeLaneBackend, err error) {
	if t.existingHTTPAddress == "" {
		b.addr, b.name, err = laneTarget(t, front)
		if err == nil {
			b.roots, err = laneTrust(root, caFile)
		}
		return b, err
	}
	a, ok := laneAddr(t.existingHTTPAddress)
	if !ok || a == front || t.address != "" || t.name != "" {
		return b, errExistingLANHTTP
	}
	// A leftover CA indicates conflicting transport intent. Fail shut rather
	// than silently ignore a device trust registration.
	if _, e := root.Lstat(caFile); !errors.Is(e, os.ErrNotExist) {
		return b, errors.New("native lane: conflicting HTTPS trust file for existing HTTP device")
	}
	b.addr = a
	b.plain, err = newExistingLANClient(a)
	return b, err
}

func (b nativeLaneBackend) qbit() (*qbitRODevice, error) {
	if b.plain != nil {
		return &qbitRODevice{origin: "http://" + b.addr.String(), host: b.addr.Addr().String(), http: b.plain}, nil
	}
	if b.roots == nil {
		return nil, errNativeRegistration
	}
	return newQBitRODevice(qbitROConfig{Addr: b.addr, TLSName: b.name, Roots: b.roots})
}

func (b nativeLaneBackend) jellyfin() (*nativeJellyfin, error) {
	if b.plain != nil {
		return &nativeJellyfin{origin: "http://" + b.addr.String(), client: b.plain, sessions: make(map[[32]byte]*nativeJFSession)}, nil
	}
	_, port, _ := net.SplitHostPort(b.addr.String())
	if b.roots == nil {
		return nil, errNativeRegistration
	}
	return newNativeJellyfin("https://"+net.JoinHostPort(b.name, port), b.addr, b.roots)
}
