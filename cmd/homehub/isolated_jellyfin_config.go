package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// Operator-only. No UI setter, external ingress, DNS writer or trust installation.
const isolatedJellyfinConfigFile = "jellyfin-isolated-https.json"

type isolatedJellyfinConfig struct {
	listen, portal, device, client, upstream string
}

func (c isolatedJellyfinConfig) valid() bool {
	l, err := netip.ParseAddrPort(c.listen)
	if err != nil || l.String() != c.listen || !l.Addr().Is4() || l.Port() < 1024 ||
		l.Port() == 8080 || l.Port() == 8098 || (!l.Addr().IsPrivate() && !l.Addr().IsLoopback()) {
		return false
	}
	peer, err := netip.ParseAddr(c.client)
	if err != nil || peer.String() != c.client || !peer.Is4() {
		return false
	}
	if l.Addr().IsLoopback() {
		// A loopback-only listener is supported for the offline harness.
		if !peer.IsLoopback() {
			return false
		}
	} else if !peer.IsPrivate() || peer == l.Addr() {
		return false
	}
	var site string
	for _, raw := range []string{c.portal, c.device} {
		u, err := url.Parse(raw)
		if err != nil || len(raw) > 300 || u.Scheme != "https" ||
			raw != normalizedOrigin(raw, false) || u.Port() != strconv.Itoa(int(l.Port())) ||
			!entryDomain.MatchString(u.Hostname()) || !strings.HasSuffix(u.Hostname(), ".home.arpa") {
			return false
		}
		e, err := publicsuffix.EffectiveTLDPlusOne(u.Hostname())
		if err != nil || (site != "" && site != e) {
			return false
		}
		site = e
	}
	target, err := url.Parse(c.upstream)
	if err != nil || len(c.upstream) > 70 || target.Scheme != "https" ||
		c.upstream != normalizedOrigin(c.upstream, false) || target.Port() != "8920" || c.portal == c.device {
		return false
	}
	ip, valid := privateIPv4(target.Hostname())
	return valid && ip.String() == target.Hostname() && ip != l.Addr()
}

func decodeIsolatedJellyfin(b []byte) (isolatedJellyfinConfig, error) {
	var c isolatedJellyfinConfig
	bad := errors.New("invalid_config")
	d := json.NewDecoder(bytes.NewReader(b))
	if v, e := d.Token(); e != nil || v != json.Delim('{') {
		return c, bad
	}
	fields := map[string]*string{
		"listen": &c.listen, "portal_origin": &c.portal, "device_origin": &c.device,
		"client_ipv4": &c.client, "upstream": &c.upstream,
	}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		f := fields[name]
		if e != nil || !ok || f == nil || d.Decode(f) != nil {
			return c, bad
		}
		delete(fields, name)
	}
	if v, e := d.Token(); e != nil || v != json.Delim('}') || d.Decode(new(any)) != io.EOF ||
		len(fields) != 0 || !c.valid() {
		return c, bad
	}
	return c, nil
}

// Inspect the existing operator listener before this opt-in attempts to bind.
// Different addresses (including a wildcard) are not a safe port reservation:
// both listeners can otherwise compete for the same port at restart.
func checkJellyfinNativePort(root *os.Root, listen string) error {
	b, err := nativeFile(root, nativeHTTPSFile, 4096, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	unavailable := errors.New("native_listener_unreadable")
	if err != nil {
		return unavailable
	}
	var old struct {
		Listen string `json:"listen"`
	}
	if json.Unmarshal(b, &old) != nil {
		return unavailable
	}
	_, oldPort, err := net.SplitHostPort(old.Listen)
	n, numberErr := strconv.Atoi(oldPort)
	if err != nil || numberErr != nil || n < 1 || n > 65535 {
		return unavailable
	}
	_, proposed, _ := net.SplitHostPort(listen) // own configuration already validated
	if strconv.Itoa(n) == proposed {
		return errors.New("listen_conflicts_native_https")
	}
	return nil
}

func loadIsolatedJellyfin(dir string, now time.Time) (*isolatedJellyfinConfig, *tls.Config, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, errors.New("config_unreadable")
	}
	defer root.Close()
	data, err := nativeFile(root, isolatedJellyfinConfigFile, 4096, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, errors.New("config_unreadable")
	}
	c, err := decodeIsolatedJellyfin(data)
	if err != nil {
		return nil, nil, err
	}
	if err := checkJellyfinNativePort(root, c.listen); err != nil {
		return nil, nil, err
	}
	certBytes, err := nativeFile(root, "jellyfin-isolated-https.crt", 256<<10, false)
	if err != nil {
		return nil, nil, errors.New("certificate_unreadable")
	}
	keyBytes, err := nativeFile(root, "jellyfin-isolated-https.key", 64<<10, true)
	if err != nil {
		return nil, nil, errors.New("key_unavailable_or_permissions")
	}
	cert, err := tls.X509KeyPair(certBytes, keyBytes)
	if err != nil {
		return nil, nil, errors.New("invalid_key_pair")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || leaf.IsCA || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, nil, errors.New("certificate_name_or_time")
	}
	serverAuth := false
	for _, usage := range leaf.ExtKeyUsage {
		serverAuth = serverAuth || usage == x509.ExtKeyUsageServerAuth
	}
	if !serverAuth {
		return nil, nil, errors.New("certificate_usage")
	}
	p, _ := url.Parse(c.portal)
	j, _ := url.Parse(c.device)
	// Dedicated leaf with exactly the two explicit DNS SANs, not a wildcard.
	names := map[string]bool{}
	for _, name := range leaf.DNSNames {
		names[strings.ToLower(name)] = true
	}
	if len(leaf.DNSNames) != 2 || len(leaf.IPAddresses) != 0 || len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 || !names[p.Hostname()] || !names[j.Hostname()] ||
		leaf.VerifyHostname(p.Hostname()) != nil || leaf.VerifyHostname(j.Hostname()) != nil {
		return nil, nil, errors.New("certificate_name_or_time")
	}
	return &c, &tls.Config{
		MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert},
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if !names[strings.ToLower(hello.ServerName)] {
				return nil, errors.New("unexpected_server_name")
			}
			return nil, nil
		},
	}, nil
}

func (a *App) startIsolatedJellyfinHTTPS() {
	c, cfg, err := loadIsolatedJellyfin(filepath.Dir(a.file), time.Now())
	unavailable := func(reason string) {
		log.Printf("HomeHub isolated Jellyfin unavailable: %s; existing listeners unchanged", reason)
		a.event("isolated_jellyfin_unavailable", "jellyfin", 0, 0, reason)
	}
	if err != nil {
		unavailable(err.Error()) // fixed category only
		return
	}
	if c == nil {
		return
	}
	g, err := a.newIsolatedJellyfin(*c)
	if err != nil {
		unavailable("registered_jellyfin_unavailable")
		return
	}
	l, err := net.Listen("tcp", c.listen)
	if err != nil {
		unavailable("listen_failed")
		return
	}
	// Strict SNI-to-Host binding; avoid browser HTTP/2 authority coalescing.
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	srv := &http.Server{Handler: g, TLSConfig: cfg, Protocols: &protocols, ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 1 << 20, ErrorLog: log.New(io.Discard, "", 0)}
	a.event("isolated_jellyfin_listening", "jellyfin", 200, 0, "")
	if err := srv.ServeTLS(l, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
		unavailable("serve_failed")
	}
}
