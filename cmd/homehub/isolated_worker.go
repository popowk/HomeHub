package main

// Process-isolated, fixed-operation RPC. A child receives only its one device
// registration, never the gateway signing key, CA private key, browser request or
// another device's bearer/session. This is not a different-OS-user sandbox.
import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var errIsolated = errors.New("isolated worker unavailable")

type isolatedFault struct {
	status int
	note   string
}

func (*isolatedFault) Error() string { return "registered device request failed" }

type isolatedBoot struct {
	Address, Name, Secret string
	Trust                 []byte
	Plain                 bool
}
type isolatedCall struct{ Op, Owner, User, Password, Library, Page, Token, OTP, Folder, Offset string }
type isolatedResult struct {
	State            string
	Overview         *nativeOverview
	Folders          *nativeDSMPage
	Status           int
	Note             string
	Snapshot         *qbitROSnapshot
	Pair             *nativeJFPair
	Libraries        []nativeJFLibrary
	Titles           *nativeJFPage
	Page, Next, Prev int
	Library          string
}
type isolatedWorker struct {
	cmd       *exec.Cmd
	client    *http.Client
	life      io.WriteCloser
	done      chan struct{}
	closeOnce sync.Once
	secret    string
	plain     bool
}

func startIsolatedWorker(dir, kind string, reg isolatedBoot) (*isolatedWorker, error) {
	if !isolatedDeviceKind(kind) {
		return nil, errIsolated
	}
	path := filepath.Join(dir, kind+".sock")
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	l, e := net.ListenUnix("unix", addr)
	if e != nil {
		return nil, errIsolated
	}
	l.SetUnlinkOnClose(false)
	defer l.Close()
	if os.Chmod(path, 0600) != nil {
		return nil, errIsolated
	}
	f, e := l.File()
	if e != nil {
		return nil, errIsolated
	}
	defer f.Close()
	exe, e := os.Executable()
	if e != nil {
		return nil, errIsolated
	}
	var token [32]byte
	if _, e = rand.Read(token[:]); e != nil {
		return nil, errIsolated
	}
	reg.Secret = base64.RawURLEncoding.EncodeToString(token[:])
	cmd := exec.Command(exe, "--isolated-worker", kind)
	cmd.ExtraFiles = []*os.File{f}
	cmd.Dir = dir
	cmd.Env = []string{} // no inherited agent or service secrets
	pipe, e := cmd.StdinPipe()
	if e != nil {
		return nil, errIsolated
	}
	if e = cmd.Start(); e != nil {
		pipe.Close()
		return nil, errIsolated
	}
	w := &isolatedWorker{cmd: cmd, life: pipe, done: make(chan struct{}), secret: reg.Secret, plain: reg.Plain}
	go func() { _ = cmd.Wait(); close(w.done) }()
	d := &net.Dialer{Timeout: time.Second}
	w.client = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: nil, MaxConnsPerHost: 10, MaxIdleConns: 2, IdleConnTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, host string) (net.Conn, error) {
			if network != "tcp" || host != "worker.invalid:80" {
				return nil, errIsolated
			}
			return d.DialContext(ctx, "unix", path)
		}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	b, e := json.Marshal(reg)
	if e != nil || len(b) > 256<<10 || binary.Write(pipe, binary.BigEndian, uint32(len(b))) != nil {
		w.close()
		return nil, errIsolated
	}
	_, e = pipe.Write(b)
	clear(b)
	if e != nil {
		w.close()
		return nil, errIsolated
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	r, e := w.call(ctx, isolatedCall{Op: "ready"})
	if e != nil || r.Status != 200 {
		w.close()
		return nil, errIsolated
	}
	return w, nil
}
func (w *isolatedWorker) close() {
	w.closeOnce.Do(func() {
		_ = w.life.Close()
		w.client.CloseIdleConnections()
		select {
		case <-w.done:
		case <-time.After(4 * time.Second):
			_ = w.cmd.Process.Kill()
			<-w.done
		}
	})
}
func (w *isolatedWorker) call(ctx context.Context, c isolatedCall) (isolatedResult, error) {
	var result isolatedResult
	select {
	case <-w.done:
		return result, errIsolated
	default:
	}
	b, e := json.Marshal(c)
	if e != nil || len(b) > 32<<10 {
		return result, errIsolated
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, "http://worker.invalid/", bytes.NewReader(b))
	if e != nil {
		return result, errIsolated
	}
	req.Header.Set("Authorization", "Bearer "+w.secret)
	res, e := w.client.Do(req)
	if e != nil {
		return result, errIsolated
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return result, errIsolated
	}
	b2, e := io.ReadAll(io.LimitReader(res.Body, (256<<10)+1))
	if e != nil || len(b2) > 256<<10 {
		return result, errIsolated
	}
	dec := json.NewDecoder(bytes.NewReader(b2))
	dec.DisallowUnknownFields()
	if dec.Decode(&result) != nil || dec.Decode(&struct{}{}) != io.EOF {
		return isolatedResult{}, errIsolated
	}
	return result, nil
}

