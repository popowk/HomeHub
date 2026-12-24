package main

import (
	"bytes"
	"crypto/hmac"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

//go:embed query_workspace.js
var queryBridge []byte

// Preserve vendor query bytes, including repeated values, ordering and escaping.
func splitRoute(raw string) (id, rest string, bad bool) {
	var parts []string
	for _, part := range strings.Split(raw, "&") {
		k, v, eq := strings.Cut(part, "=")
		key, err := url.QueryUnescape(k)
		if err != nil {
			return "", "", true
		}
		if key != "hh" {
			parts = append(parts, part)
			continue
		}
		if id != "" || k != "hh" || !eq || !routeRE.MatchString(v) {
			return "", "", true
		}
		id = v
	}
	return id, strings.Join(parts, "&"), false
}

var routeRE = regexp.MustCompile("^[a-z][a-z0-9-]{0,31}[.][A-Za-z0-9_-]{22}$")

// This is a routing label, never a login credential. Re-check the session,
// device settings and ingress for every request including WebSocket upgrades.
func (a *App) routeLabel(r *http.Request, s Service) string {
	c, err := r.Cookie(requestSessionCookie(r))
	if err != nil || !adaptiveDeviceMode(s.Mode) || a.disableSharedProxy {
		return ""
	}
	return s.ID + "." + a.sign("device-route/v1\x00" + a.expectedOrigin(r) + "\x00" + c.Value + "\x00" + string(fillBinding(s)))[:22]
}

// Caller holds a.mu for the same snapshot as /api/config.
func (a *App) routeLabelsLocked(r *http.Request) map[string]string {
	out := map[string]string{}
	if status := a.adaptiveProxyStatus(r); status == "ready" || status == "lan_http_ready" {
		for _, s := range a.services {
			if tag := a.routeLabel(r, s); tag != "" {
				out[s.ID] = tag
			}
		}
	}
	return out
}

func (a *App) queryRequest(w http.ResponseWriter, r *http.Request) bool {
	tag, raw, bad := splitRoute(r.URL.RawQuery)
	if bad {
		http.Error(w, "Invalid device route", 400)
		return true
	}
	var src string
	ref, err := url.Parse(r.Referer())
	if err == nil && ref.Host != "" && normalizedOrigin(r.Referer(), true) == a.expectedOrigin(r) {
		src, _, bad = splitRoute(ref.RawQuery)
		if bad || src != "" && tag != "" && src != tag {
			http.Error(w, "Device mismatch", 403)
			return true
		}
	}
	if tag == "" && src == "" {
		return false
	}
	if !a.sameOrigin(r) {
		http.Error(w, "Origin mismatch", 403)
		return true
	}
	if !a.authenticated(r) {
		http.Error(w, "HomeHub 登录已失效，请刷新主页。", 401)
		return true
	}
	if !strings.HasPrefix(r.URL.Path, "/") || strings.HasPrefix(r.URL.Path, "//") || !validAdaptivePath(r.URL.Path) || r.Method == "CONNECT" || r.Method == "TRACE" {
		http.Error(w, "Invalid device request", 400)
		return true
	}
	// ES imports, CSS and location.assign can bypass document hooks. Only a
	// signed same-origin source can restore an explicit, cache-separated GET.
	fallback := tag == ""
	if fallback {
		if (r.Method != "GET" && r.Method != "HEAD") || r.Header.Get("Upgrade") != "" {
			http.Error(w, "Missing device route", 409)
			return true
		}
		tag = src
	}
	id, _, _ := strings.Cut(tag, ".")
	a.mu.RLock()
	var s Service
	for _, v := range a.services {
		if v.ID == id {
			s = v
			break
		}
	}
	a.mu.RUnlock()
	if !hmac.Equal([]byte(tag), []byte(a.routeLabel(r, s))) {
		http.Error(w, "设备配置或登录已变化，请刷新 HomeHub。", 403)
		return true
	}
	thumbnail := src != "" && dsmPackageImage(r, id, raw)
	if fallback && !thumbnail {
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Location", queryReference(r.URL.RequestURI(), tag))
		w.WriteHeader(http.StatusTemporaryRedirect)
		return true
	}
	if r.URL.Path == "/" && raw == "__hh_bridge=1" {
		if r.Method != "GET" || isProxyWorker(r) {
			http.Error(w, "Script GET required", 405)
			return true
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Write(queryBridge)
		return true
	}
	// Reuse the existing checks and upstream mapping. The internal prefix is
	// never emitted into a root device URL, redirect, cookie or header.
	q := r.Clone(r.Context())
	base := "/p/" + id
	q.URL.Path = base + q.URL.Path
	if q.URL.RawPath != "" {
		q.URL.RawPath = base + q.URL.RawPath
	}
	q.URL.RawQuery = raw
	q.URL.ForceQuery = false
	q.RequestURI = q.URL.RequestURI()
	q.Header.Del("Referer")
	if src != "" {
		q.Header.Set("Referer", a.expectedOrigin(r)+base+ref.EscapedPath())
	}
	q.Header.Del("Authorization")
	if v := queryAppHeader(r, tag); v != "" {
		q.Header.Set("Authorization", v)
	}
	q.Header.Del("X-HomeHub-Application-Auth")
	a.proxyDevice(w, q, tag, thumbnail)
	return true
}

func assistantService(s Service) bool {
	for _, name := range []string{s.Name, s.ID} {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "home assistant", "homeassistant", "home_assistant", "home-assistant":
			return true
		}
	}
	return false
}

func assistantAuth(r *http.Request, base string) string {
	v := r.Header.Get("Authorization")
	tok, ok := strings.CutPrefix(v, "Bearer ")
	if !ok || tok == "" || strings.ContainsAny(tok, " ,\t") || !strings.HasPrefix(r.URL.Path, base+"/api/") || !cleanAppPath(r.URL.Path) || r.URL.RawPath != "" {
		return ""
	}
	return v
}

func queryReference(s, id string) string {
	path, hash, frag := strings.Cut(s, "#")
	_, raw, has := strings.Cut(path, "?")
	old, _, bad := splitRoute(raw)
	if bad || old != "" && old != id {
		return ""
	}
	if old == "" {
		if has {
			path += "&"
		} else {
			path += "?"
		}
		path += "hh=" + id
	}
	if frag {
		path += "#" + hash
	}
	return path
}
func linkForDevice(s, id string, base *url.URL) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "#") || strings.ContainsAny(s, "\\\r\n") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil {
		return s
	}
	resolved := base.ResolveReference(u)
	if !sameAdaptiveDeviceOrigin(resolved, base) {
		return s
	}
	resolved.Scheme = ""
	resolved.Host = ""
	resolved.User = nil
	if strings.HasPrefix(resolved.Path, "//") {
		return ""
	}
	return queryReference(resolved.String(), id)
}

