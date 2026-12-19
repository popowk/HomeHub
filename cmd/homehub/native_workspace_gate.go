// Native workspace host-side authorization seam. No public route or worker is
// registered on startup. See docs/native-workspace-auth.md before wiring.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type nativeWorkspaceWorker interface {
	// A factory is statically bound to exactly one registered device. The worker
	// receives no HomeHub request, cookie, user id, target URL, password or auth header.
	Open(ctx context.Context) (nativeWorkspaceView, error)
}
type nativeWorkspaceView interface {
	// ctx is clean, revocable and has a deadline. A driver must honor cancellation.
	Snapshot(ctx context.Context) (image.Image, error)
	Click(ctx context.Context, x, y int) error
	Close(ctx context.Context) error
}
type nativeLease struct {
	owner  string
	id     string
	life   context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	view   nativeWorkspaceView
}
type nativeWorkspaceGate struct {
	host      *App
	origin    string
	authority string
	workers   map[string]nativeWorkspaceWorker // immutable after construction
	mu        sync.Mutex
	leases    map[string]*nativeLease
}

var errNativeSetup = errors.New("native workspace not configured for a trusted-only control origin")

// An unexported constructor for an independent trusted control mux. Never
// attach this handler alongside untrusted device HTML on the same origin.
// Default (feature off, zero value, or missing configuration) cannot serve.
func newNativeWorkspaceGate(a *App, enabled bool, origin string, registry map[string]nativeWorkspaceWorker) (*nativeWorkspaceGate, error) {
	if !enabled {
		return &nativeWorkspaceGate{}, nil
	}
	u, err := url.Parse(origin)
	if err != nil || a == nil || u.Host == "" || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || origin != normalizedOrigin(origin, false) || len(registry) == 0 || len(registry) > 64 {
		return nil, errNativeSetup
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()) != nil && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errNativeSetup
	}
	workers := make(map[string]nativeWorkspaceWorker, len(registry))
	for id, w := range registry {
		if !idRE.MatchString(id) || w == nil {
			return nil, errNativeSetup
		}
		workers[id] = w
	}
	return &nativeWorkspaceGate{host: a, origin: origin, authority: u.Host, workers: workers, leases: map[string]*nativeLease{}}, nil
}

// Validate with HomeHub's existing signed-cookie and session-revocation
// implementation. Use only the server-side lifetime context, never r.Context()
// as the worker context (request values are not an authorization channel).
func nativeSession(a *App, r *http.Request) (string, context.Context, bool) {
	if len(r.CookiesNamed(requestSessionCookie(r))) != 1 || a.cookieFailure(r) != "" {
		return "", nil, false
	}
	_, release, ok := a.bindProxySession(r)
	if !ok {
		return "", nil, false
	}
	defer release()
	c, err := r.Cookie(requestSessionCookie(r))
	if err != nil {
		return "", nil, false
	}
	fields := strings.Split(c.Value, ".")
	if len(fields) != 3 {
		return "", nil, false
	}
	id := fields[1]
	a.authMu.Lock()
	defer a.authMu.Unlock()
	s := a.sessionStreams[id]
	if s == nil || s.ctx.Err() != nil {
		return "", nil, false
	}
	return id, s.ctx, true
}

type nativeCommand struct {
	op, device, handle string
	x, y               int
}

// Exact keys and types; reject duplicate keys and trailing JSON.
func readNativeCommand(r io.Reader) (nativeCommand, bool) {
	var c nativeCommand
	d := json.NewDecoder(r)
	tok, e := d.Token()
	if e != nil || tok != json.Delim('{') {
		return c, false
	}
	fields := map[string]bool{}
	for d.More() {
		t, e := d.Token()
		k, ok := t.(string)
		if e != nil || !ok || fields[k] {
			return c, false
		}
		fields[k] = true
		var v any
		switch k {
		case "op":
			v = &c.op
		case "device":
			v = &c.device
		case "view":
			v = &c.handle
		case "x":
			v = &c.x
		case "y":
			v = &c.y
		default:
			return c, false
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil || string(raw) == "null" || json.Unmarshal(raw, v) != nil {
			return c, false
		}
	}
	tok, e = d.Token()
	if e != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return c, false
	}
	if c.op == "open" {
		return c, len(fields) == 2 && fields["device"] && idRE.MatchString(c.device)
	}
	if (c.op == "frame" || c.op == "close" || c.op == "click") && fields["view"] && len(c.handle) == 32 {
		if c.op == "click" {
			return c, len(fields) == 4 && fields["x"] && fields["y"] && c.x >= 0 && c.x < 1024 && c.y >= 0 && c.y < 768
		}
		return c, len(fields) == 2
	}
	return c, false
}
func nativeOpCtx(life, request context.Context) (context.Context, func()) {
	ctx, cancel := context.WithTimeout(life, 6*time.Second)
	stop := context.AfterFunc(request, cancel)
	if request.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}
