package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"
)

//go:embed isolated_portal.html
var isolatedHTML string

// The release keeps its original default service. The isolated mode does not
// start the normal 8080 listener, the raw HTML proxy, or an upstream browser.
func isolatedMain(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: homehub --isolated-portal /absolute/private/config")
	}
	configDir := args[0]
	root, e := laneRoot(configDir)
	if e != nil {
		return e
	}
	defer root.Close()
	conf, tlsConfig, e := loadNativeHTTPS(configDir, time.Now())
	if e != nil || conf == nil {
		return errors.New("isolated portal requires a valid native HTTPS registration")
	}
	front, ok := laneAddr(conf.Listen)
	if !ok {
		return errors.New("invalid isolated HTTPS bind")
	}
	b, e := nativeFile(root, "isolated-devices.json", 4096, true)
	if e != nil {
		return errors.New("isolated-devices.json missing or not private")
	}
	cfg, e := decodeNativeLane(bytes.NewReader(b))
	if e != nil {
		return e
	}
	if cfg.listen != conf.Listen {
		return errors.New("isolated device and native HTTPS listen settings must match")
	}
	passwordFile := "isolated.password"
	if _, err := root.Lstat(passwordFile); errors.Is(err, os.ErrNotExist) {
		passwordFile = "native-lane.password"
	}
	password, e := lanePasswordFile(root, passwordFile, errors.New("isolated portal needs a private 16–256 byte password"))
	if e != nil {
		return e
	}
	totp, e := laneTOTP(root)
	if e != nil {
		return e
	}
	var key [32]byte
	if _, e = rand.Read(key[:]); e != nil {
		return errors.New("unable to initialize gateway")
	}
	a := &App{origin: conf.Origin, key: key[:], storedPassword: password, totpSecret: totp, secure: true}
	tmpl, e := template.New("isolated").Parse(isolatedHTML)
	if e != nil {
		return errors.New("isolated template invalid")
	}
	originID := sha256.Sum256([]byte("isolated-portal-cookie/v1\x00" + conf.Origin))
	p := &nativePortal{hub: a, front: front, origin: conf.Origin, cookie: "__Host-homehub_isolated_" + hex.EncodeToString(originID[:9]), tpl: tmpl, workers: map[string]*isolatedWorker{}, sessions: make(map[string]*nativePortalSession)}
	// Fixed short parent: Unix socket paths are limited to about 100 bytes on macOS.
	// MkdirTemp creates an unguessable mode-0700 directory; no networked IPC exists.
	dir, e := os.MkdirTemp("/tmp", "hh-ipc-")
	if e != nil {
		return errors.New("private IPC directory unavailable")
	}
	defer os.RemoveAll(dir)
	defer p.close()
	type device struct {
		id, ca string
		target *nativeLaneTarget
	}
	slots := []device{{"q", "qbittorrent-ca.pem", cfg.q}, {"j", "jellyfin-ca.pem", cfg.j}}
	used := map[netip.AddrPort]bool{}
	for _, d := range slots {
		if d.target == nil {
			continue
		}
		reg, e := d.target.backend(root, front, d.ca)
		if e != nil {
			return e
		}
		if used[reg.addr] {
			return errors.New("registered device addresses must differ")
		}
		used[reg.addr] = true
		boot := isolatedBoot{Address: reg.addr.String(), Name: reg.name, Plain: reg.plain != nil}
		if !boot.Plain {
			boot.Trust, e = nativeFile(root, d.ca, 128<<10, false)
			if e != nil {
				return e
			}
		}
		worker, e := startIsolatedWorker(dir, d.id, boot)
		if e != nil {
			return fmt.Errorf("isolated device %s did not start", d.id)
		}
		p.workers[d.id] = worker
	}
	ln, e := net.Listen("tcp", front.String())
	if e != nil {
		return errors.New("isolated HTTPS port unavailable")
	}
	defer ln.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &http.Server{Handler: a.nativeHandlerFor(*conf, p.ServeHTTP), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return base }}
	result := make(chan error, 1)
	go func() { result <- srv.Serve(tls.NewListener(ln, tlsConfig)) }()
	fmt.Fprintf(os.Stderr, "HomeHub isolated portal ready at %s (%d device workers)\n", conf.Origin, len(p.workers))
	select {
	case e = <-result:
		if !errors.Is(e, http.ErrServerClosed) {
			return errors.New("isolated HTTPS listener stopped")
		}
	case <-ctx.Done():
		cancel()
		deadline, done := context.WithTimeout(context.Background(), 3*time.Second)
		e = srv.Shutdown(deadline)
		done()
		if e != nil {
			_ = srv.Close()
		}
		<-result
	}
	return nil
}
