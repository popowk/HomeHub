package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Resolve only saved, visible sites. Never accept an arbitrary fetch URL.
func (b bookmark) IconKey() string {
	u, _ := url.Parse(b.URL)
	h := sha256.Sum256([]byte(strings.ToLower(u.Scheme + "://" + u.Host)))
	return hex.EncodeToString(h[:])
}

var iconSlots = make(chan struct{}, 6)
var iconFlights sync.Map // cache file -> completion channel
const iconLifetime = 7 * 24 * time.Hour
const iconRetry = 30 * time.Minute

func imageType(data []byte) string {
	switch kind := http.DetectContentType(data); kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/vnd.microsoft.icon":
		return kind
	}
	return ""
}

const iconLimit = 128 << 10

func fetchIcon(ctx context.Context, b bookmark, public bool) []byte {
	u, _ := url.Parse(b.URL)
	if !titleTarget(u) {
		return nil
	}
	tr := &http.Transport{DialContext: titleDial, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768}
	client := http.Client{Transport: tr, Timeout: 3 * time.Second, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 || !titleTarget(next.URL) || via[len(via)-1].URL.Scheme == "https" && next.URL.Scheme != "https" {
			return errTitle
		}
		next.Header.Del("Referer")
		return nil
	}}
	targets := []string{u.Scheme + "://" + u.Host + "/favicon.ico"}
	// The public fallback receives only a domain, never a private bookmark.
	if public {
		targets = append(targets, "https://t0.gstatic.cn/faviconV2?client=SOCIAL&type=FAVICON&size=48&url="+url.QueryEscape(u.Hostname()))
	}
	for _, target := range targets {
		req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
		if e != nil {
			continue
		}
		resp, e := client.Do(req)
		if e != nil {
			continue
		}
		data, e := io.ReadAll(io.LimitReader(resp.Body, iconLimit+1))
		resp.Body.Close()
		if resp.StatusCode == 200 && e == nil && len(data) <= iconLimit && imageType(data) != "" {
			return data
		}
	}
	return nil
}

func (a *App) serveBookmarkIcon(w http.ResponseWriter, r *http.Request, signed bool) {
	key := strings.TrimPrefix(r.URL.Path, "/site-icon/")
	if r.Method != "GET" || len(key) != 64 {
		http.NotFound(w, r)
		return
	}
	c, _, e := a.bookmarks()
	if e != nil {
		http.NotFound(w, r)
		return
	}
	var site bookmark
	for _, section := range c.sections(signed, false) {
		for _, b := range section.Items {
			if b.IconKey() == key {
				site = b
				break
			}
		}
		if site.URL != "" {
			break
		}
	}
	if site.URL == "" {
		http.NotFound(w, r)
		return
	}
	public := site.Visibility == ""
	for _, g := range c.Groups {
		if g.Name == site.Group && g.Visibility != "" {
			public = false
		}
	}
	if public {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	a.cachedIcon(w, r, key, func(ctx context.Context) []byte { return fetchIcon(ctx, site, public) })
}

func (a *App) cachedIcon(w http.ResponseWriter, r *http.Request, key string, fetch func(context.Context) []byte) {
	dir := a.dataPath("site-icons")
	file := filepath.Join(dir, key)
	for {
		data, kind, ready := readIcon(file, strings.HasPrefix(key, "dev-"))
		if ready {
			respondIcon(w, r, data, kind)
			return
		}
		done := make(chan struct{})
		other, busy := iconFlights.LoadOrStore(file, done)
		if busy {
			// A valid older copy is usable while one request refreshes it.
			if kind != "" {
				respondIcon(w, r, data, kind)
				return
			}
			select {
			case <-other.(chan struct{}):
				if r.Context().Err() != nil {
					return
				}
				continue
			case <-r.Context().Done():
				return
			}
		}
		defer func() { iconFlights.Delete(file); close(done) }()
		// A previous writer may have finished between the read and registration.
		data, kind, ready = readIcon(file, strings.HasPrefix(key, "dev-"))
		if !ready {
			select {
			case iconSlots <- struct{}{}:
			case <-r.Context().Done():
				return
			}
			fresh := fetch(r.Context())
			<-iconSlots
			clean, mime := safeIcon(fresh, strings.HasPrefix(key, "dev-"))
			if mime != "" {
				data, kind = clean, mime
			}
			if r.Context().Err() == nil && os.MkdirAll(dir, 0700) == nil {
				if mime == "" && kind != "" {
					// Keep the good file; a failed refresh only postpones retry by 30 minutes.
					retry := time.Now().Add(iconRetry - iconLifetime)
					_ = os.Chtimes(file, retry, retry)
				} else {
					_ = writePrivate(file, data)
				}
			}
		}
		respondIcon(w, r, data, kind)
		return
	}
}

func safeIcon(data []byte, device bool) ([]byte, string) {
	if len(data) == 0 || len(data) > iconLimit {
		return nil, ""
	}
	if kind := imageType(data); kind != "" {
		return data, kind
	}
	if device {
		if svg := deviceVector(data); len(svg) > 0 {
			return svg, "image/svg+xml"
		}
	}
	return nil, ""
}

func readIcon(file string, device bool) ([]byte, string, bool) {
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > iconLimit {
		return nil, "", false
	}
	age := time.Since(st.ModTime())
	if st.Size() == 0 {
		return nil, "", age >= 0 && age < iconRetry
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, "", false
	}
	data, kind := safeIcon(data, device)
	return data, kind, kind != "" && age >= 0 && age < iconLifetime
}

func respondIcon(w http.ResponseWriter, r *http.Request, data []byte, kind string) {
	if kind == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// Only public site icons can be reused. Device and private icons stay no-store.
	if w.Header().Get("Cache-Control") == "private, no-cache" {
		hash := sha256.Sum256(data)
		tag := `"` + hex.EncodeToString(hash[:]) + `"`
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	writeIcon(w, data, kind)
}

func sendIcon(w http.ResponseWriter, data []byte) {
	kind := imageType(data)
	if kind == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeIcon(w, data, kind)
}

func writeIcon(w http.ResponseWriter, data []byte, kind string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Write(data)
}

func (a *App) pruneBookmarkIcons(c bookmarkCatalog) {
	keep := map[string]bool{}
	for _, b := range c.Items {
		keep[b.IconKey()] = true
	}
	dir := a.dataPath("site-icons")
	entries, _ := os.ReadDir(dir)
	for _, f := range entries {
		if !f.IsDir() && len(f.Name()) == 64 && !keep[f.Name()] {
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
	}
}
