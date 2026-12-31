package main

// Trusted single-root portal, shared by the opt-in lane and synthetic tests.
// Nothing here registers a route on the main HomeHub listener.
import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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
	"sync/atomic"
	"time"
)

//go:embed native_portal.html
var nativePortalHTML string

type nativePortal struct {
	workers        map[string]*isolatedWorker
	hub            *App
	front          netip.AddrPort
	origin, cookie string
	q              *qbitRODevice
	j              *nativeJellyfin
	tpl            *template.Template
	mu             sync.Mutex
	closed         atomic.Bool
	closeOnce      sync.Once
	sessionsDone   sync.WaitGroup
	demo           bool
	sessions       map[string]*nativePortalSession
}
type nativePortalSession struct {
	mu     sync.Mutex
	stop   func() bool
	done   sync.Once
	dead   bool
	bound  map[string]bool
	reader *isolatedReadSession
	life   context.Context
	q      *qbitROSession
	qt     *time.Timer
}
type nativePortalView struct {
	State                            string
	Overview                         *nativeOverview
	Folders                          *nativeDSMPage
	CSRF, Tab, Note, Library, Device string
	Nonce                            string `json:"-"`
	HasQ, HasJ, Demo                 bool
	QPlain, JPlain                   bool
	Snapshot                         *qbitROSnapshot
	Pair                             *nativeJFPair
	Libraries                        []nativeJFLibrary
	Titles                           *nativeJFPage
	Page, Next, Prev                 int
}

func nativePortalLocal(a netip.AddrPort) bool {
	return a.IsValid() && a.Port() != 0 && a.Addr().Zone() == "" && a.Addr().Unmap().IsLoopback()
}

func newNativePortal(a *App, front netip.AddrPort, q *qbitRODevice, j *nativeJellyfin, demo bool) (*nativePortal, error) {
	if a == nil || a.file != "" || a.durableSessions || len(a.key) < 32 || !(nativePortalLocal(front) || !demo && front.Addr().IsPrivate() && front.Port() != 0 && front.Addr().Zone() == "") || front.Addr().Is4In6() || q == nil && j == nil || a.secure {
		return nil, errors.New("invalid native portal configuration")
	}
	prefix := "homehub_lane_"
	if demo {
		prefix = "homehub_canary_"
	}
	if a.origin != "http://"+front.String() {
		return nil, errors.New("invalid native portal origin")
	}
	tpl, e := template.New("portal").Parse(nativePortalHTML)
	if e != nil {
		return nil, e
	}
	name := sha256.Sum256([]byte("native-portal-cookie/v1\x00" + a.origin))
	return &nativePortal{hub: a, front: front, origin: a.origin, cookie: prefix + hex.EncodeToString(name[:9]), q: q, j: j, tpl: tpl, demo: demo, sessions: make(map[string]*nativePortalSession)}, nil
}

// Only accept the portal cookie for this origin. Never accept the
// ordinary HomeHub cookie (or duplicate cookies) from the request.
func (p *nativePortal) signedRequest(r *http.Request) (*http.Request, bool) {
	cs := r.CookiesNamed(p.cookie)
	if len(cs) > 1 {
		return nil, false
	}
	c := r.Clone(r.Context())
	c.Header.Del("Cookie")
	if len(cs) == 1 {
		c.AddCookie(&http.Cookie{Name: requestSessionCookie(c), Value: cs[0].Value})
	}
	return c, true
}

type nativePortalWriter struct {
	http.ResponseWriter
	internal, public string
	wrote            bool
}