// A browser never supplies a scope. Different workers get unrelated opaque
// aliases even for the same gateway session. Only the parent may register one.
func (w *isolatedWorker) scope(owner string) string {
	h := hmac.New(sha256.New, []byte(w.secret))
	h.Write([]byte("isolated-device/v1\x00" + owner))
	return hex.EncodeToString(h.Sum(nil))
}
func (p *nativePortal) isolatedAction(ctx context.Context, owner string, session *nativePortalSession, f url.Values, v *nativePortalView) error {
	op := f.Get("op")
	if len(op) < 3 {
		return jfInvalid
	}
	v.Tab, _, _ = strings.Cut(op, ".")
	if !isolatedDeviceKind(v.Tab) {
		return jfInvalid
	}
	w := p.workers[v.Tab]
	if w == nil {
		return errNativePortalUnavailable
	}
	alias := w.scope(owner)
	if !session.bound[v.Tab] {
		r, e := w.call(ctx, isolatedCall{Op: "bind", Owner: alias})
		if e != nil {
			return e
		}
		if r.Status != 200 {
			return errIsolated
		}
		if session.bound == nil {
			session.bound = make(map[string]bool)
		}
		session.bound[v.Tab] = true
	}
	r, e := w.call(ctx, isolatedCall{Op: op, Owner: alias, User: f.Get("user"), Password: f.Get("password"), Library: f.Get("library"), Page: f.Get("page"), Token: f.Get("token"), OTP: f.Get("otp"), Folder: f.Get("folder"), Offset: f.Get("offset")})
	if e != nil {
		return e
	}
	v.State, v.Overview, v.Folders = r.State, r.Overview, r.Folders
	switch r.Status {
	case 200:
	case 400, 403, 404, 409, 429, 502:
		return &isolatedFault{r.Status, r.Note}
	default:
		return errIsolated
	}
	v.Note = r.Note
	v.Snapshot = r.Snapshot
	v.Pair = r.Pair
	v.Libraries = r.Libraries
	v.Titles = r.Titles
	v.Page = r.Page
	v.Prev = r.Prev
	v.Next = r.Next
	v.Library = r.Library
	return nil
}

type isolatedChild struct {
	kind, secret string
	adapter      *nativePortal
	extended     *isolatedReadAdapter
	mu           sync.Mutex
	owners       map[string]*nativePortalSession
}

