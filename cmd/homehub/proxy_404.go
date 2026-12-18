package main

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const route404MaxPerMinute = 90

// New local 404 events log one sample per route/source/method in five seconds.
// The hard cap protects existing auth and device diagnostics from root misses.
// Registered upstream responses keep their existing reporting cadence.
type route404Budget struct {
	mu    sync.Mutex
	start time.Time
	count int
	last  map[string]time.Time
}

func (b *route404Budget) admit(key string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.start.IsZero() || now.Sub(b.start) >= time.Minute {
		b.start = now
		b.count = 0
		b.last = make(map[string]time.Time)
	}
	if b.count >= route404MaxPerMinute || now.Sub(b.last[key]) < 5*time.Second {
		return false
	}
	b.last[key] = now
	b.count++
	return true
}

// Fixed labels only. In particular, never include an arbitrary HTTP method,
// a path segment, a Referer value, a query, or an upstream response body.
func route404Detail(source, family, method, attribution, hint string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
	default:
		method = "other"
	}
	detail := "source=" + source + ";class=" + family + ";method=" + method
	if attribution != "" {
		detail += ";attribution=" + attribution
	}
	if hint != "" {
		detail += ";route_hint=" + hint
	}
	return detail
}

func (a *App) localRoute404(r *http.Request, source, service, family, attribution, hint string) {
	if a.file == "" {
		return
	}
	detail := route404Detail(source, family, r.Method, attribution, hint)
	if !a.route404.admit(service+";"+detail, time.Now()) {
		return
	}
	kind := "proxy_route_404"
	if source == "homehub_root" && attribution == "device_referer" {
		// Keep the existing event name, but only for an actual rejected route.
		kind = "proxy_path_escape"
		detail = "request_left_service_prefix;" + detail
	}
	a.event(kind, service, http.StatusNotFound, 0, detail)
}

// Match the usual device frame's referrer only for attribution, never routing.
// An absent/cross-origin referrer does not imply any device forwarded a request.
func (a *App) rootRoute404(r *http.Request) {
	if service := a.proxy404ReferrerService(r); service != "" {
		a.localRoute404(r, "homehub_root", service, device404RouteClass(service, r.URL.Path), "device_referer", "")
		return
	}
	family, hint := root404RouteClass(r.URL.Path)
	if hint != "" {
		a.localRoute404(r, "homehub_root", "", family, "route_signature", hint)
		return
	}
	a.localRoute404(r, "homehub_root", "", family, "unattributed", "")
}

func (a *App) proxy404ReferrerService(r *http.Request) string {
	raw := r.Header.Get("Referer")
	origin := a.expectedOrigin(r)
	if raw == "" || origin == "" || normalizedOrigin(raw, true) != origin {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	mounted, ok := strings.CutPrefix(u.EscapedPath(), "/p/")
	if !ok {
		return ""
	}
	id, _, ok := strings.Cut(mounted, "/")
	if !ok || !idRE.MatchString(id) {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, service := range a.services {
		if service.ID == id && service.Mode != "direct" {
			return service.ID
		}
	}
	return ""
}

func route404Under(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

func generic404RouteClass(path string) string {
	switch {
	case path == "/":
		return "device_entry"
	case route404Under(path, "/api"):
		return "api_route"
	case route404Under(path, "/assets"), route404Under(path, "/static"):
		return "static_asset"
	}
	return escapedServiceRouteClass("", path)
}

func device404RouteClass(id, path string) string {
	if family := escapedServiceRouteClass(id, path); family != "other" {
		return family
	}
	switch id {
	case "openwrt":
		switch {
		case route404Under(path, strings.TrimSuffix(luciPassWallRoot, "/")):
			return "device_passwall"
		case route404Under(path, luciQuickstartRoot), route404Under(path, luciNetworkGuideRoot), route404Under(path, luciQuickWiFiRoot):
			return "device_wizard"
		case route404Under(path, "/cgi-bin/luci"):
			return "device_web_ui"
		}
	case "nas":
		switch {
		case knownDSMFileIcon(path):
			return "device_file_icon"
		case route404Under(path, "/webapi"):
			return "device_api"
		case route404Under(path, "/webman"):
			return "device_web_ui"
		}
	case dpanelVerifiedID:
		switch {
		case path == dpanelUIPath+"/user/login":
			return "device_login"
		case route404Under(path, dpanelUIPath):
			return "device_web_ui"
		case route404Under(path, "/dpanel/static/asset"):
			return "static_asset"
		case path == "/dpanel/ws/common":
			return "device_live_status"
		}
	case "peerbanhelper":
		if route404Under(path, "/dashboard") {
			return "device_web_ui"
		}
	case "jellyfin":
		switch {
		case path == "/socket":
			return "device_live_status"
		case route404Under(path, "/web"):
			return "device_web_ui"
		}
		first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		if jellyAPI(first) {
			return "device_api"
		}
	case "qbit":
		switch path {
		case "/api/v2/auth/login":
			return "device_login"
		case "/api/v2/sync/maindata":
			return "device_torrent_sync"
		// The installed WebUI's Properties panel loads these paths relative
		// to its mount. Classify only the observed routes, not arbitrary JS.
		case "/views/properties.html", "/views/propertiesToolbar.html",
			"/scripts/prop-general.js", "/scripts/prop-files.js", "/scripts/prop-trackers.js",
			"/scripts/prop-peers.js", "/scripts/prop-webseeds.js":
			return "device_torrent_properties"
		}
		if route404Under(path, "/api/v2") {
			return "device_api"
		}
	}
	return generic404RouteClass(path)
}

// Strong signatures provide a workflow hint without claiming that the
// request actually came from or reached a device. Ambiguous roots such as
// /api or /assets never infer an originating service.
func root404RouteClass(path string) (family, hint string) {
	switch {
	case route404Under(path, "/cgi-bin/luci"), route404Under(path, "/luci-static"):
		hint = "openwrt"
	case route404Under(path, "/webman"), route404Under(path, "/webapi"), path == "/synoscgi.sock/socket.io/":
		hint = "nas"
	case route404Under(path, dpanelUIPath), route404Under(path, "/dpanel/static/asset"), path == "/dpanel/ws/common":
		hint = dpanelVerifiedID
	case path == pbhManifestBootstrap:
		hint = "peerbanhelper"
	case strings.EqualFold(path, "/Users/AuthenticateByName"), strings.EqualFold(path, "/System/Info/Public"):
		hint = "jellyfin"
	case path == "/Action/login", path == "/Action/call", path == "/Action/upload":
		hint = "ikuai"
	case path == "/api/v2/auth/login":
		hint = "qbit"
	}
	if hint != "" {
		return device404RouteClass(hint, path), hint
	}
	return generic404RouteClass(path), ""
}
