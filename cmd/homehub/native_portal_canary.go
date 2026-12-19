//go:build homehub_native_canary

package main

// Opt-in synthetic integration seam. No init, production route or configuration hook.
import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"errors"
	"html/template"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed native_portal_canary.html
var nativeCanaryHTML string

type nativeCanary struct {
	hub            *App
	front          netip.AddrPort
	origin, cookie string
	q              *qbitRODevice
	j              *nativeJellyfin
	tpl            *template.Template
	mu             sync.Mutex
	closed         bool
	sessions       map[string]*nativeCanarySession
}
type nativeCanarySession struct {
	mu   sync.Mutex
	stop func() bool
	done sync.Once
	dead bool
	life context.Context
	q    *qbitROSession
	qt   *time.Timer
}
type nativeCanaryView struct {
	CSRF, Tab, Note, Library string
	Snapshot                 *qbitROSnapshot
	Pair                     *nativeJFPair
	Libraries                []nativeJFLibrary
	Titles                   *nativeJFPage
	Page, Next, Prev         int
}

func nativeCanaryLocal(a netip.AddrPort) bool {
	return a.IsValid() && a.Port() != 0 && a.Addr().Zone() == "" && a.Addr().Unmap().IsLoopback()
}

// Only literal, caller-owned loopback fixtures; no URL from form fields or headers.
// The test runner owns a disposable App with a separate signing key and no state file.
func newNativeCanary(a *App, front, q, j netip.AddrPort, qr, jr *x509.CertPool) (*nativeCanary, error) {
	if a == nil || a.file != "" || a.durableSessions || a.secure || len(a.key) < 32 || a.origin != "http://"+front.String() || !nativeCanaryLocal(front) || !nativeCanaryLocal(q) || !nativeCanaryLocal(j) || q == j || front == q || front == j || qr == nil || jr == nil {
		return nil, errors.New("invalid synthetic fixture configuration")
	}
	qd, e := newQBitRODevice(qbitROConfig{Addr: q, Roots: qr})
	if e != nil {
		return nil, e
	}
	jd, e := newNativeJellyfin("https://"+j.String(), j, jr)
	if e != nil {
		return nil, e
	}
	tpl, e := template.New("portal").Parse(nativeCanaryHTML)
	if e != nil {
		return nil, e
	}
	return &nativeCanary{hub: a, front: front, origin: a.origin, cookie: "hh_canary_" + a.sign("test-cookie-name/v1")[:16], q: qd, j: jd, tpl: tpl, sessions: map[string]*nativeCanarySession{}}, nil
}

// Use the existing signed-session implementation. Only the ephemeral canary cookie
// is translated for App.login/bindProxySession; other loopback cookies never enter it.
func (p *nativeCanary) signedRequest(r *http.Request) (*http.Request, bool) {
	cs := r.CookiesNamed(p.cookie)
	if len(cs) > 1 {
		return nil, false
	}
	c := r.Clone(r.Context())
	c.Header.Del("Cookie")
	if len(cs) == 1 {
		c.AddCookie(&http.Cookie{Name: cookieName, Value: cs[0].Value})
	}
	return c, true
}

type nativeCanaryWriter struct {
	http.ResponseWriter
	name  string
	wrote bool
}

