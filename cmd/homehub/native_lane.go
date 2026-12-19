package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const nativeLaneCommand = "--native-lane"

type nativeLaneTarget struct{ address, name, existingHTTPAddress string }
type nativeLaneConfig struct {
	listen string
	q, j   *nativeLaneTarget
}
type nativeLane struct {
	front  netip.AddrPort
	tls    *tls.Config
	portal *nativePortal
}

// This is a separate process mode, not an added route on the ordinary HomeHub
// listener. It has its own credentials, settings and signing key.
func nativeLaneMain(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: homehub --native-lane /absolute/private-config-dir")
	}
	lane, e := loadNativeLane(args[0], time.Now())
	if e != nil {
		return e
	}
	l, e := net.Listen("tcp", lane.front.String())
	if e != nil {
		lane.portal.close()
		return errors.New("native lane: loopback port unavailable")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return lane.serve(ctx, l, func() { log.Printf("HomeHub native lane listening at https://%s", lane.front) })
}

func (l *nativeLane) serve(ctx context.Context, ln net.Listener, ready func()) error {
	defer ln.Close()
	if ln.Addr().Network() != "tcp" || ln.Addr().String() != l.front.String() {
		l.portal.close()
		return errors.New("native lane: unexpected listener address")
	}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &http.Server{Handler: l.portal, TLSConfig: l.tls, ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return base }}
	result := make(chan error, 1)
	go func() { result <- srv.ServeTLS(ln, "", "") }()
	ready()
	var err error
	select {
	case e := <-result:
		if !errors.Is(e, http.ErrServerClosed) {
			err = errors.New("native lane: HTTPS listener stopped unexpectedly")
		}
		cancel()
	case <-ctx.Done():
		cancel() // Stop in-flight device work before waiting for request handlers.
		stop, done := context.WithTimeout(context.Background(), 10*time.Second)
		e := srv.Shutdown(stop)
		done()
		if e != nil {
			_ = srv.Close()
			err = errors.New("native lane: connection drain timed out")
		}
		if e := <-result; !errors.Is(e, http.ErrServerClosed) {
			err = errors.New("native lane: HTTPS listener stopped unexpectedly")
		}
	}
	l.portal.close() // Invalidate signed sessions, detach tokens, and drain best-effort upstream logout.
	return err
}

// Exact field names, no duplicates, no nulls and no additional JSON value.
func laneObject(d *json.Decoder, fields map[string]func() error) error {
	invalid := errors.New("native lane: invalid configuration fields")
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return invalid
	}
	for d.More() {
		tok, e = d.Token()
		name, ok := tok.(string)
		if e != nil || !ok || fields[name] == nil {
			return invalid
		}
		if e = fields[name](); e != nil {
			return invalid
		}
		delete(fields, name)
	}
	tok, e = d.Token()
	if e != nil || tok != json.Delim('}') {
		return invalid
	}
	return nil
}
func laneString(d *json.Decoder, s *string) func() error {
	return func() error {
		var v *string
		if d.Decode(&v) != nil || v == nil {
			return errors.New("expected string")
		}
		*s = *v
		return nil
	}
}
func decodeNativeLane(r io.Reader) (nativeLaneConfig, error) {
	var c nativeLaneConfig
	d := json.NewDecoder(r)
	target := func(out **nativeLaneTarget) func() error {
		return func() error {
			t := new(nativeLaneTarget)
			var https, plain bool
			field := func(dst *string, seen *bool) func() error {
				return func() error { *seen = true; return laneString(d, dst)() }
			}
			if e := laneObject(d, map[string]func() error{
				"address": field(&t.address, &https), "tls_name": field(&t.name, &https),
				"existing_http_address": field(&t.existingHTTPAddress, &plain),
			}); e != nil || plain && (https || t.existingHTTPAddress == "") {
				return errors.New("native lane: use one transport per registered device")
			}
			*out = t
			return nil
		}
	}
	e := laneObject(d, map[string]func() error{"listen": laneString(d, &c.listen), "qbittorrent": target(&c.q), "jellyfin": target(&c.j)})
	var extra any
	if e != nil || d.Decode(&extra) != io.EOF || c.q == nil && c.j == nil {
		return nativeLaneConfig{}, errors.New("native lane: invalid configuration")
	}
	return c, nil
}
func laneAddr(raw string) (netip.AddrPort, bool) {
	a, e := netip.ParseAddrPort(raw)
	return a, e == nil && a.String() == raw && a.IsValid() && a.Port() != 0 && !a.Addr().Is4In6() && a.Addr().Zone() == ""
}
func laneFront(raw string) (netip.AddrPort, error) {
	a, ok := laneAddr(raw)
	if !ok || !a.Addr().IsLoopback() || a.Port() < 1024 || a.Port() == 8080 || a.Port() == 8098 {
		return netip.AddrPort{}, errors.New("native lane: use an unreserved literal loopback address and port")
	}
	return a, nil
}
func laneTarget(t *nativeLaneTarget, front netip.AddrPort) (netip.AddrPort, string, error) {
	a, ok := laneAddr(t.address)
	name := t.name
	bad := errors.New("native lane: invalid registered HTTPS device")
	if !ok || !(a.Addr().IsLoopback() || a.Addr().IsPrivate()) || a == front {
		return netip.AddrPort{}, "", bad
	}
	if name == "" {
		name = a.Addr().String()
	} else if ip, e := netip.ParseAddr(name); e == nil {
		if ip != a.Addr() {
			return netip.AddrPort{}, "", bad
		}
	} else if len(name) > 253 || !entryDomain.MatchString(name) {
		return netip.AddrPort{}, "", bad
	}
	return a, name, nil
}

