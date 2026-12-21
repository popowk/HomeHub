package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Only a separately installed ddns-go in the same network namespace.
// The provider editor and scheduler remain independent.
const ddnsOrigin = "http://127.0.0.1:9876"

func (a *App) ddnsEnabled(r *http.Request) bool {
	if (os.Getenv("HOMEHUB_DDNS_GO") != "1" && !managedDDNS()) || workspaceFrom(r) != nil {
		return false
	}
	// Match the portal's validated HTTPS ingress. ServeHTTP checks the session
	// and ddnsRoute separately enforces the admin frame and form origins.
	origin, reason := a.publicOrigin(r)
	if reason != "" {
		return false
	}
	if origin != "" || (r.TLS != nil && !forwardingMetadata(r.Header) && normalizedOrigin("https://"+r.Host, false) == a.expectedOrigin(r)) {
		return true
	}
	return a.localDeviceEntry(r) && a.allowLANHTTPAdapt(r)
}

func (a *App) ddnsRoute(r *http.Request) string {
	if r.URL.RawPath != "" || r.URL.RawQuery != "" || r.Header.Get("Upgrade") != "" || isProxyWorker(r) || !a.sameOrigin(r) {
		return ""
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/ddns")
	if !ok {
		return ""
	}
	if managedDDNS() && (path == "/login" || path == "/loginFunc" || path == "/logout") {
		return ""
	}
	ref, e := url.Parse(r.Referer())
	panel := e == nil && ref.RawQuery == "" && normalizedOrigin(r.Referer(), true) == a.expectedOrigin(r) && (ref.Path == "/ddns/" || ref.Path == "/ddns/login")
	switch r.Method {
	case "GET":
		switch path {
		case "/", "/login":
			// Only the local administration shell or a panel navigation can open this frame.
			if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "iframe" {
				return ""
			}
			if !panel && (e != nil || normalizedOrigin(r.Referer(), true) != a.expectedOrigin(r) ||
				!(ref.Path == "/hub" && ref.RawQuery == "" || ref.Path == "/" && ref.RawQuery == "device="+ref.Query().Get("device") && idRE.MatchString(ref.Query().Get("device")))) {
				return ""
			}
			if !strings.Contains(r.Header.Get("Accept"), "text/html") {
				return ""
			}
			return path
		case "/logs", "/clearLog", "/logout":
			if panel && ref.Path == "/ddns/" {
				return path
			}
		case "/favicon.ico":
			return path
		default:
			if strings.HasPrefix(path, "/static/") && validAdaptivePath(path) && landingPathRE.MatchString(path) {
				return path
			}
		}
	case "POST":
		if !panel || normalizedOrigin(r.Header.Get("Origin"), false) != a.expectedOrigin(r) {
			return ""
		}
		switch path {
		case "/loginFunc":
			if ref.Path == "/ddns/login" {
				return path
			}
		case "/save", "/webhookTest", "/setLang":
			if ref.Path == "/ddns/" {
				return path
			}
		}
	}
	return ""
}

func (a *App) ddnsPanel(w http.ResponseWriter, r *http.Request) {
	if !a.ddnsEnabled(r) {
		http.NotFound(w, r)
		return
	}
	path := a.ddnsRoute(r)
	if path == "" {
		http.Error(w, "请从 HomeHub 设置打开动态域名面板。", 403)
		return
	}
	r, release, ok := a.bindProxySession(r)
	if !ok {
		http.Error(w, "请重新登录 HomeHub。", 401)
		return
	}
	defer release()
	a.serveDDNS(w, r, path, a.upstreamTransport())
}

func (a *App) serveDDNS(w http.ResponseWriter, r *http.Request, path string, transport http.RoundTripper) {
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	var body io.Reader
	if r.Method == "POST" {
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if e != nil {
			http.Error(w, "无法读取配置或配置过大", 413)
			return
		}
		if managedDDNS() && path == "/save" {
			data, e = managedSave(data)
			if e != nil {
				http.Error(w, "配置无效", 400)
				return
			}
		}
		body = bytes.NewReader(data)
	}
	out, err := http.NewRequestWithContext(ctx, r.Method, ddnsOrigin+path, body)
	if err != nil {
		http.Error(w, "请求无效", 400)
		return
	}
	// No incoming bearer tokens, LAN relay headers, device or portal cookies.
	out.Header.Set("Referer", ddnsOrigin+"/")
	out.Header.Set("Accept-Language", r.Header.Get("Accept-Language"))
	if body != nil {
		out.Header.Set("Content-Type", "application/json")
	}
	var name string
	var resp *http.Response
	if managedDDNS() {
		resp, err = a.managedRequest(out, transport)
	} else {
		hub, _ := r.Cookie(requestSessionCookie(r))
		name = "hh_ddns_" + a.sign("ddns-session:" + hub.Value)[:20]
		if c, e := r.Cookie(name); e == nil {
			out.AddCookie(&http.Cookie{Name: "token", Value: c.Value})
		}
		resp, err = transport.RoundTrip(out)
	}
	if err != nil {
		if errors.Is(err, errDDNSLogin) {
			http.Error(w, "DDNS 托管登录失败，请检查本机服务、初始化时限和配套的凭据备份。", 503)
			return
		}
		http.Error(w, "ddns-go 未就绪，请检查本机服务。", 502)
		return
	}
	defer resp.Body.Close()
	h := w.Header()
	h.Set("Referrer-Policy", "same-origin")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'")
	for _, c := range resp.Cookies() {
		if name != "" && c.Name == "token" && (path == "/loginFunc" || path == "/logout") {
			http.SetCookie(w, &http.Cookie{Name: name, Value: c.Value, Path: "/ddns/", HttpOnly: true, Secure: a.requestUsesSecureCookies(r) || r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: min(0, c.MaxAge)})
		}
	}
	if resp.StatusCode/100 == 3 {
		if managedDDNS() {
			http.Error(w, "面板重定向无效", 502)
			return
		}
		switch resp.Header.Get("Location") {
		case "/login", "./login":
			http.Redirect(w, r, "/ddns/login", http.StatusSeeOther)
		case "/", "./":
			http.Redirect(w, r, "/ddns/", http.StatusSeeOther)
		default:
			http.Error(w, "面板重定向无效", 502)
		}
		return
	}
	h.Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}
