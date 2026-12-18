package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	jellyIsoWorkspace = "/.homehub/jellyfin"
	jellyIsoLogin     = jellyIsoWorkspace + "/login"
	jellyIsoGrant     = jellyIsoWorkspace + "/grant"
	jellyIsoReturn    = jellyIsoWorkspace + "/return"
	jellyIsoNative    = "/web/index.html"
	jellyIsoCookie    = "__Host-homehub_jellyfin_gate"
	jellyIsoLimit     = 128
)

type jellyIsoContextKey struct{}

type jellyIsoTicket struct {
	portalID     string
	portalExpiry time.Time
	expires      time.Time
}

type isolatedJellyfin struct {
	app                    *App
	config                 isolatedJellyfinConfig
	original               Service
	portalHost, deviceHost string
	portal                 http.Handler
	upstream               *httputil.ReverseProxy
	mu                     sync.Mutex
	grants, sessions       map[[32]byte]jellyIsoTicket
}

func jellyIsoFrom(r *http.Request) *isolatedJellyfin {
	g, _ := r.Context().Value(jellyIsoContextKey{}).(*isolatedJellyfin)
	return g
}

func (a *App) newIsolatedJellyfin(c isolatedJellyfinConfig) (*isolatedJellyfin, error) {
	invalid := errors.New("invalid_isolated_target")
	if !c.valid() || a.disableSharedProxy {
		return nil, invalid
	}
	a.mu.RLock()
	var s Service
	for _, service := range a.services {
		if service.ID == "jellyfin" {
			s = service
			break
		}
	}
	a.mu.RUnlock()
	old, err := url.Parse(s.URL)
	if err != nil || s.ID != "jellyfin" || !adaptiveDeviceMode(s.Mode) ||
		s.TLSPin != "" || s.TLSPinTarget != "" || s.IKuaiTLSTarget != "" ||
		old.User != nil || old.Opaque != "" ||
		!((old.Scheme == "http" && old.Port() == "8096") || (old.Scheme == "https" && old.Port() == "8920")) {
		return nil, invalid
	}
	target, _ := url.Parse(c.upstream)
	if old.Hostname() != target.Hostname() {
		return nil, invalid // cannot retarget the registered device
	}
	p, _ := url.Parse(c.portal)
	d, _ := url.Parse(c.device)
	g := &isolatedJellyfin{app: a, config: c, original: s, portalHost: p.Hostname(), deviceHost: d.Hostname(),
		grants: make(map[[32]byte]jellyIsoTicket), sessions: make(map[[32]byte]jellyIsoTicket)}
	g.portal = a.nativeHandler(nativeHTTPSConfig{Listen: c.listen, Origin: c.portal})
	s.URL = c.upstream // dedicated upstream TLS; the old registry remains unchanged
	transport := a.transportFor(s)
	if transport.Proxy != nil || (transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify) {
		return nil, invalid
	}
	g.upstream = g.reverseProxy(target, transport)
	return g, nil
}

func (g *isolatedJellyfin) targetCurrent() bool {
	g.app.mu.RLock()
	defer g.app.mu.RUnlock()
	for _, s := range g.app.services {
		if s.ID == g.original.ID {
			return s.URL == g.original.URL && s.Mode == g.original.Mode && s.TLSPin == g.original.TLSPin &&
				s.TLSPinTarget == g.original.TLSPinTarget && s.IKuaiTLSTarget == g.original.IKuaiTLSTarget
		}
	}
	return false
}

func jellyIsoResponse(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func (g *isolatedJellyfin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	jellyIsoResponse(w)
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || peer != g.config.client || forwardingMetadata(r.Header) {
		http.Error(w, "此设备入口仅限配置的局域网客户端。", http.StatusForbidden)
		return
	}
	if r.TLS == nil || !r.TLS.HandshakeComplete {
		http.Error(w, "需要 HTTPS", http.StatusMisdirectedRequest)
		return
	}
	sni := strings.ToLower(r.TLS.ServerName)
	host := normalizedOrigin("https://"+r.Host, false)
	switch {
	case sni == g.portalHost && host == g.config.portal:
		g.portal.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), jellyIsoContextKey{}, g)))
	case sni == g.deviceHost && host == g.config.device:
		g.serveDevice(w, r)
	default:
		http.Error(w, "HTTPS 入口不匹配。", http.StatusMisdirectedRequest)
	}
}

