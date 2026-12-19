package main

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

const maxDeviceTopNav = 8

var errTopNavLimit = errors.New("最多为 8 台设备开启顶部导航（含默认开启的设备）")

const deviceTopNavEnv = "HOMEHUB_DEVICE_TOP_NAV"
const deviceTopNavCSSPath = "/.homehub/device-top-nav.css"
const deviceTopNavJSPath = "/.homehub/device-top-nav.js"
const deviceWorkspacePrefix = "/.homehub/device-view/"

// A private HTTP document may have no Fetch Metadata at all. Only activate
// the inert template in an actual top-level window; never weaken device CSP.
const deviceTopNavJS = `(() => {
  const script = document.currentScript;
  const template = script && script.previousElementSibling;
  if (!(template instanceof HTMLTemplateElement) || !template.hasAttribute('data-homehub-top-nav')) return;
  if (window.top === window.self) template.replaceWith(template.content);
  else template.remove();
  script.remove();
})();`

const deviceTopNavCSS = `#homehub-device-top-nav{position:sticky;top:0;z-index:2147483000;isolation:isolate;display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;padding:.55rem .75rem;background:#182334;color:#fff;font:14px system-ui,sans-serif}
#homehub-device-top-nav a{display:inline-block;padding:.3rem .55rem;color:#fff;text-decoration:underline}
#homehub-device-top-nav a[aria-current=page]{background:#31517d;border-radius:.35rem;font-weight:bold}
#homehub-device-top-nav a:focus-visible{outline:2px solid #fff;outline-offset:2px}
body.hh-device-workspace{margin:0;height:100vh;height:100dvh;display:grid;grid-template-rows:auto minmax(0,1fr);overflow:hidden}
.hh-device-workspace #homehub-device-top-nav{position:static;z-index:auto;min-width:0;flex-wrap:nowrap;overflow-x:auto;white-space:nowrap}
.hh-device-workspace iframe{display:block;box-sizing:border-box;width:100%;height:100%;min-width:0;min-height:0;border:0}`

type deviceTopNav struct {
	markup  string
	added   bool
	guarded bool
}

func parseDeviceTopNav(raw string) (map[string]bool, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, true
	}
	ids := strings.Split(raw, ",")
	if len(ids) > maxDeviceTopNav {
		return nil, false
	}
	enabled := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if !idRE.MatchString(id) || enabled[id] {
			return nil, false
		}
		enabled[id] = true
	}
	return enabled, true
}

// Device choices are part of the atomic service configuration. A missing
// choice keeps earlier deployments' read-only environment defaults.
func (a *App) wantsTopNav(s Service) bool {
	return (s.Mode == adaptiveMode || s.Mode == "auto") && (s.TopNav == "on" || (s.TopNav == "" && a.deviceTopNav[s.ID]))
}

func (a *App) withinTopNavLimit(services []Service) bool {
	count := 0
	for _, s := range services {
		if a.wantsTopNav(s) {
			count++
		}
	}
	return count <= maxDeviceTopNav
}

// Absolute links cannot be redirected by a device document's <base> tag.
// Use only a deliberately configured origin, never a request-supplied Host.
func (a *App) deviceTopNavOrigin(r *http.Request) string {
	if origin, reason := a.publicOrigin(r); reason != "" {
		return ""
	} else if origin != "" {
		return origin
	}
	if a.origin != "" {
		return normalizedOrigin(a.origin, false)
	}
	return a.trustedLANHTTPOrigin(r)
}

// Caller holds a.mu for the same snapshot returned by /api/config.
func (a *App) deviceTopNavSettingsLocked(r *http.Request) map[string]any {
	defaults := make([]string, 0)
	workspaces := make([]string, 0)
	topLevel := make([]string, 0)
	for _, s := range a.services {
		if a.wantsTopNav(s) && a.workspaceProfile(s) {
			workspaces = append(workspaces, s.ID)
			if a.workspaceNeedsTopLevel(s) {
				topLevel = append(topLevel, s.ID)
			}
		}
		if a.deviceTopNav[s.ID] {
			defaults = append(defaults, s.ID)
		}
	}
	originReady := a.deviceTopNavOrigin(r) != ""
	status := a.adaptiveProxyStatus(r)
	return map[string]any{
		"defaults": defaults, "workspaces": workspaces, "top_level_workspaces": topLevel, "origin_ready": originReady,
		"over_limit":       !a.withinTopNavLimit(a.services),
		"inline_workspace": a.inlineWorkspace && originReady && (status == "ready" || status == "lan_http_ready"),
	}
}

