package main

import (
	"bytes"
	"context"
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
)

// Only the operator's files can enable a second listener. There is deliberately
// no remote setter, wildcard bind, certificate upload, or forwarded-header trust.
const nativeHTTPSFile = "native-https.json"
const nativeSessionCookie = "__Host-homehub_native_session"

type nativeHTTPSConfig struct {
	Listen string `json:"listen"`
	Origin string `json:"origin"`
}

func (c nativeHTTPSConfig) hostname() (string, bool) {
	ap, err := netip.ParseAddrPort(c.Listen)
	if err != nil || c.Listen != ap.String() || ap.Addr().Is4In6() || ap.Addr().Zone() != "" ||
		(!ap.Addr().IsPrivate() && !ap.Addr().IsLoopback()) || ap.Port() == 0 || ap.Port() == 8080 {
		return "", false
	}
	u, err := url.Parse(c.Origin)
	if err != nil || len(c.Origin) > 300 || c.Origin != normalizedOrigin(c.Origin, false) ||
		u.Scheme != "https" || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	port := 443
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != p {
			return "", false
		}
		port = n
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		// A no-SNI IP entry must refer to this exact private IPv4 socket.
		// The certificate is subsequently checked for an IP SAN, not a DNS SAN.
		if !ip.Is4() || !ip.IsPrivate() || ip != ap.Addr() || int(ap.Port()) != port {
			return "", false
		}
	} else if len(host) > 253 || !entryDomain.MatchString(host) || strings.Trim(host, "0123456789.") == "" {
		return "", false
	}
	return host, true
}

func nativeHTTPSMatchesSNI(host, serverName string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		// The TLS SNI HostName type is only for DNS. Literal-IP clients
		// omit it, and named TLS requests cannot use this IP-only listener.
		return ip.Is4() && ip.IsPrivate() && serverName == ""
	}
	return host != "" && strings.EqualFold(serverName, host)
}

// Read fixed names relative to an operator-controlled directory. Do not follow
// links out of it, read a FIFO, load an unbounded secret file, or log its contents.
func nativeFile(root *os.Root, name string, limit int64, private bool) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	allowed := func(info os.FileInfo) bool {
		return info.Mode().IsRegular() && info.Size() <= limit && (!private || info.Mode().Perm()&0077 == 0)
	}
	if !allowed(info) {
		return nil, errors.New("invalid_file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !allowed(st) || !os.SameFile(info, st) {
		return nil, errors.New("invalid_file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("invalid_file")
	}
	return data, nil
}

func loadNativeHTTPS(dir string, now time.Time) (*nativeHTTPSConfig, *tls.Config, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, errors.New("config_unreadable")
	}
	defer root.Close()
	b, err := nativeFile(root, nativeHTTPSFile, 4096, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, errors.New("config_unreadable")
	}
	var c nativeHTTPSConfig
	d := json.NewDecoder(bytes.NewReader(b))
	open, err := d.Token()
	if err != nil || open != json.Delim('{') {
		return nil, nil, errors.New("invalid_config")
	}
	seen := map[string]bool{}
	for d.More() {
		tok, err := d.Token()
		name, ok := tok.(string)
		if err != nil || !ok || seen[name] {
			return nil, nil, errors.New("invalid_config")
		}
		seen[name] = true
		var dst *string
		switch name {
		case "origin":
			dst = &c.Origin
		case "listen":
			dst = &c.Listen
		default:
			return nil, nil, errors.New("invalid_config")
		}
		if err := d.Decode(dst); err != nil {
			return nil, nil, errors.New("invalid_config")
		}
	}
	end, err := d.Token()
	var extra any
	if err != nil || end != json.Delim('}') || d.Decode(&extra) != io.EOF {
		return nil, nil, errors.New("invalid_config")
	}
	host, ok := c.hostname()
	if !ok {
		return nil, nil, errors.New("invalid_config")
	}
	certPEM, err := nativeFile(root, "native-https.crt", 256<<10, false)
	if err != nil {
		return nil, nil, errors.New("certificate_unreadable")
	}
	keyPEM, err := nativeFile(root, "native-https.key", 64<<10, true)
	if err != nil {
		return nil, nil, errors.New("key_unavailable_or_permissions")
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, nil, errors.New("invalid_key_pair")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || leaf.VerifyHostname(host) != nil || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, nil, errors.New("certificate_name_or_time")
	}
	serverUsage := len(leaf.ExtKeyUsage) == 0 && len(leaf.UnknownExtKeyUsage) == 0
	for _, use := range leaf.ExtKeyUsage {
		if use == x509.ExtKeyUsageAny || use == x509.ExtKeyUsageServerAuth {
			serverUsage = true
		}
	}
	if !serverUsage {
		return nil, nil, errors.New("certificate_usage")
	}
	// Client trust remains the browser's decision; never install a CA or
	// substitute a certificate. Enforce named SNI for DNS, no SNI for IP.
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert},
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if !nativeHTTPSMatchesSNI(host, hello.ServerName) {
				return nil, errors.New("unexpected_server_name")
			}
			return nil, nil
		}}
	return &c, cfg, nil
}

