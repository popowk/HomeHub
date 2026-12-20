package main

import (
	"bytes"
	"crypto/hmac"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// Only these explicitly registered, literal device origins can receive scoped
// application Authorization. Renaming or retargeting a service fails closed.
func deviceAuthOrigins(raw string) map[string]string {
	var m map[string]string
	if len(raw) > 2048 || json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	for id, value := range m {
		if id != "jellyfin" && id != "peerbanhelper" {
			return nil
		}
		u, err := url.Parse(value)
		if err != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return nil
		}
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.IsPrivate() || ip.Zone() != "" || ip.Is4In6() {
			return nil
		}
		m[id] = normalizedOrigin(value, false)
		if m[id] == "" {
			return nil
		}
	}
	return m
}

type deviceAppAuth struct {
	header   string // request lifetime only; never add to diagnostics
	pbhProof string // keyed, bound to this session and target; not a bearer
}

const pbhProofCookie = "hh_app_pbh_v1"

func (a *App) appProof(r *http.Request, id, authority, token string) string {
	session, err := r.Cookie(requestSessionCookie(r))
	if err != nil || session.Value == "" || len(a.key) < 32 || token == "" {
		return ""
	}
	return a.sign(strings.Join([]string{"app-auth-v1", session.Value, id, authority, token}, "\x00"))
}

func cleanAppPath(p string) bool {
	return validAdaptivePath(p) && !strings.ContainsAny(p, "\x00\r\n\\;%") && !strings.Contains(p, "//")
}

// Deliberately limited to Jellyfin's native Web API, never its static assets,
// hub routes, arbitrary roots, redirects, or another service's paths.
func jellyAPI(method, p string) bool {
	// Native web client probes. Keep unrelated Playback and SyncPlay
	// endpoints outside the credential allowlist.
	if p == "Playback/BitrateTest" || p == "SyncPlay/List" {
		return method == http.MethodGet
	}
	family, _, _ := strings.Cut(strings.ToLower(p), "/")
	switch family {
	case "users", "userviews", "useritems", "items", "persons", "library", "displaypreferences",
		"system", "sessions", "quickconnect", "branding", "audio", "videos", "artists", "genres",
		"shows", "movies", "search", "suggestions", "playlists", "collections", "livetv", "devices":
		return true
	}
	return false
}

// The official Web clients send named, quoted MediaBrowser fields. Do not
// forward even one Basic/Bearer/Digest/unknown or a combined credentials field.
func jellyAuthorization(value string) bool {
	scheme, fields, ok := strings.Cut(value, " ")
	if !ok || !strings.EqualFold(scheme, "MediaBrowser") {
		return false
	}
	seen := map[string]bool{}
	for _, f := range strings.Split(fields, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(f), "=")
		k = strings.ToLower(k)
		switch k {
		case "client", "device", "deviceid", "version", "token":
		default:
			return false
		}
		if !ok || seen[k] || len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
			return false
		}
		v = v[1 : len(v)-1]
		if strings.ContainsAny(v, "\x7f\\\"") || strings.IndexFunc(v, func(r rune) bool { return r < 32 }) >= 0 {
			return false
		}
		seen[k] = true
	}
	return seen["client"] && seen["device"] && seen["deviceid"] && seen["version"]
}

// Match only a token the app *itself submits* in this fixed PBH login body.
// No credential is stored, logged, sent to an alternate target, or written to
// disk. Preserve the original stream, including on malformed/overlong input.
func pbhLoginTokenMatches(r *http.Request, token string) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" || r.Body == nil || r.ContentLength <= 0 || r.ContentLength > 8192 || r.Header.Get("Content-Encoding") != "" {
		return false
	}
	original := r.Body
	b, err := io.ReadAll(io.LimitReader(original, 8193))
	r.Body = preservedProxyBody{io.MultiReader(bytes.NewReader(b), original), original}
	if err != nil || len(b) > 8192 {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	open, e := d.Token()
	if e != nil || open != json.Delim('{') {
		return false
	}
	k, e := d.Token()
	if e != nil || k != "token" {
		return false
	}
	var v string
	if d.Decode(&v) != nil || d.More() {
		return false
	}
	close, e := d.Token()
	if e != nil || close != json.Delim('}') {
		return false
	}
	_, e = d.Token()
	return e == io.EOF && hmac.Equal([]byte(token), []byte(v))
}