func (g *nativeWorkspaceGate) remove(id string, v *nativeLease) {
	g.mu.Lock()
	if g.leases[id] != v {
		g.mu.Unlock()
		return
	}
	delete(g.leases, id)
	g.mu.Unlock()
	v.cancel()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.view != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = v.view.Close(ctx)
		v.view = nil
	}
}
func (g *nativeWorkspaceGate) open(r *http.Request, owner string, ownerCtx context.Context, device string) (string, int) {
	worker, registered := g.workers[device]
	if !registered {
		return "", 404
	}
	var buf [24]byte
	if _, e := rand.Read(buf[:]); e != nil {
		return "", 503
	}
	id := base64.RawURLEncoding.EncodeToString(buf[:])
	g.mu.Lock()
	if ownerCtx.Err() != nil {
		g.mu.Unlock()
		return "", 401
	}
	count := 0
	for _, v := range g.leases {
		if v.owner == owner {
			count++
		}
	}
	if count >= 4 || len(g.leases) >= 32 || g.leases[id] != nil {
		g.mu.Unlock()
		return "", 429
	}
	life, cancel := context.WithTimeout(ownerCtx, 10*time.Minute)
	v := &nativeLease{owner: owner, id: device, life: life, cancel: cancel}
	g.leases[id] = v
	g.mu.Unlock()
	context.AfterFunc(life, func() { g.remove(id, v) })
	v.mu.Lock()
	if life.Err() != nil {
		v.mu.Unlock()
		g.remove(id, v)
		return "", 410
	}
	ctx, end := nativeOpCtx(life, r.Context())
	view, e := worker.Open(ctx)
	ctxErr := ctx.Err()
	end()
	v.view = view
	v.mu.Unlock()
	if e != nil || view == nil || ctxErr != nil || life.Err() != nil {
		g.remove(id, v)
		return "", 502
	}
	return id, 200
}
func nativeDeny(w http.ResponseWriter, status int) { http.Error(w, http.StatusText(status), status) }
func (g *nativeWorkspaceGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	if g == nil || g.host == nil || r.URL.EscapedPath() != "/" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Host != g.authority {
		nativeDeny(w, 404)
		return
	}
	if strings.HasPrefix(g.origin, "http://") {
		src, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(src)
		if err != nil || ip == nil || !ip.IsLoopback() || forwardingMetadata(r.Header) || r.TLS != nil {
			nativeDeny(w, 403)
			return
		}
	} else if r.TLS == nil {
		source, reason := g.host.publicOrigin(r)
		if source != g.origin || reason != "" {
			nativeDeny(w, 403)
			return
		}
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		nativeDeny(w, 405)
		return
	}
	if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != g.origin || g.host.originFailure(r) != "" || len(r.Header.Values("X-HH-Workspace")) != 1 || r.Header.Get("X-HH-Workspace") != "1" {
		nativeDeny(w, 403)
		return
	}
	med, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || med != "application/json" {
		nativeDeny(w, 415)
		return
	}
	owner, ownerCtx, ok := nativeSession(g.host, r)
	if !ok {
		nativeDeny(w, 401)
		return
	}
	c, ok := readNativeCommand(http.MaxBytesReader(w, r.Body, 2048))
	if !ok {
		nativeDeny(w, 400)
		return
	}
	if c.op == "open" {
		id, status := g.open(r, owner, ownerCtx, c.device)
		if status != 200 {
			nativeDeny(w, status)
			return
		}
		if ownerCtx.Err() != nil || g.host.cookieFailure(r) != "" {
			nativeDeny(w, 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"view": id})
		return
	}
	g.mu.Lock()
	v := g.leases[c.handle]
	g.mu.Unlock()
	if v == nil || v.owner != owner || v.life.Err() != nil {
		nativeDeny(w, 404)
		return
	}
	if c.op == "close" {
		g.remove(c.handle, v)
		w.WriteHeader(204)
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.life.Err() != nil || v.view == nil {
		nativeDeny(w, 410)
		return
	}
	ctx, end := nativeOpCtx(v.life, r.Context())
	defer end()
	if c.op == "click" {
		if e := v.view.Click(ctx, c.x, c.y); e != nil || ctx.Err() != nil {
			nativeDeny(w, 502)
			return
		}
		if g.host.cookieFailure(r) != "" {
			nativeDeny(w, 401)
			return
		}
		w.WriteHeader(204)
		return
	}
	img, e := v.view.Snapshot(ctx)
	if e != nil || img == nil || ctx.Err() != nil {
		nativeDeny(w, 502)
		return
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 1024 || b.Dy() > 768 {
		nativeDeny(w, 502)
		return
	}
	var payload bytes.Buffer
	if png.Encode(&payload, img) != nil {
		nativeDeny(w, 502)
		return
	}
	if ctx.Err() != nil || g.host.cookieFailure(r) != "" {
		nativeDeny(w, 401)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(payload.Bytes())
}