func (c *isolatedChild) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.RequestURI != "/" || r.Host != "worker.invalid" || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+c.secret)) {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var call isolatedCall
	if d.Decode(&call) != nil || d.Decode(&struct{}{}) != io.EOF {
		http.Error(w, "invalid", 400)
		return
	}
	out := c.run(r.Context(), call)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
func (c *isolatedChild) run(ctx context.Context, call isolatedCall) isolatedResult {
	bad := isolatedResult{Status: 400, Note: "操作参数无效"}
	if call.Op == "ready" || call.Op == "bind" || call.Op == "drop" {
		if call.User != "" || call.Password != "" || call.Library != "" || call.Page != "" || call.Token != "" || call.OTP != "" || call.Folder != "" || call.Offset != "" {
			return bad
		}
		if call.Op == "ready" {
			if call.Owner != "" {
				return bad
			}
			return isolatedResult{Status: 200}
		}
	}
	if len(call.Owner) != 64 {
		return bad
	}
	if _, e := hex.DecodeString(call.Owner); e != nil {
		return bad
	}
	if call.Op == "bind" {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.owners[call.Owner] == nil {
			if len(c.owners) >= maxSessions {
				return isolatedResult{Status: 429, Note: "会话数量已达上限"}
			}
			c.owners[call.Owner] = &nativePortalSession{}
		}
		return isolatedResult{Status: 200}
	}
	if call.Op == "drop" {
		c.drop(call.Owner)
		return isolatedResult{Status: 200}
	}
	if !strings.HasPrefix(call.Op, c.kind+".") {
		return bad
	}
	f := url.Values{"op": {call.Op}, "csrf": {""}}
	if call.Op == "q.login" || call.Op == "openwrt.login" || call.Op == "dsm.login" {
		f.Set("user", call.User)
		f.Set("password", call.Password)
	} else if call.User != "" || call.Password != "" {
		return bad
	}
	if call.Op == "j.titles" {
		f.Set("library", call.Library)
		f.Set("page", call.Page)
	} else if call.Library != "" || call.Page != "" {
		return bad
	}
	if call.Op == "pbh.login" {
		f.Set("token", call.Token)
	} else if call.Token != "" {
		return bad
	}
	if call.Op == "dsm.login" {
		f.Set("otp", call.OTP)
	} else if call.OTP != "" {
		return bad
	}
	if call.Op == "dsm.folders" {
		f.Set("folder", call.Folder)
		f.Set("offset", call.Offset)
	} else if call.Folder != "" || call.Offset != "" {
		return bad
	}
	if !nativePortalFields(f) {
		return bad
	}
	c.mu.Lock()
	s := c.owners[call.Owner]
	c.mu.Unlock()
	if s == nil {
		return isolatedResult{Status: 409, Note: "会话未登记"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dead || ctx.Err() != nil {
		return isolatedResult{Status: 409, Note: "会话已失效"}
	}
	if c.extended != nil {
		return c.extended.execute(ctx, s, call)
	}
	v := nativePortalView{}
	e := c.adapter.action(ctx, call.Owner, s, f, &v)
	if e != nil {
		status, note := nativePortalError(e)
		return isolatedResult{Status: status, Note: note}
	}
	return isolatedResult{Status: 200, Note: v.Note, Snapshot: v.Snapshot, Pair: v.Pair, Libraries: v.Libraries, Titles: v.Titles, Page: v.Page, Next: v.Next, Prev: v.Prev, Library: v.Library}
}
func (c *isolatedChild) drop(owner string) {
	c.mu.Lock()
	s := c.owners[owner]
	delete(c.owners, owner)
	c.mu.Unlock()
	if s != nil {
		s.mu.Lock()
		s.dead = true
		q := s.takeQ()
		s.clearRead()
		s.mu.Unlock()
		if q != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = q.Logout(ctx)
			cancel()
		}
	}
	if c.adapter.j != nil {
		_ = c.adapter.j.revoke(owner)
	}
}
func isolatedDeviceKind(kind string) bool {
	switch kind {
	case "q", "j", "openwrt", "pbh", "dsm":
		return true
	}
	return false
}
func isolatedWorkerMain(args []string) error {
	if len(args) != 1 || !isolatedDeviceKind(args[0]) {
		return errIsolated
	}
	f := os.NewFile(3, "isolated-device-socket")
	if f == nil {
		return errIsolated
	}
	defer f.Close()
	l, e := net.FileListener(f)
	if e != nil {
		return errIsolated
	}
	defer l.Close()
	ul, ok := l.(*net.UnixListener)
	if !ok {
		return errIsolated
	}
	path := ul.Addr().String()
	dir := filepath.Dir(path)
	name := filepath.Base(dir)
	if filepath.Base(path) != args[0]+".sock" || dir != filepath.Join("/tmp", name) ||
		!strings.HasPrefix(name, "hh-ipc-") && !strings.HasPrefix(name, "hh-workspace-") {
		return errIsolated
	}
	fi, e := os.Lstat(dir)
	if e != nil || !fi.IsDir() || fi.Mode().Perm()&0077 != 0 {
		return errIsolated
	}
	// Remove only our inherited socket in a dedicated private directory. Also
	// remove the (empty) directory after the last worker; never traverse it.
	defer func() { _ = ul.Close(); _ = os.Remove(dir) }()
	ul.SetUnlinkOnClose(true)
	var size uint32
	if binary.Read(os.Stdin, binary.BigEndian, &size) != nil || size == 0 || size > 256<<10 {
		return errIsolated
	}
	data := make([]byte, size)
	if _, e := io.ReadFull(os.Stdin, data); e != nil {
		return errIsolated
	}
	var b isolatedBoot
	if json.Unmarshal(data, &b) != nil {
		return errIsolated
	}
	clear(data)
	addr, e := netip.ParseAddrPort(b.Address)
	if e != nil || b.Address != addr.String() || addr.Port() == 0 || len(b.Secret) != 43 {
		return errIsolated
	}
	up := nativeLaneBackend{addr: addr, name: b.Name}
	if b.Plain {
		if b.Name != "" || len(b.Trust) != 0 {
			return errIsolated
		}
		up.plain, e = newExistingLANClient(addr)
	} else {
		up.roots = x509.NewCertPool()
		if b.Name == "" || !up.roots.AppendCertsFromPEM(b.Trust) {
			return errIsolated
		}
	}
	if e != nil {
		return errIsolated
	}
	a := &nativePortal{}
	child := &isolatedChild{kind: args[0], secret: b.Secret, adapter: a, owners: make(map[string]*nativePortalSession)}
	switch args[0] {
	case "q":
		a.q, e = up.qbit()
	case "j":
		a.j, e = up.jellyfin()
	case "openwrt", "pbh", "dsm":
		if b.Plain {
			return errIsolated
		}
		reg := nativeStatusRegistration{Addr: addr, TLSName: b.Name, Roots: up.roots}
		ep, e := newNativeRegisteredHTTPS(reg.Addr, reg.TLSName, reg.Roots)
		if e != nil {
			return errIsolated
		}
		ep.http.CloseIdleConnections()
		child.extended = &isolatedReadAdapter{kind: args[0], reg: reg}
	default:
		return errIsolated
	}
	if e != nil {
		return errIsolated
	}
	srv := &http.Server{Handler: child, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 35 * time.Second, MaxHeaderBytes: 8192}
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); _ = srv.Close() }() // also stop if parent dies unexpectedly
	if e := srv.Serve(l); e != nil && !errors.Is(e, http.ErrServerClosed) {
		return errIsolated
	}
	return nil
}
