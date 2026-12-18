package main

import (
	"net/http"
	"net/url"
	"strings"
)

const pbhManifestBootstrap = "/api/metadata/manifest"
const pbhPathPrefix = "/p/peerbanhelper/"

// The currently installed PBH boots once with an empty endpoint before
// discovering its own base path. Normalize only its public manifest GET.
// This must never become a Referer-selected proxy or an alias for its login,
// token, write, or unknown API routes.
func (a *App) pbhBootstrapRedirect(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || r.URL.Path != pbhManifestBootstrap || r.URL.RawPath != "" ||
		r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Upgrade") != "" {
		return false
	}
	status := a.adaptiveProxyStatus(r)
	if status != "ready" && status != "lan_http_ready" {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "empty" {
		return false
	}
	if len(r.Header.Values("Referer")) != 1 || a.expectedOrigin(r) == "" ||
		normalizedOrigin(r.Referer(), true) != a.expectedOrigin(r) {
		return false
	}
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.RawPath != "" || !cleanAppPath(ref.Path) ||
		!strings.HasPrefix(ref.Path, pbhPathPrefix) {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, s := range a.services {
		if s.ID != "peerbanhelper" || !adaptiveDeviceMode(s.Mode) {
			continue
		}
		u, err := url.Parse(s.URL)
		if err != nil {
			return false
		}
		origin := normalizedOrigin(u.Scheme+"://"+u.Host, false)
		if origin == "" || a.appAuthOrigins[s.ID] != origin {
			return false
		}
		http.Redirect(w, r, "/p/peerbanhelper"+pbhManifestBootstrap, http.StatusTemporaryRedirect)
		return true
	}
	return false
}