func (g *isolatedJellyfin) portalRoute(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/p/jellyfin" || strings.HasPrefix(r.URL.Path, "/p/jellyfin/") || r.URL.Path == deviceWorkspacePrefix+"jellyfin" {
		if r.Method == http.MethodGet {
			http.Redirect(w, r, jellyIsoWorkspace, http.StatusSeeOther)
		} else {
			http.Error(w, "该 HTTPS 入口中的 Jellyfin 只可在独立来源访问。", http.StatusForbidden)
		}
		return true
	}
	if r.URL.Path != jellyIsoWorkspace && !strings.HasPrefix(r.URL.Path, jellyIsoWorkspace+"/") {
		return false
	}
	w.Header().Set("X-Frame-Options", "DENY")
	if r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.NotFound(w, r)
		return true
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return true
	}
	if !g.targetCurrent() {
		http.Error(w, "Jellyfin 的配置已变更，独立入口已暂停。", http.StatusServiceUnavailable)
		return true
	}
	switch r.URL.Path {
	case jellyIsoWorkspace:
		g.page(w, "Jellyfin · HomeHub", g.config.device, "'none'",
			fmt.Sprintf(`<a href="/">HomeHub 总览</a><a href="%s">在当前标签页登录 Jellyfin</a>`, jellyIsoLogin),
			fmt.Sprintf(`<iframe title="Jellyfin" referrerpolicy="origin" src="%s"></iframe>`, html.EscapeString(g.config.device+jellyIsoNative)))
	case jellyIsoLogin:
		parentID, until, ok := g.app.jellyIsoPortalSession(r)
		if !ok {
			http.Error(w, "请重新登录 HomeHub。", http.StatusUnauthorized)
			return true
		}
		ticket, ok := g.newTicket(g.grants, jellyIsoTicket{parentID, until, time.Now().Add(45 * time.Second)})
		if !ok {
			http.Error(w, "暂时无法开启设备登录页，请稍后重试。", http.StatusServiceUnavailable)
			return true
		}
		g.page(w, "Jellyfin 登录", "'none'", g.config.device, fmt.Sprintf(`<a href="%s">返回</a>`, jellyIsoWorkspace),
			fmt.Sprintf(`<div class="launch"><p>继续后，在独立的 Jellyfin 登录页使用浏览器密码管理器。HomeHub 不保存设备密码。</p><form method="post" action="%s"><input name="grant" type="hidden" value="%s"><button type="submit">继续到 Jellyfin</button></form></div>`,
				html.EscapeString(g.config.device+jellyIsoGrant), ticket))
	default:
		http.NotFound(w, r)
	}
	return true
}

func (a *App) jellyIsoPortalSession(r *http.Request) (string, time.Time, bool) {
	// ServeHTTP validated the signed portal cookie for the exact native origin.
	c, err := r.Cookie(requestSessionCookie(r))
	if err != nil || c.Name != nativeSessionCookie {
		return "", time.Time{}, false
	}
	p := strings.Split(c.Value, ".")
	if len(p) != 3 {
		return "", time.Time{}, false
	}
	until, err := time.Parse(time.RFC3339, p[0])
	if err != nil {
		return "", time.Time{}, false
	}
	return p[1], until, a.jellyIsoSessionActive(p[1], until)
}

func (a *App) jellyIsoSessionActive(id string, expires time.Time) bool {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	t, ok := a.sessions[id]
	return ok && t.Equal(expires) && t.After(time.Now())
}

func (g *isolatedJellyfin) newTicket(list map[[32]byte]jellyIsoTicket, t jellyIsoTicket) (string, bool) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", false
	}
	if t.expires.After(t.portalExpiry) {
		t.expires = t.portalExpiry
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, existing := range list {
		if !existing.expires.After(now) {
			delete(list, k)
		}
	}
	if len(list) >= jellyIsoLimit || !t.expires.After(now) {
		return "", false
	}
	list[sha256.Sum256(key[:])] = t
	return base64.RawURLEncoding.EncodeToString(key[:]), true
}

func (g *isolatedJellyfin) ticket(list map[[32]byte]jellyIsoTicket, raw string, consume bool) (jellyIsoTicket, bool) {
	if len(raw) != 43 {
		return jellyIsoTicket{}, false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(b) != 32 {
		return jellyIsoTicket{}, false
	}
	k := sha256.Sum256(b)
	g.mu.Lock()
	t, ok := list[k]
	if consume || ok && !t.expires.After(time.Now()) {
		delete(list, k)
	}
	g.mu.Unlock()
	return t, ok && t.expires.After(time.Now()) && g.app.jellyIsoSessionActive(t.portalID, t.portalExpiry)
}

func (g *isolatedJellyfin) page(w http.ResponseWriter, title, frameSrc, formAction, nav, content string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-src "+frameSrc+"; form-action "+formAction+"; frame-ancestors 'none'; style-src 'unsafe-inline'; base-uri 'none'; object-src 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>body{margin:0;height:100vh;height:100dvh;display:grid;grid-template-rows:auto minmax(0,1fr);font:15px system-ui,sans-serif}nav{padding:.8rem;display:flex;gap:1rem;background:#15243a}nav a{color:#fff}iframe{box-sizing:border-box;width:100%%;height:100%%;border:0}div.launch{padding:1.5rem}button{font:inherit;padding:.5rem .8rem}</style><body><nav>%s</nav>%s</body></html>`,
		html.EscapeString(title), nav, content)
}