func laneRoot(dir string) (*os.Root, error) {
	bad := errors.New("native lane: use an absolute private configuration directory")
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, bad
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, bad
	}
	r, e := os.OpenRoot(dir)
	if e != nil {
		return nil, bad
	}
	s, e := r.Stat(".")
	if e != nil || !os.SameFile(info, s) {
		r.Close()
		return nil, bad
	}
	return r, nil
}

// The default trust store is not used by the device clients. Only certificates
// from the respective fixed file are considered, with normal chain/name checks.
func laneTrust(root *os.Root, file string) (*x509.CertPool, error) {
	bad := errors.New("native lane: device trust PEM is missing or invalid")
	b, e := nativeFile(root, file, 128<<10, false)
	if e != nil {
		return nil, bad
	}
	pool := x509.NewCertPool()
	for n := 0; ; n++ {
		b = bytes.TrimSpace(b)
		if len(b) == 0 && n > 0 {
			return pool, nil
		}
		if n >= 16 || !bytes.HasPrefix(b, []byte("-----BEGIN CERTIFICATE-----")) {
			return nil, bad
		}
		block, rest := pem.Decode(b)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return nil, bad
		}
		cert, e := x509.ParseCertificate(block.Bytes)
		if e != nil {
			return nil, bad
		}
		pool.AddCert(cert)
		b = rest
	}
}
func laneTLS(root *os.Root, front netip.AddrPort, now time.Time) (*tls.Config, error) {
	bad := errors.New("native lane: HTTPS certificate/key unavailable or does not match loopback IP")
	cert, e := nativeFile(root, "native-lane.crt", 256<<10, false)
	if e != nil {
		return nil, bad
	}
	key, e := nativeFile(root, "native-lane.key", 64<<10, true)
	if e != nil {
		return nil, bad
	}
	defer clear(key)
	pair, e := tls.X509KeyPair(cert, key)
	if e != nil {
		return nil, bad
	}
	leaf, e := x509.ParseCertificate(pair.Certificate[0])
	if e != nil || leaf.VerifyHostname(front.Addr().String()) != nil || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, bad
	}
	use := len(leaf.ExtKeyUsage) == 0 && len(leaf.UnknownExtKeyUsage) == 0
	for _, value := range leaf.ExtKeyUsage {
		use = use || value == x509.ExtKeyUsageServerAuth || value == x509.ExtKeyUsageAny
	}
	if !use {
		return nil, bad
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, nil
}
func lanePassword(root *os.Root) (*PasswordRecord, error) {
	bad := errors.New("native lane: password file must be private and contain a new 16–256 byte password")
	b, e := nativeFile(root, "native-lane.password", 258, true)
	if e != nil {
		return nil, bad
	}
	defer clear(b)
	p := bytes.TrimSuffix(bytes.TrimSuffix(b, []byte("\n")), []byte("\r"))
	if len(p) < 16 || len(p) > 256 || !utf8.Valid(p) || bytes.ContainsFunc(p, unicode.IsControl) || len(bytes.TrimSpace(p)) == 0 {
		return nil, bad
	}
	var salt [32]byte
	if _, e = rand.Read(salt[:]); e != nil {
		return nil, errors.New("native lane: key generation failed")
	}
	sum := derivePassword(string(p), salt[:], passwordRounds)
	defer clear(sum)
	return &PasswordRecord{Version: 1, Salt: base64.RawStdEncoding.EncodeToString(salt[:]), Hash: base64.RawStdEncoding.EncodeToString(sum)}, nil
}
func laneTOTP(root *os.Root) ([]byte, error) {
	raw, e := nativeFile(root, "native-lane.totp", 258, true)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	bad := errors.New("native lane: invalid private TOTP file")
	if e != nil {
		return nil, bad
	}
	defer clear(raw)
	t, e := parseTOTPSecret(strings.TrimSpace(string(raw)))
	if e != nil || len(t) == 0 {
		return nil, bad
	}
	return t, nil
}
func loadNativeLane(dir string, now time.Time) (*nativeLane, error) {
	r, e := laneRoot(dir)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	b, e := nativeFile(r, "native-lane.json", 4096, false)
	if e != nil {
		return nil, errors.New("native lane: configuration unavailable")
	}
	c, e := decodeNativeLane(bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	front, e := laneFront(c.listen)
	if e != nil {
		return nil, e
	}
	var q *qbitRODevice
	var j *nativeJellyfin
	var qa netip.AddrPort
	if c.q != nil {
		up, e := c.q.backend(r, front, "qbittorrent-ca.pem")
		if e != nil {
			return nil, e
		}
		qa = up.addr
		q, e = up.qbit()
		if e != nil {
			return nil, e
		}
	}
	if c.j != nil {
		up, e := c.j.backend(r, front, "jellyfin-ca.pem")
		if e != nil {
			return nil, e
		}
		if qa == up.addr {
			return nil, errors.New("native lane: the device addresses must differ")
		}
		j, e = up.jellyfin()
		if e != nil {
			return nil, e
		}
	}
	tc, e := laneTLS(r, front, now)
	if e != nil {
		return nil, e
	}
	password, e := lanePassword(r)
	if e != nil {
		return nil, e
	}
	totp, e := laneTOTP(r)
	if e != nil {
		return nil, e
	}
	key := make([]byte, 32)
	if _, e = rand.Read(key); e != nil {
		return nil, errors.New("native lane: key generation failed")
	}
	a := &App{origin: "https://" + front.String(), secure: true, key: key, storedPassword: password, totpSecret: totp}
	p, e := newNativePortal(a, front, q, j, false)
	if e != nil {
		return nil, e
	}
	return &nativeLane{front, tc, p}, nil
}
