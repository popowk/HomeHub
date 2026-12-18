package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"time"
)

func (g *isolatedJellyfin) serveDevice(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawPath != "" || !cleanAppPath(r.URL.Path) {
		http.Error(w, "设备路径不匹配。", http.StatusBadRequest)
		return
	}
	management := r.URL.Path == jellyIsoWorkspace || strings.HasPrefix(strings.ToLower(r.URL.Path), "/.homehub/")
	if management && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == jellyIsoGrant {
		g.redeem(w, r)
		return
	}
	if !g.validDeviceSource(r) {
		http.Error(w, "设备请求来源不匹配。", http.StatusForbidden)
		return
	}
	if r.URL.Path == jellyIsoReturn && r.Method == http.MethodGet {
		http.Redirect(w, r, g.config.portal+jellyIsoWorkspace, http.StatusSeeOther)
		return
	}
	if !g.targetCurrent() {
		http.Error(w, "Jellyfin 的配置已变更，独立入口已暂停。", http.StatusServiceUnavailable)
		return
	}
	c, err := r.Cookie(jellyIsoCookie)
	if err != nil {
		g.deviceNeedsSession(w)
		return
	}
	t, ok := g.ticket(g.sessions, c.Value, false)
	if !ok {
		g.deviceNeedsSession(w)
		return
	}
	if r.URL.Path == jellyIsoLogin {
		if r.Method != http.MethodGet {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		g.page(w, "Jellyfin 独立登录", "'self'", "'none'",
			fmt.Sprintf(`<a href="%s">返回 HomeHub</a><a href="%s">直接打开 Jellyfin</a>`, jellyIsoReturn, jellyIsoNative),
			fmt.Sprintf(`<iframe title="Jellyfin 登录" referrerpolicy="same-origin" src="%s"></iframe>`, jellyIsoNative))
		return
	}
	if management {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodConnect || r.Method == http.MethodTrace {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	// Logout and expiry cancel existing streams without giving this host any
	// portal cookie; the opaque child gate refers only to a server-side ID.
	r, release, ok := g.app.bindProxySessionID(r, t.portalID, t.portalExpiry)
	if !ok {
		g.deviceNeedsSession(w)
		return
	}
	defer release()
	ctx, cancel := context.WithDeadline(context.WithValue(r.Context(), nativeTLSContextKey{}, g.config.device), t.expires)
	defer cancel()
	w.Header().Set("Referrer-Policy", "same-origin")
	g.upstream.ServeHTTP(w, r.WithContext(ctx))
}

func (g *isolatedJellyfin) deviceNeedsSession(w http.ResponseWriter) {
	jellyIsoResponse(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// This is a gateway-owned message, not a changed upstream frame policy.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors "+g.config.portal+" "+g.config.device+"; base-uri 'none'")
	w.WriteHeader(http.StatusUnauthorized)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>请登录 Jellyfin</title><p>请先从 HomeHub 开启设备登录。</p><a target="_top" href="%s">在当前标签页登录 Jellyfin</a>`, html.EscapeString(g.config.portal+jellyIsoLogin))
}

func (g *isolatedJellyfin) validDeviceSource(r *http.Request) bool {
	o, refs, sites := r.Header.Values("Origin"), r.Header.Values("Referer"), r.Header.Values("Sec-Fetch-Site")
	if len(o) > 1 || len(refs) > 1 || len(sites) > 1 || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	if len(o) == 1 && normalizedOrigin(o[0], false) != g.config.device {
		return false
	}
	if r.Header.Get("Upgrade") != "" {
		return len(o) == 1 // only the previously checked exact device origin
	}
	safe := r.Method == http.MethodGet || r.Method == http.MethodHead
	if !safe {
		return len(o) == 1 // keep every mutation same-origin, including login
	}
	if r.Header.Get("Sec-Fetch-Site") == "same-site" {
		// The exact HTTPS portal can navigate this frame, but sibling hosts
		// cannot use their site relationship to read or operate this service.
		return len(refs) == 1 && normalizedOrigin(refs[0], true) == g.config.portal &&
			r.Header.Get("Sec-Fetch-Mode") == "navigate" &&
			(r.Header.Get("Sec-Fetch-Dest") == "iframe" || r.Header.Get("Sec-Fetch-Dest") == "document")
	}
	return len(refs) == 0 || normalizedOrigin(refs[0], true) == g.config.device
}

func (g *isolatedJellyfin) redeem(w http.ResponseWriter, r *http.Request) {
	o := r.Header.Values("Origin")
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Method != http.MethodPost || len(o) != 1 || normalizedOrigin(o[0], false) != g.config.portal ||
		r.Header.Get("Sec-Fetch-Site") != "same-site" || r.Header.Get("Sec-Fetch-Mode") != "navigate" ||
		r.Header.Get("Sec-Fetch-Dest") != "document" || r.Header.Get("Sec-Fetch-User") != "?1" ||
		err != nil || mt != "application/x-www-form-urlencoded" ||
		r.Header.Get("Content-Encoding") != "" || r.ContentLength <= 0 || r.ContentLength > 128 ||
		!g.targetCurrent() {
		http.Error(w, "设备登录交接无效。", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128)
	if r.ParseForm() != nil || len(r.PostForm) != 1 || len(r.PostForm["grant"]) != 1 {
		http.Error(w, "设备登录交接无效。", http.StatusBadRequest)
		return
	}
	t, ok := g.ticket(g.grants, r.PostForm.Get("grant"), true)
	if !ok {
		http.Error(w, "设备登录交接已使用或超时。请返回 HomeHub。", http.StatusUnauthorized)
		return
	}
	t.expires = time.Now().Add(4 * time.Hour)
	if t.expires.After(t.portalExpiry) {
		t.expires = t.portalExpiry
	}
	session, ok := g.newTicket(g.sessions, t)
	if !ok {
		http.Error(w, "设备登录暂时不可用。", http.StatusServiceUnavailable)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: jellyIsoCookie, Value: session, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Expires: t.expires})
	// Full origin only, no grant in any URL. The 303 remains in this tab.
	w.Header().Set("Referrer-Policy", "origin")
	http.Redirect(w, r, g.config.device+jellyIsoLogin, http.StatusSeeOther)
}

const jellyIsoVendorCookiePrefix = "__Host-homehub_jf_native_"

func jellyIsoReservedCookie(n string) bool {
	return reservedHubCookie(n) || n == jellyIsoCookie || n == pbhProofCookie ||
		strings.HasPrefix(n, "hhp_") || strings.HasPrefix(n, nativeDeviceCookiePrefix) ||
		strings.HasPrefix(n, jellyIsoVendorCookiePrefix)
}

// Only an exact device origin can set a Secure __Host- cookie: a sibling
// cannot replace the vendor's session with a Domain-scoped lookalike. Keep
// the original vendor path in the bound name and restore scope server-side.
func jellyIsoEncodeCookie(c *http.Cookie, requestPath string) bool {
	if !c.HttpOnly || len(c.Name) > 128 || jellyIsoReservedCookie(c.Name) {
		return false // JS-readable vendor cookies are outside this pilot
	}
	scope := c.Path
	if !strings.HasPrefix(scope, "/") {
		scope = "/"
		if cut := strings.LastIndexByte(requestPath, '/'); cut > 0 {
			scope = requestPath[:cut]
		}
	}
	if len(scope) > 192 || !cleanAppPath(scope) {
		return false
	}
	c.Name = jellyIsoVendorCookiePrefix + base64.RawURLEncoding.EncodeToString([]byte(scope+"\x00"+c.Name))
	c.Domain, c.Path, c.Secure, c.SameSite = "", "/", true, http.SameSiteStrictMode
	return c.Valid() == nil
}

func jellyIsoNativeCookie(c *http.Cookie, requestPath string) (scope string, ok bool) {
	wire, ok := strings.CutPrefix(c.Name, jellyIsoVendorCookiePrefix)
	if !ok || len(wire) > 430 {
		return "", false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(wire)
	if err != nil {
		return "", false
	}
	scope, name, ok := strings.Cut(string(b), "\x00")
	if !ok || len(scope) > 192 || len(name) > 128 || !strings.HasPrefix(scope, "/") ||
		!cleanAppPath(scope) || jellyIsoReservedCookie(name) {
		return "", false
	}
	if requestPath != scope && !strings.HasPrefix(requestPath, strings.TrimSuffix(scope, "/")+"/") {
		return "", false
	}
	c.Name = name
	return scope, c.Valid() == nil
}

func (g *isolatedJellyfin) reverseProxy(target *url.URL, transport *http.Transport) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport: transport, FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.Header.Del("Cookie")
			type scopedCookie struct {
				scope  string
				cookie *http.Cookie
			}
			var scoped []scopedCookie
			for _, c := range p.In.Cookies() {
				if scope, ok := jellyIsoNativeCookie(c, p.In.URL.Path); ok {
					scoped = append(scoped, scopedCookie{scope, c})
				}
			}
			sort.SliceStable(scoped, func(i, j int) bool { return len(scoped[i].scope) > len(scoped[j].scope) })
			for _, c := range scoped {
				p.Out.AddCookie(c.cookie)
			}
			// Retain only the recognized Jellyfin API authorization format,
			// not portal, proxy, browser or foreign credentials.
			h := p.Out.Header.Values("Authorization")
			if len(h) != 1 || len(h[0]) > 4096 || !jellyAPI(strings.TrimPrefix(p.In.URL.Path, "/")) || !jellyAuthorization(h[0]) {
				p.Out.Header.Del("Authorization")
			}
			g.app.adaptUpstreamHeaders(p.Out.Header, target, "", adaptiveMode, p.In)
			p.Out.Header.Del("X-HomeHub-LAN-Relay")
		},
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); loc != "" {
				u, err := url.Parse(loc)
				if err != nil || u.User != nil || u.Opaque != "" {
					return errors.New("invalid native redirect")
				}
				next := resp.Request.URL.ResolveReference(u)
				if normalizedOrigin(next.Scheme+"://"+next.Host, false) != g.config.upstream || !cleanAppPath(next.Path) {
					return errors.New("native redirect left registered target")
				}
				to := next.RequestURI()
				if next.Fragment != "" {
					to += "#" + next.EscapedFragment()
				}
				resp.Header.Set("Location", to)
			}
			cs := resp.Cookies()
			resp.Header.Del("Set-Cookie")
			for _, c := range cs {
				if jellyIsoEncodeCookie(c, resp.Request.URL.Path) {
					resp.Header.Add("Set-Cookie", c.String())
				}
			}
			// Same-origin device requests do not need an upstream CORS
			// exception, and other hosts must never read this session.
			for k := range resp.Header {
				if strings.HasPrefix(strings.ToLower(k), "access-control-") {
					resp.Header.Del(k)
				}
			}
			resp.Header.Del("Service-Worker-Allowed")
			resp.Header.Del("Clear-Site-Data")
			resp.Header.Del("WWW-Authenticate")
			// CSP frame-ancestors takes precedence over X-Frame-Options.
			// If a native XFO is present, adding an allowance for the portal
			// could weaken it. Otherwise append a separate CSP and let the
			// browser enforce the intersection with every native policy.
			if resp.StatusCode != http.StatusSwitchingProtocols && len(resp.Header.Values("X-Frame-Options")) == 0 {
				resp.Header.Add("Content-Security-Policy", "frame-ancestors 'self' "+g.config.portal)
			}
			if noTransform(resp.Header) {
				resp.Header.Set("Cache-Control", "no-store, no-transform")
			} else {
				resp.Header.Set("Cache-Control", "no-store")
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "无法连接已登记的 Jellyfin HTTPS 上游。未降级到 HTTP。", http.StatusBadGateway)
		},
	}
}
