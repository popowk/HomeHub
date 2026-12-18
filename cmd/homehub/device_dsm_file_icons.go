package main

import (
	"net/http"
	"net/url"
	"strings"
)

const (
	dsmFileIconRoot       = "/webman/modules/FileBrowser/images/1x/files_ext/"
	dsmRetinaFileIconRoot = "/webman/modules/FileBrowser/images/2x/files_ext/"
)

var dsmFileIconNames = [...]string{
	"folder.png", "recycle_bin.png", "osheet.png", "misc.png", "key.png", "dat.png", "html.png",
}

func knownDSMFileIcon(path string) bool {
	name, ok := strings.CutPrefix(path, dsmFileIconRoot)
	if !ok {
		name, ok = strings.CutPrefix(path, dsmRetinaFileIconRoot)
		if !ok {
			return false
		}
	}
	for _, icon := range dsmFileIconNames {
		if name == icon {
			return true
		}
	}
	return false
}

func dsmFileIconVersion(raw string, forceQuery bool) bool {
	if raw == "" {
		return !forceQuery
	}
	v, ok := strings.CutPrefix(raw, "v=")
	if !ok || len(v) == 0 || len(v) > 64 {
		return false
	}
	for i := range len(v) {
		c := v[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') &&
			c != '.' && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// DSM emits these seven built-in public file icons at the origin root,
// in either the standard (1x) or high-density (2x) variant.
// Redirect only a verified image request originating in the authorized NAS
// workspace. No upstream work happens here; the browser re-enters through
// the existing /p/nas/ session, origin, and registered-target checks.
func (a *App) dsmFileIconRedirect(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || !knownDSMFileIcon(r.URL.Path) || r.URL.RawPath != "" ||
		!dsmFileIconVersion(r.URL.RawQuery, r.URL.ForceQuery) || r.Header.Get("Upgrade") != "" ||
		r.Header.Get("Sec-Fetch-User") != "" || len(r.Header.Values("Referer")) != 1 {
		return false
	}
	status := a.adaptiveProxyStatus(r)
	if status != "ready" && status != "lan_http_ready" {
		return false
	}
	for _, key := range []string{"Sec-Fetch-Dest", "Sec-Fetch-Site", "Sec-Fetch-Mode"} {
		if len(r.Header.Values(key)) > 1 {
			return false
		}
	}
	dest, site, mode := r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Site"), r.Header.Get("Sec-Fetch-Mode")
	if dest == "" {
		// Local plain-HTTP browsers can omit Fetch Metadata. Never accept a
		// document request as an image; still require the full NAS Referer.
		first, _, _ := strings.Cut(r.Header.Get("Accept"), ",")
		if status != "lan_http_ready" || site != "" || mode != "" ||
			!strings.HasPrefix(strings.ToLower(strings.TrimSpace(first)), "image/") {
			return false
		}
	} else if dest != "image" || site != "same-origin" || (mode != "no-cors" && mode != "cors") {
		return false
	}

	rawRef := r.Referer()
	origin := a.expectedOrigin(r)
	if origin == "" || normalizedOrigin(rawRef, true) != origin {
		return false
	}
	ref, err := url.Parse(rawRef)
	if err != nil || ref.RawPath != "" || !validAdaptivePath(ref.Path) || !strings.HasPrefix(ref.Path, "/p/nas/") {
		return false
	}

	a.mu.RLock()
	allowed := false
	for _, s := range a.services {
		if s.ID == "nas" {
			allowed = a.workspaceProfile(s) && a.wantsTopNav(s)
			break
		}
	}
	a.mu.RUnlock()
	if !allowed {
		return false
	}

	location := "/p/nas" + r.URL.Path
	if r.URL.RawQuery != "" {
		location += "?" + r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	http.Redirect(w, r, location, http.StatusTemporaryRedirect)
	return true
}