func (a *App) scopedAppAuth(r *http.Request, s Service, target *url.URL, base string) deviceAppAuth {
	var none deviceAppAuth
	origin := normalizedOrigin(target.Scheme+"://"+target.Host, false)
	if origin == "" || a.appAuthOrigins[s.ID] != origin || !adaptiveDeviceMode(s.Mode) {
		return none
	}
	values := r.Header.Values("Authorization")
	if len(values) != 1 || len(values[0]) > 4096 || !strings.HasPrefix(r.URL.Path, base+"/") || r.URL.RawPath != "" || !cleanAppPath(r.URL.Path) {
		return none
	}
	if r.Method == "CONNECT" || r.Method == "TRACE" || r.Method == "OPTIONS" || r.Header.Get("Upgrade") != "" {
		return none
	}
	expected := a.expectedOrigin(r)
	p := strings.TrimPrefix(r.URL.Path, base+"/")
	isJelly := s.ID == "jellyfin" && jellyAPI(r.Method, p) && jellyAuthorization(values[0])
	refs := r.Header.Values("Referer")
	if expected == "" || len(refs) > 1 {
		return none
	}
	if len(refs) == 0 {
		// Jellyfin Web itself uses a no-referrer meta policy. Mutations
		// must still carry an exact Origin; only Jellyfin's native
		// credential format and fixed API are eligible for this route.
		if !isJelly || ((r.Method != http.MethodGet && r.Method != http.MethodHead) &&
			(len(r.Header.Values("Origin")) != 1 || normalizedOrigin(r.Header.Get("Origin"), false) != expected)) {
			return none
		}
	} else {
		ref, err := url.Parse(refs[0])
		if err != nil || normalizedOrigin(refs[0], true) != expected || ref.RawPath != "" ||
			!cleanAppPath(ref.Path) || !strings.HasPrefix(ref.Path, base+"/") {
			return none
		}
	}
	for _, pair := range [][2]string{{"Origin", expected}, {"Sec-Fetch-Site", "same-origin"}, {"Sec-Fetch-Dest", "empty"}} {
		val := r.Header.Values(pair[0])
		if len(val) > 1 {
			return none
		}
		if len(val) == 1 {
			got := val[0]
			if pair[0] == "Origin" {
				got = normalizedOrigin(got, false)
			}
			if got != pair[1] {
				return none
			}
		}
	}
	// A Connection-nominated field is hop-by-hop, never resurrect it in Rewrite.
	for _, fields := range r.Header.Values("Connection") {
		for _, f := range strings.Split(fields, ",") {
			if strings.EqualFold(strings.TrimSpace(f), "Authorization") {
				return none
			}
		}
	}
	value := values[0]
	if isJelly {
		return deviceAppAuth{header: value}
	}
	if s.ID != "peerbanhelper" || !strings.HasPrefix(p, "api/") {
		return none
	}
	scheme, token, ok := strings.Cut(value, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.IndexFunc(token, func(r rune) bool { return r <= 32 || r >= 127 || r == ',' }) >= 0 {
		return none
	}
	proof := a.appProof(r, s.ID, origin, token)
	if proof == "" {
		return none
	}
	if p == "api/auth/login" {
		if r.Method == http.MethodPost && pbhLoginTokenMatches(r, token) {
			return deviceAppAuth{header: value, pbhProof: proof}
		}
		return none
	}
	// An ambient edge bearer is never sent even from the right page. The
	// grant is for the PBH credential successfully used in this hub session.
	var matches int
	for _, c := range r.Cookies() {
		if c.Name == pbhProofCookie {
			if !hmac.Equal([]byte(c.Value), []byte(proof)) {
				return none
			}
			matches++
		}
	}
	if matches == 1 {
		return deviceAppAuth{header: value}
	}
	return none
}

func (d deviceAppAuth) finishPBH(a *App, r *http.Request, resp *http.Response, base string) {
	if d.pbhProof == "" || resp.StatusCode != http.StatusOK || resp.Body == nil || resp.ContentLength > 8192 || resp.Header.Get("Content-Encoding") != "" {
		return
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt != "application/json" {
		return
	}
	orig := resp.Body
	b, err := io.ReadAll(io.LimitReader(orig, 8193))
	resp.Body = preservedProxyBody{io.MultiReader(bytes.NewReader(b), orig), orig}
	var result struct {
		Success bool `json:"success"`
	}
	// Neither a login page with HTTP 200 nor an application-level failure
	// authenticates a PBH credential. Do not alter the upstream response.
	if err != nil || len(b) > 8192 || json.Unmarshal(b, &result) != nil || !result.Success {
		return
	}
	c := http.Cookie{Name: pbhProofCookie, Value: d.pbhProof, Path: base + "/api/", HttpOnly: true, Secure: a.requestUsesSecureCookies(r), SameSite: http.SameSiteStrictMode}
	resp.Header.Add("Set-Cookie", c.String())
}