func (w *nativeCanaryWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	cookies := (&http.Response{Header: w.Header()}).Cookies()
	w.Header().Del("Set-Cookie")
	for _, c := range cookies {
		if c.Name == cookieName {
			c.Name = w.name
			http.SetCookie(w.ResponseWriter, c)
		}
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *nativeCanaryWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}

func (p *nativeCanary) state(r *http.Request) (string, *nativeCanarySession) {
	c, e := r.Cookie(cookieName)
	if e != nil {
		return "", nil
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return "", nil
	}
	p.hub.authMu.Lock()
	stream := p.hub.sessionStreams[parts[1]] // Created only by a successful bindProxySession.
	p.hub.authMu.Unlock()
	if stream == nil {
		return "", nil
	}
	h := sha256.Sum256([]byte(c.Value))
	k := hex.EncodeToString(h[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || stream.ctx.Err() != nil {
		return "", nil
	}
	if s := p.sessions[k]; s != nil {
		return k, s
	}
	if len(p.sessions) >= maxSessions {
		return "", nil
	}
	s := &nativeCanarySession{life: stream.ctx}
	p.sessions[k] = s
	s.stop = context.AfterFunc(stream.ctx, func() { p.drop(k, s) })
	return k, s
}

// The owner lock protects both the session pointer and its expiry callback.
func (s *nativeCanarySession) takeQ() *qbitROSession {
	q := s.q
	s.q = nil
	if s.qt != nil {
		s.qt.Stop()
		s.qt = nil
	}
	return q
}
func (s *nativeCanarySession) rememberQ(q *qbitROSession) {
	s.q = q
	s.qt = time.AfterFunc(time.Until(q.until), func() {
		s.mu.Lock()
		if s.q != q {
			s.mu.Unlock()
			return
		}
		s.takeQ()
		s.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = q.Logout(ctx)
	})
}

func (p *nativeCanary) drop(k string, s *nativeCanarySession) {
	s.done.Do(func() {
		p.mu.Lock()
		if p.sessions[k] == s {
			delete(p.sessions, k)
		}
		s.stop()
		p.mu.Unlock()
		s.mu.Lock()
		s.dead = true
		q := s.takeQ()
		s.mu.Unlock()
		if q != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = q.Logout(ctx)
			cancel()
		}
		_ = p.j.revoke(k) // Locally invalidates even when the test upstream is down.
	})
}
func (p *nativeCanary) close() {
	p.mu.Lock()
	p.closed = true
	rows := make(map[string]*nativeCanarySession, len(p.sessions))
	for k, s := range p.sessions {
		rows[k] = s
	}
	p.mu.Unlock()
	for k, s := range rows {
		p.drop(k, s)
	}
	p.q.http.CloseIdleConnections()
	p.j.client.CloseIdleConnections()
}
func (p *nativeCanary) csrf(k string) string { return p.hub.sign("native-canary-form/v1\x00" + k) }

func (p *nativeCanary) ServeHTTP(w http.ResponseWriter, raw *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; base-uri 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Cache-Control", "no-store")
	local, ok := raw.Context().Value(http.LocalAddrContextKey).(net.Addr)
	peer, err := netip.ParseAddrPort(raw.RemoteAddr)
	if !ok || local.String() != p.front.String() || raw.Host != p.front.String() || raw.TLS != nil || err != nil || !nativeCanaryLocal(peer) || forwardingMetadata(raw.Header) {
		http.Error(w, "非本地测试入口", 403)
		return
	}
	// Even benign-looking alternate encodings and query-only back doors do not route.
	if raw.URL.RawPath != "" || raw.URL.RawQuery != "" || raw.URL.ForceQuery || (raw.URL.Path != "/" && raw.URL.Path != "/login") {
		http.NotFound(w, raw)
		return
	}
	if raw.Method != "GET" && raw.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "请求方式不支持", 405)
		return
	}
	if raw.Method == "POST" && (len(raw.Header.Values("Origin")) != 1 || raw.Header.Get("Origin") != p.origin) || p.hub.originFailure(raw) != "" {
		http.Error(w, "来源不匹配", 403)
		return
	}
	r, ok := p.signedRequest(raw)
	if !ok {
		http.Error(w, "会话无效", 401)
		return
	}
	pw := &nativeCanaryWriter{ResponseWriter: w, name: p.cookie}
	if r.URL.Path == "/login" {
		p.hub.login(pw, r)
		return
	}
	r, release, ok := p.hub.bindProxySession(r)
	if !ok {
		if r.Method == "GET" {
			http.Redirect(w, r, "/login", 303)
		} else {
			http.Error(w, "请登录 HomeHub", 401)
		}
		return
	}
	defer release()
	k, s := p.state(r)
	if s == nil {
		http.Error(w, "会话已失效", 401)
		return
	}
	v := nativeCanaryView{CSRF: p.csrf(k), Tab: "home"}
	status := 200
	if r.Method == "POST" {
		ct, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || ct != "application/x-www-form-urlencoded" {
			http.Error(w, "表单格式无效", 415)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if r.ParseForm() != nil || !canaryFields(r.PostForm) {
			http.Error(w, "操作或字段无效", 400)
			return
		}
		if !hmac.Equal([]byte(r.PostForm.Get("csrf")), []byte(v.CSRF)) {
			http.Error(w, "表单已失效", 403)
			return
		}
		if r.PostForm.Get("op") == "hub.logout" {
			e := p.hub.revokeSession(r)
			p.hub.expireCookie(pw, r)
			p.drop(k, s)
			if e != nil {
				http.Error(pw, "注销未完整保存", 500)
				return
			}
			http.Redirect(pw, r, "/login", 303)
			return
		}
		s.mu.Lock()
		if s.dead || s.life.Err() != nil || r.Context().Err() != nil {
			s.mu.Unlock()
			http.Error(w, "会话已失效", 401)
			return
		}
		e = p.action(r.Context(), k, s, r.PostForm, &v)
		s.mu.Unlock()
		if e != nil {
			status, v.Note = canaryError(e)
		}
	}
	if s.life.Err() != nil || r.Context().Err() != nil {
		http.Error(w, "会话已失效", 401)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = p.tpl.Execute(w, v)
}
func canaryFields(f url.Values) bool {
	fields := "op csrf"
	switch f.Get("op") {
	case "q.open", "q.read", "q.logout", "j.open", "j.pair", "j.poll", "j.libraries", "j.logout", "hub.logout":
	case "q.login":
		fields += " user password"
	case "j.titles":
		fields += " library page"
	default:
		return false
	}
	keys := strings.Fields(fields)
	if len(f) != len(keys) {
		return false
	}
	for _, key := range keys {
		if len(f[key]) != 1 {
			return false
		}
	}
	return true
}
func (p *nativeCanary) action(ctx context.Context, k string, s *nativeCanarySession, f url.Values, v *nativeCanaryView) error {
	op := f.Get("op")
	v.Tab = op[:1]
	switch op {
	case "q.open", "j.open":
		return nil
	case "q.login":
		if s.q != nil {
			return jfBusy
		}
		q, e := p.q.Login(ctx, f.Get("user"), f.Get("password"))
		if e != nil {
			return e
		}
		s.rememberQ(q)
		v.Note = "已连接 qBittorrent"
		return nil
	case "q.read":
		if s.q == nil {
			return errQBitROAuth
		}
		data, e := s.q.Snapshot(ctx)
		if errors.Is(e, errQBitROAuth) || errors.Is(e, errQBitRODenied) {
			s.takeQ()
		}
		v.Snapshot = data
		return e
	case "q.logout":
		if s.q != nil {
			q := s.takeQ()
			if e := q.Logout(ctx); e != nil {
				return e
			}
		}
		v.Note = "已断开 qBittorrent"
		return nil
	case "j.pair", "j.poll":
		var out nativeJFPair
		var e error
		if op == "j.pair" {
			out, e = p.j.pair(ctx, k)
		} else {
			out, e = p.j.poll(ctx, k)
		}
		if e == nil {
			v.Pair = &out
		}
		return e
	case "j.libraries":
		out, e := p.j.libraries(ctx, k)
		if e == nil {
			v.Libraries = out
			v.Note = "媒体库"
		}
		return e
	case "j.titles":
		id := f.Get("library")
		page, e := strconv.Atoi(f.Get("page"))
		if e != nil || f.Get("page") != strconv.Itoa(page) {
			return jfInvalid
		}
		out, e := p.j.titles(ctx, k, id, page)
		if e == nil {
			v.Titles = &out
			v.Page = page
			v.Next = page + 1
			v.Prev = page - 1
			v.Library = id
		}
		return e
	case "j.logout":
		e := p.j.revoke(k)
		v.Note = "已断开 Jellyfin"
		return e
	}
	return jfInvalid
}
func canaryError(e error) (int, string) {
	switch {
	case errors.Is(e, errQBitROAuth), errors.Is(e, jfSession):
		return 409, "请先连接设备"
	case errors.Is(e, errQBitRODenied), errors.Is(e, jfDenied):
		return 403, "设备拒绝了此次访问"
	case errors.Is(e, jfUnknown):
		return 404, "请先选择当前账号可见的媒体库"
	case errors.Is(e, jfBusy):
		return 429, "当前已连接或操作进行中"
	case errors.Is(e, jfUnsupported):
		return 409, "这台设备未启用 Quick Connect"
	case errors.Is(e, jfInvalid):
		return 400, "操作参数无效"
	default:
		return 502, "设备响应异常，请稍后重试"
	}
}