func (w *nativePortalWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	cookies := (&http.Response{Header: w.Header()}).Cookies()
	w.Header().Del("Set-Cookie")
	for _, c := range cookies {
		if c.Name == w.internal {
			c.Name = w.public
			http.SetCookie(w.ResponseWriter, c)
		}
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *nativePortalWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}

func (p *nativePortal) state(r *http.Request) (string, *nativePortalSession) {
	c, e := r.Cookie(requestSessionCookie(r))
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
	if p.closed.Load() || stream.ctx.Err() != nil {
		return "", nil
	}
	if s := p.sessions[k]; s != nil {
		return k, s
	}
	if len(p.sessions) >= maxSessions {
		return "", nil
	}
	s := &nativePortalSession{life: stream.ctx}
	p.sessions[k] = s
	p.sessionsDone.Add(1)
	s.stop = context.AfterFunc(stream.ctx, func() { p.drop(k, s) })
	return k, s
}

// The owner lock protects both the session pointer and its expiry callback.
func (s *nativePortalSession) takeQ() *qbitROSession {
	q := s.q
	s.q = nil
	if s.qt != nil {
		s.qt.Stop()
		s.qt = nil
	}
	return q
}
func (s *nativePortalSession) rememberQ(q *qbitROSession) {
	s.q = q
	s.qt = time.AfterFunc(time.Until(q.until), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.q != q {
			return
		}
		s.takeQ()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = q.Logout(ctx)
	})
}

func (p *nativePortal) drop(k string, s *nativePortalSession) {
	s.done.Do(func() {
		defer p.sessionsDone.Done()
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
		if p.workers != nil {
			for _, worker := range p.workers {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_, _ = worker.call(ctx, isolatedCall{Op: "drop", Owner: worker.scope(k)})
				cancel()
			}
		}
		if q != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = q.Logout(ctx)
			cancel()
		}
		if p.j != nil {
			_ = p.j.revoke(k)
		} // Locally invalidates even when the upstream is down.
	})
}
func (p *nativePortal) close() { p.finish(true) }
func (p *nativePortal) finish(revokeHub bool) {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed.Store(true)
		sessions := make(map[string]*nativePortalSession, len(p.sessions))
		for k, s := range p.sessions {
			sessions[k] = s
		}
		p.mu.Unlock()
		if revokeHub {
			_ = p.hub.revokeAllSessions()
		}
		for k, s := range sessions {
			p.drop(k, s)
		}
		p.sessionsDone.Wait()
		for _, worker := range p.workers {
			worker.close()
		}
		if p.q != nil {
			p.q.http.CloseIdleConnections()
		}
		if p.j != nil {
			p.j.closeRetired()
		}
	})
}
func (p *nativePortal) csrf(k string) string { return p.hub.sign("native-portal-form/v1\x00" + k) }

func (p *nativePortal) acceptPeer(peer netip.AddrPort) bool {
	return nativePortalLocal(peer) || (!p.demo && p.front.Addr().IsPrivate() && peer.Addr().Unmap().IsPrivate() && peer.Addr().Zone() == "" && peer.Port() != 0)
}

