package main

import (
	"fmt"
	"html"
	"net/http"
	"strings"
)

const deviceTopNavEnv = "HOMEHUB_DEVICE_TOP_NAV"
const deviceTopNavCSSPath = "/.homehub/device-top-nav.css"

const deviceTopNavCSS = `#homehub-device-top-nav{position:sticky;top:0;z-index:2147483000;isolation:isolate;display:flex;align-items:center;gap:.4rem;flex-wrap:wrap;padding:.55rem .75rem;background:#182334;color:#fff;font:14px system-ui,sans-serif}
#homehub-device-top-nav a{display:inline-block;padding:.3rem .55rem;color:#fff;text-decoration:underline}
#homehub-device-top-nav a[aria-current=page]{background:#31517d;border-radius:.35rem;font-weight:bold}
#homehub-device-top-nav a:focus-visible{outline:2px solid #fff;outline-offset:2px}`

type deviceTopNav struct {
	markup string
	added  bool
}

func parseDeviceTopNav(raw string) (map[string]bool, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, true
	}
	ids := strings.Split(raw, ",")
	if len(ids) > 8 {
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

func (a *App) buildDeviceTopNav(r *http.Request, current Service) *deviceTopNav {
	// Only explicit top-level visits, never fetch(), iframes or subresources.
	if !a.deviceTopNav[current.ID] || r.Header.Get("Sec-Fetch-Dest") != "document" || r.Header.Get("Sec-Fetch-Mode") != "navigate" {
		return nil
	}
	origin := normalizedOrigin(a.origin, false)
	if origin == "" {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	var b strings.Builder
	fmt.Fprintf(&b, "<link rel=\"stylesheet\" href=\"%s\"><nav id=\"homehub-device-top-nav\" aria-label=\"HomeHub 设备导航\">", html.EscapeString(origin+deviceTopNavCSSPath))
	fmt.Fprintf(&b, "<a target=\"_self\" href=\"%s\">HomeHub 总览</a>", html.EscapeString(origin+"/"))
	for _, entry := range a.services {
		if entry.Mode != adaptiveMode || !a.deviceTopNav[entry.ID] {
			continue
		}
		currentAttr := ""
		if entry.ID == current.ID {
			currentAttr = " aria-current=\"page\""
		}
		fmt.Fprintf(&b, "<a target=\"_self\" href=\"%s\"%s>%s</a>", html.EscapeString(origin+"/p/"+entry.ID+"/"), currentAttr, html.EscapeString(entry.Name))
	}
	b.WriteString("</nav>")
	return &deviceTopNav{markup: b.String()}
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
