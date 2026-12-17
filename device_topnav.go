package main

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
)

const maxDeviceTopNav = 8

var errTopNavLimit = errors.New("最多为 8 台设备开启顶部导航（含默认开启的设备）")

const deviceTopNavEnv = "HOMEHUB_DEVICE_TOP_NAV"
const deviceTopNavCSSPath = "/.homehub/device-top-nav.css"
const deviceTopNavJSPath = "/.homehub/device-top-nav.js"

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
#homehub-device-top-nav a:focus-visible{outline:2px solid #fff;outline-offset:2px}`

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
	for _, s := range a.services {
		if a.deviceTopNav[s.ID] {
			defaults = append(defaults, s.ID)
		}
	}
	return map[string]any{
		"defaults": defaults, "origin_ready": a.deviceTopNavOrigin(r) != "",
		"over_limit": !a.withinTopNavLimit(a.services),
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
		fmt.Fprintf(&b, "<a target=\"_self\" href=\"%s\"%s>%s</a>", html.EscapeString(origin+deviceLaunchPath(entry)), currentAttr, html.EscapeString(entry.Name))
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