func (p *nativePortal) ServeHTTP(w http.ResponseWriter, raw *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; base-uri 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Cache-Control", "no-store")
	local, ok := raw.Context().Value(http.LocalAddrContextKey).(net.Addr)
	peer, err := netip.ParseAddrPort(raw.RemoteAddr)
	if !ok || local.String() != p.front.String() || err != nil || !p.acceptPeer(peer) || forwardingMetadata(raw.Header) || (p.workers == nil && (raw.Host != p.front.String() || raw.TLS != nil)) || (p.workers != nil && nativeRequestOrigin(raw) != p.origin) {
		if p.workers != nil {
			http.Error(w, "仅允许直连已配置的 HTTPS 入口", 403)
		} else {
			http.Error(w, "仅允许直连已配置的 HTTP 入口", 403)
		}
		return
	}
	if p.closed.Load() {
		http.Error(w, "入口已停止", 503)
		return
	}
	// Do not route encoded paths, query variants, or absolute-form requests.
	if raw.URL.IsAbs() || raw.URL.Opaque != "" || raw.URL.RawPath != "" || raw.URL.RawQuery != "" || raw.URL.ForceQuery || (raw.URL.Path != "/" && raw.URL.Path != "/login") {
		http.NotFound(w, raw)
		return
	}
	if raw.Method != "GET" && raw.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "请求方式不支持", 405)
		return
	}
	if len(raw.Header.Values("Origin")) > 1 || raw.Method == "POST" && (len(raw.Header.Values("Origin")) != 1 || raw.Header.Get("Origin") != p.origin) || p.hub.originFailure(raw) != "" {
		http.Error(w, "来源不匹配", 403)
		return
	}
	r, ok := p.signedRequest(raw)
	if !ok {
		http.Error(w, "会话无效", 401)
		return
	}
	pw := &nativePortalWriter{ResponseWriter: w, internal: requestSessionCookie(r), public: p.cookie}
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
	v := nativePortalView{CSRF: p.csrf(k), Tab: "home", HasQ: p.q != nil, HasJ: p.j != nil, Demo: p.demo}
	v.QPlain = !p.demo && p.q != nil && strings.HasPrefix(p.q.origin, "http://")
	v.JPlain = !p.demo && p.j != nil && strings.HasPrefix(p.j.origin, "http://")
	if p.workers != nil {
		v.HasQ = p.workers["q"] != nil
		v.HasJ = p.workers["j"] != nil
		v.QPlain = v.HasQ && p.workers["q"].plain
		v.JPlain = v.HasJ && p.workers["j"].plain
		var random [24]byte
		if _, err := rand.Read(random[:]); err != nil {
			http.Error(w, "页面暂不可用", 503)
			return
		}
		v.Nonce = base64.RawStdEncoding.EncodeToString(random[:])
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+v.Nonce+"'; form-action 'self'; connect-src 'self'; base-uri 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	}
	status := 200
	if r.Method == "POST" {
		if !parsePortalForm(w, r, nil) {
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
		e := p.action(r.Context(), k, s, r.PostForm, &v)
		s.mu.Unlock()
		if e != nil {
			status, v.Note = nativePortalError(e)
		}
	}
	if s.life.Err() != nil || r.Context().Err() != nil {
		http.Error(w, "会话已失效", 401)
		return
	}
	if p.workers != nil && r.Method == "POST" && r.Header.Get("Accept") == "application/json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = p.tpl.Execute(w, v)
}
func nativePortalFields(f url.Values) bool {
	fields := "op csrf"
	switch f.Get("op") {
	case "q.open", "q.read", "q.logout", "j.open", "j.pair", "j.poll", "j.libraries", "j.logout", "hub.logout", "openwrt.open", "openwrt.logout", "pbh.open", "pbh.logout", "dsm.open", "dsm.logout":
	case "q.login", "openwrt.login":
		fields += " user password"
	case "pbh.login":
		fields += " token"
	case "dsm.login":
		fields += " user password otp"
	case "dsm.folders":
		fields += " folder offset"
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
func (p *nativePortal) action(ctx context.Context, k string, s *nativePortalSession, f url.Values, v *nativePortalView) error {
	op := f.Get("op")
	if p.workers != nil {
		return p.isolatedAction(ctx, k, s, f, v)
	}
	if (op[0] == 'q' && p.q == nil) || (op[0] == 'j' && p.j == nil) {
		return errNativePortalUnavailable
	}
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

var errNativePortalUnavailable = errors.New("device not configured")

func nativePortalError(e error) (int, string) {
	var fault *isolatedFault
	if errors.As(e, &fault) {
		return fault.status, fault.note
	}
	switch {
	case errors.Is(e, errNativePortalUnavailable):
		return 404, "设备未配置"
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

func parsePortalForm(w http.ResponseWriter, r *http.Request, device *string) bool {
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/x-www-form-urlencoded" {
		http.Error(w, "表单格式无效", 415)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	err = r.ParseForm()
	message := "操作或字段无效"
	if device != nil {
		message = "操作字段无效"
		if len(r.PostForm["device"]) != 1 {
			http.Error(w, message, 400)
			return false
		}
		*device = r.PostForm.Get("device")
		r.PostForm.Del("device")
	}
	if err != nil || !nativePortalFields(r.PostForm) {
		http.Error(w, message, 400)
		return false
	}
	return true
}