func (a *App) deviceTopNavStyleAvailable(r *http.Request) bool {
	if status := a.adaptiveProxyStatus(r); status != "ready" && status != "lan_http_ready" {
		return false
	}
	if a.deviceTopNavOrigin(r) == "" {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.withinTopNavLimit(a.services) {
		return false
	}
	for _, s := range a.services {
		if a.wantsTopNav(s) {
			return true
		}
	}
	return false
}

// Called only after login and proxy authorization. These browser hints are
// for rendering, not access control. Never reinterpret explicit Fetch Metadata.
func (a *App) lanDocumentCandidate(r *http.Request, origin string) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		return false
	}
	for _, key := range []string{"Sec-Fetch-Dest", "Sec-Fetch-Mode", "Sec-Fetch-Site", "Sec-Fetch-User", "X-Requested-With", "Sec-Purpose", "Purpose"} {
		if len(r.Header.Values(key)) != 0 {
			return false
		}
	}
	first, _, _ := strings.Cut(r.Header.Get("Accept"), ",")
	if !strings.EqualFold(strings.TrimSpace(first), "text/html") || r.Header.Get("Upgrade-Insecure-Requests") != "1" {
		return false
	}
	if ref := r.Referer(); ref != "" && normalizedOrigin(ref, true) != origin {
		return false
	}
	return a.adaptiveProxyStatus(r) == "lan_http_ready"
}

func (a *App) serveDeviceTopNavJS(w http.ResponseWriter, r *http.Request) {
	if a.adaptiveProxyStatus(r) != "lan_http_ready" || !a.deviceTopNavStyleAvailable(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", 405)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.Method == http.MethodGet {
		fmt.Fprint(w, deviceTopNavJS)
	}
}

func (a *App) buildDeviceTopNav(r *http.Request, current Service) *deviceTopNav {
	if !a.wantsTopNav(current) {
		return nil
	}
	origin := a.deviceTopNavOrigin(r)
	guarded := r.Header.Get("Sec-Fetch-Dest") != "document" || r.Header.Get("Sec-Fetch-Mode") != "navigate"
	if origin == "" || (guarded && !a.lanDocumentCandidate(r, origin)) {
		return nil
	}
	return a.deviceNavMarkup(current, origin, guarded, false)
}

// Always use a registry service for destinations. HTML escaping alone is not
// permission to select an upstream. Navigation is opt-in for each device.
func (a *App) deviceNavMarkup(current Service, origin string, guarded, workspace bool) *deviceTopNav {
	a.mu.RLock()
	defer a.mu.RUnlock()
	// A save can finish while the upstream is loading. Never inject into
	// a stale target or expose a different device after a mid-flight edit.
	// If a later environment change exceeds the bound, fail closed.
	if !a.withinTopNavLimit(a.services) {
		return nil
	}
	var b strings.Builder
	found := false
	if guarded {
		b.WriteString(`<template data-homehub-top-nav>`)
	}
	fmt.Fprintf(&b, "<link rel=\"stylesheet\" href=\"%s\"><nav id=\"homehub-device-top-nav\" aria-label=\"HomeHub 设备导航\">", html.EscapeString(origin+deviceTopNavCSSPath))
	fmt.Fprintf(&b, "<a target=\"_self\" href=\"%s\">HomeHub 总览</a>", html.EscapeString(origin+"/"))
	for _, entry := range a.services {
		if !a.wantsTopNav(entry) {
			continue
		}
		currentAttr := ""
		if entry == current {
			found = true
			currentAttr = " aria-current=\"page\""
		}
		dest := deviceLaunchPath(entry)
		if a.workspaceProfile(entry) && (workspace || entry.ID != current.ID) {
			dest = deviceWorkspacePrefix + entry.ID
		}
		fmt.Fprintf(&b, "<a target=\"_self\" href=\"%s\"%s>%s</a>", html.EscapeString(origin+dest), currentAttr, html.EscapeString(entry.Name))
	}
	if !found {
		return nil
	}
	b.WriteString("</nav>")
	if guarded {
		fmt.Fprintf(&b, `</template><script defer src="%s"></script>`, html.EscapeString(origin+deviceTopNavJSPath))
	}
	return &deviceTopNav{markup: b.String(), guarded: guarded}
}