func queryHTML(src []byte, id, prefix string, doc *url.URL) []byte {
	z := html.NewTokenizer(bytes.NewReader(src))
	var out bytes.Buffer
	inserted := false
	modules := make(map[string]string)
	mapAt := -1
	existingMap := false
	inject := func() {
		if !inserted {
			out.WriteString(`<script src="/?__hh_bridge=1&amp;hh=` + id + `" data-cookie="` + prefix + `" data-device="` + id + `" data-origin="` + html.EscapeString(doc.Scheme+"://"+doc.Host) + `"></script>`)
			inserted = true
			mapAt = out.Len()
		}
	}
	base := doc
	for {
		typ := z.Next()
		if typ == html.ErrorToken {
			if z.Err() != io.EOF {
				return src
			}
			out.Write(z.Raw())
			// Keep HTML module entries and their recursive imports keyed by one
			// URL. A redirect alone can instantiate a module twice in a cycle.
			if mapAt >= 0 && len(modules) > 0 && !existingMap {
				j, _ := json.Marshal(map[string]any{"imports": modules})
				var dst bytes.Buffer
				dst.Write(out.Bytes()[:mapAt])
				dst.WriteString(`<script type="importmap">`)
				dst.Write(j)
				dst.WriteString("</script>")
				dst.Write(out.Bytes()[mapAt:])
				return dst.Bytes()
			}
			return out.Bytes()
		}
		if typ != html.StartTagToken && typ != html.SelfClosingTagToken {
			out.Write(z.Raw())
			continue
		}
		raw := bytes.Clone(z.Raw())
		tag := z.Token()
		if tag.Data == "script" || tag.Data == "body" {
			inject()
		}
		changed := false
		module := false
		for _, x := range tag.Attr {
			if tag.Data == "script" && x.Key == "type" {
				if strings.EqualFold(strings.TrimSpace(x.Val), "module") {
					module = true
				}
				if strings.EqualFold(strings.TrimSpace(x.Val), "importmap") {
					existingMap = true
				}
			}
			if tag.Data == "link" && x.Key == "rel" && strings.EqualFold(strings.TrimSpace(x.Val), "modulepreload") {
				module = true
				inject()
			}
		}
		for i, attr := range tag.Attr {
			if tag.Data == "base" && attr.Key == "href" {
				if u, e := doc.Parse(attr.Val); e == nil && sameAdaptiveDeviceOrigin(u, doc) {
					base = u
				}
				continue
			}
			if attr.Namespace == "" && adaptiveURLAttribute(tag.Data, attr.Key) {
				value := attr.Val
				// qBittorrent inserts fragments from /views into its root
				// desktop. The fragment URL is not the base for their icons.
				if strings.HasPrefix(id, "qbit.") && strings.HasPrefix(doc.Path, "/views/") &&
					attr.Key == "src" && (tag.Data == "img" || tag.Data == "input") && strings.HasPrefix(value, "images/") {
					value = "/" + value
				}
				v := linkForDevice(value, id, base)
				if v != attr.Val {
					if module && (attr.Key == "src" || attr.Key == "href") && strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//") {
						if u, e := url.Parse(v); e == nil {
							rid, raw, bad := splitRoute(u.RawQuery)
							if !bad && rid == id {
								u.RawQuery = raw
								modules[u.String()] = v
							}
						}
					}
					tag.Attr[i].Val = v
					changed = true
				}
			}
		}
		if tag.Data == "meta" {
			// Jellyfin renders artwork via dynamic CSS. Its document opts out
			// of all referrers, leaving the browser with no signed route.
			// Only the hub itself may recover a GET. Never send a referrer
			// to an external origin, or pass the route label upstream.
			if strings.HasPrefix(id, "jellyfin.") {
				isReferrer, content := false, -1
				for i, a := range tag.Attr {
					if a.Key == "name" && strings.EqualFold(a.Val, "referrer") {
						isReferrer = true
					}
					if a.Key == "content" && strings.EqualFold(a.Val, "no-referrer") {
						content = i
					}
				}
				if isReferrer && content >= 0 {
					tag.Attr[content].Val = "same-origin"
					changed = true
				}
			}
			if i := metaRefreshContent(tag); i >= 0 {
				delay, tail, ok := strings.Cut(tag.Attr[i].Val, ";")
				if ok && strings.HasPrefix(strings.ToLower(strings.TrimSpace(tail)), "url=") {
					tag.Attr[i].Val = delay + ";url=" + linkForDevice(strings.Trim(strings.TrimSpace(tail)[4:], "'\""), id, base)
					changed = true
				}
			}
		}
		if changed {
			out.WriteString(tag.String())
		} else {
			out.Write(raw)
		}
		if tag.Data == "head" {
			inject()
		}
	}
}