type nativeTLSContextKey struct{}

func nativeRequestOrigin(r *http.Request) string {
	if r == nil || r.TLS == nil {
		return ""
	}
	origin, _ := r.Context().Value(nativeTLSContextKey{}).(string)
	return origin
}

// The primary HTTP configuration and the actual request can differ. Report
// the latter without recording addresses, SNI, certificates, or key paths.
func markNativeAuthSummary(s map[string]any, r *http.Request) {
	if nativeRequestOrigin(r) != "" {
		s["native_https"] = true
		s["cookie_secure"] = true
		s["http_secure_cookie_mismatch"] = false
		s["origin_configured"] = true
		s["origin_valid"] = true
	}
}

func requestSessionCookie(r *http.Request) string {
	if nativeRequestOrigin(r) != "" {
		return nativeSessionCookie
	}
	return cookieName
}

func (a *App) signSession(r *http.Request, payload string) string {
	if origin := nativeRequestOrigin(r); origin != "" {
		return a.sign("native-https/v1\x00" + origin + "\x00" + payload)
	}
	return a.sign(payload) // preserve existing HTTP / registered ingress sessions.
}

func reservedHubCookie(n string) bool { return n == cookieName || n == nativeSessionCookie }

// This handler is installed exclusively on the real TLS server. Neither a
// source address (including a Docker gateway) nor any HTTP header grants it.
func (a *App) nativeHandler(c nativeHTTPSConfig) http.Handler {
	return a.nativeHandlerFor(c, a.ServeHTTP)
}

func (a *App) nativeHandlerFor(c nativeHTTPSConfig, next http.HandlerFunc) http.Handler {
	host, _ := c.hostname()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reject := func(status int, reason string) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-HomeHub-Auth-Reason", "native_"+reason)
			a.authDiagnostic("native_https_rejected", reason, status)
			http.Error(w, "HomeHub HTTPS 入口不匹配（native_"+reason+"）。", status)
		}
		if r.TLS == nil || !r.TLS.HandshakeComplete || !nativeHTTPSMatchesSNI(host, r.TLS.ServerName) ||
			normalizedOrigin("https://"+r.Host, false) != c.Origin {
			reject(http.StatusMisdirectedRequest, "authority_mismatch")
			return
		}
		if forwardingMetadata(r.Header) {
			reject(http.StatusBadRequest, "forwarded_headers")
			return
		}
		// Explicit Origin must always be this entry, even on the login page.
		// A browser that omits Origin can prove same-origin mutations by Referer.
		org := r.Header.Values("Origin")
		if len(org) > 1 || (len(org) == 1 && normalizedOrigin(org[0], false) != c.Origin) {
			reject(http.StatusForbidden, "origin_mismatch")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions && len(org) == 0 {
			ref := r.Header.Values("Referer")
			if len(ref) != 1 || normalizedOrigin(ref[0], true) != c.Origin {
				reject(http.StatusForbidden, "origin_missing")
				return
			}
		}
		ctx := context.WithValue(r.Context(), nativeTLSContextKey{}, c.Origin)
		next(w, r.WithContext(ctx))
	})
}

// A broken optional listener must not interrupt the supervisor's existing
// http://127.0.0.1:8080/healthz or silently downgrade requests on the TLS port.
func (a *App) startNativeHTTPS() {
	c, cfg, err := loadNativeHTTPS(filepath.Dir(a.file), time.Now())
	failed := func(reason string) {
		log.Printf("HomeHub optional native HTTPS unavailable: %s; existing HTTP unchanged", reason)
		a.event("native_https_unavailable", "", 0, 0, reason)
	}
	if err != nil {
		failed(err.Error()) // fixed categories from loadNativeHTTPS; never raw file errors.
		return
	}
	if c == nil {
		return
	}
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		failed("listen_failed")
		return
	}
	handler := a.nativeHandler(*c)
	if workspace, e := a.loadNativeWorkspace(*c); e != nil {
		log.Print("HomeHub native workspace not enabled: invalid registration or worker startup")
		a.event("native_workspace_unavailable", "", 0, 0, "invalid_registration")
	} else if workspace != nil {
		defer workspace.close()
		handler = workspace.handler(*c)
		log.Print("HomeHub native workspace enabled on dedicated HTTPS origin")
	}
	srv := &http.Server{Handler: handler, TLSConfig: cfg, ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 1 << 20, ErrorLog: log.New(io.Discard, "", 0)}
	log.Print("HomeHub optional native HTTPS listening; existing HTTP unchanged")
	a.event("native_https_listening", "", 200, 0, "")
	if err := srv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
		failed("serve_failed")
	}
}