// Registry-only workspaces are opt-in for each service. Match only the native
// scheme/port and known entry paths of supported devices. This only selects
// a layout: the existing LAN policy, upstream TLS, native login and upstream
// frame headers still determine whether the requested device can be used.
func (a *App) workspaceProfile(s Service) bool {
	if !a.deviceWorkspaces[s.ID] || !adaptiveDeviceMode(s.Mode) {
		return false
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		return false
	}
	port, landing := u.Port(), u.Path
	root := landing == "" || landing == "/"
	// Keep the two established workspace profiles as they were. Their saved
	// service targets still go through the ordinary proxy validation and TLS.
	switch s.ID {
	case "nas":
		return (u.Scheme == "http" && port == "5000") || (u.Scheme == "https" && port == "5001")
	case "openwrt":
		return ((u.Scheme == "http" && (port == "" || port == "80")) || (u.Scheme == "https" && (port == "" || port == "443"))) &&
			(root || landing == "/cgi-bin/luci" || strings.HasPrefix(landing, "/cgi-bin/luci/"))
	}
	// Only newly supported profiles require these additional checks. They
	// may never opt an arbitrary address or app-shaped page into the layout.
	if !validDeviceLandingPath(u) || u.User != nil || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(s.URL, "?#\\\r\n\t") {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsPrivate() || ip.Zone() != "" || ip.Is4In6() {
		return false
	}
	switch s.ID {
	case "qbit":
		return u.Scheme == "http" && port == "8095" && root
	case "dpanel":
		return u.Scheme == "http" && port == "8807" && (root || landing == "/dpanel/ui" || landing == "/dpanel/ui/")
	case "peerbanhelper":
		return u.Scheme == "http" && port == "9898" && landing == "/dashboard"
	case "jellyfin":
		return u.Scheme == "http" && port == "8096" && (root || landing == "/web/")
	case "ikuai":
		return u.Scheme == "https" && (port == "" || port == "443") && root
	default:
		return false
	}
}
// qBittorrent 5.2's root WebUI uses window.parent for its ClientData and
// Mocha viewport. Its real dialogs need the qBittorrent page as their parent,
// which means the root cannot be framed by the HomeHub workspace shell.
func (a *App) workspaceNeedsTopLevel(s Service) bool {
	return s.ID == "qbit" && a.workspaceProfile(s)
}

func (a *App) serveDeviceWorkspace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", 405)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, deviceWorkspacePrefix)
	if !idRE.MatchString(id) || r.URL.RawPath != "" || r.URL.RawQuery != "" || !a.deviceTopNavStyleAvailable(r) || a.disableSharedProxy {
		a.localRoute404(r, "homehub_workspace", "", "invalid_or_unavailable_workspace", "", "")
		http.NotFound(w, r)
		return
	}
	a.mu.RLock()
	var s Service
	for _, entry := range a.services {
		if entry.ID == id {
			s = entry
			break
		}
	}
	a.mu.RUnlock()
	if !a.workspaceProfile(s) || !a.wantsTopNav(s) {
		a.localRoute404(r, "homehub_workspace", s.ID, "workspace_not_configured", "", "")
		http.NotFound(w, r)
		return
	}
	origin := a.deviceTopNavOrigin(r)
	if origin == "" {
		a.localRoute404(r, "homehub_workspace", s.ID, "workspace_origin_unavailable", "", "")
		http.NotFound(w, r)
		return
	}
	if a.workspaceNeedsTopLevel(s) {
		w.Header().Set("Cache-Control", "no-store")
		if a.isolateDevicePages {
			// The isolated proxy CSP remains in force. Do not silently leave
			// the sandbox for the benefit of an incompatible native WebUI.
			http.Error(w, "qBittorrent 不支持当前隔离网页。请从可信局域网原始地址访问。", http.StatusConflict)
			return
		}
		http.Redirect(w, r, deviceLaunchPath(s), http.StatusTemporaryRedirect)
		return
	}
	nav := a.deviceNavMarkup(s, origin, false, true)
	if nav == nil {
		a.localRoute404(r, "homehub_workspace", s.ID, "workspace_navigation_unavailable", "", "")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Applies only to this script-free shell. Browser still independently
	// enforces the complete framed device policy and the device's own login.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; frame-src 'self'; form-action 'none'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	if r.Method == http.MethodHead {
		return
	}
	name := html.EscapeString(s.Name)
	sandbox := ""
	if a.isolateDevicePages { sandbox = ` sandbox="allow-scripts allow-forms"` }
	fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s · HomeHub</title></head><body class="hh-device-workspace">%s<iframe title="%s" referrerpolicy="same-origin"%s src="%s"></iframe></body></html>`, name, nav.markup, name, sandbox, html.EscapeString(origin+deviceLaunchPath(s)))
}

func noTransform(h http.Header) bool {
	for _, value := range h.Values("Cache-Control") {
		for _, directive := range strings.Split(value, ",") {
			name, _, _ := strings.Cut(strings.TrimSpace(directive), "=")
			if strings.EqualFold(name, "no-transform") {
				return true
			}
		}
	}
	return false
}