// Only relative, same-device asset imports are eligible. Never rewrite a
// third-party host, a data URI, source maps or arbitrary API body data.
var queryCSS = regexp.MustCompile(`(?i)(url\(\s*["']?|@import\s+["'])([^"'()\s]+)(["']?\s*\)|["'])`)

func rewriteRefs(src []byte, re *regexp.Regexp, id string, doc *url.URL) []byte {
	return re.ReplaceAllFunc(src, func(match []byte) []byte {
		idx := re.FindSubmatchIndex(match)
		v := string(match[idx[4]:idx[5]])
		next := linkForDevice(v, id, doc)
		return []byte(string(match[:idx[4]]) + next + string(match[idx[5]:]))
	})
}

func adaptQueryResponse(resp *http.Response, tag, prefix string, target *url.URL) error {
	if resp.Body == nil || resp.Request == nil || resp.Request.Method == "HEAD" || resp.StatusCode == 101 || resp.Header.Get("Content-Range") != "" || resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Content-Disposition") != "" {
		return nil
	}
	doc := resp.Request.URL
	if doc != nil && strings.HasPrefix(tag, "nas.") && doc.Path == dsmEnginePath && sameAdaptiveDeviceOrigin(doc, target) {
		return adaptWorkspaceAsset(resp, rootDSMEngineAsset())
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	const limit = 5 << 20
	switch mt {
	case "text/html", "text/css":
	default:
		return nil
	}
	if resp.ContentLength > limit {
		return errors.New("device document too large")
	}
	body := resp.Body
	src, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if len(src) > limit {
		return errors.New("device document too large")
	}
	if doc == nil || !sameAdaptiveDeviceOrigin(doc, target) {
		return errors.New("mismatched device response")
	}
	var next []byte
	switch mt {
	case "text/html":
		next = queryHTML(src, tag, prefix, doc)
	case "text/css":
		next = rewriteRefs(src, queryCSS, tag, doc)
	}
	resp.Body = preservedProxyBody{bytes.NewReader(next), body}
	if !bytes.Equal(next, src) {
		resp.ContentLength = int64(len(next))
		resp.TransferEncoding = nil
		for _, h := range []string{"Transfer-Encoding", "ETag", "Content-MD5", "Digest", "Content-Digest", "Repr-Digest", "Last-Modified", "Accept-Ranges"} {
			resp.Header.Del(h)
		}
		resp.Header.Set("Content-Length", strconv.Itoa(len(next)))
	}
	return nil
}

// Forward only a credential explicitly supplied by the device app. Browser
// and edge Authorization headers are never copied to a configured upstream.
func queryAppHeader(r *http.Request, id string) string {
	const k = "X-HomeHub-Application-Auth"
	if len(r.Header.Values(k)) != 1 || r.Header.Get("Upgrade") != "" || r.Method == "OPTIONS" {
		return ""
	}
	prefix, value, ok := strings.Cut(r.Header.Get(k), " ")
	if !ok || prefix != id || len(value) > 8192 || strings.ContainsAny(value, "\r\n\x00") {
		return ""
	}
	for _, line := range r.Header.Values("Connection") {
		for _, field := range strings.Split(line, ",") {
			if strings.EqualFold(strings.TrimSpace(field), k) {
				return ""
			}
		}
	}
	return value
}
