package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Only cache rendered HTML whose complete inputs are represented here.
// No cookies, requests, login forms, device prefill or proxy responses.
type pageKey struct {
	site     [32]byte
	sky      string
	revision string
}
type pageSlot struct {
	mu              sync.Mutex
	key             pageKey
	raw, compressed []byte
}
type pageCache struct {
	guest, member, hub, isolated pageSlot
	siteMu                       sync.Mutex
	digest                       [32]byte
	settings                     siteSettings
}

// The hub shell, image and configuration requests share a parsed snapshot.
// Recheck the file contents on every read, including after restores or manual
// edits. Never mutate a slice in a cached siteSettings: replace it on write.
func (a *App) readSite() (siteSettings, [32]byte) {
	raw := a.siteBytes()
	key := sha256.Sum256(raw)
	c := &a.pages
	c.siteMu.Lock()
	defer c.siteMu.Unlock()
	if c.digest != key {
		c.settings, c.digest = parseSite(raw), key
	}
	return c.settings, key
}

func (a *App) sitePage(signed bool) (siteSettings, pageKey) {
	site, digest := a.readSite()
	key := pageKey{site: digest}
	if signed && site.Widgets.Weather && site.Widgets.WeatherScene {
		key.sky = a.forecast.hint(site.Widgets, time.Now())
	}
	return site, key
}

func wantsGzip(h http.Header) bool {
	for _, line := range h.Values("Accept-Encoding") {
		for _, item := range strings.Split(line, ",") {
			name, params, hasParams := strings.Cut(item, ";")
			if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
				continue
			}
			if !hasParams {
				return true
			}
			k, v, ok := strings.Cut(params, "=")
			q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			return ok && strings.EqualFold(strings.TrimSpace(k), "q") && err == nil && q > 0 && q <= 1
		}
	}
	return false
}

// Reuse compressors, never responses. Static pages favor size, live snapshots speed.
var pageWriters = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}
var configWriters = sync.Pool{New: func() any {
	z, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed)
	return z
}}

func gzipBody(pool *sync.Pool, body []byte) ([]byte, error) {
	var buf bytes.Buffer
	z := pool.Get().(*gzip.Writer)
	z.Reset(&buf)
	_, err := z.Write(body)
	if closeErr := z.Close(); err == nil {
		err = closeErr
	}
	z.Reset(nil)
	pool.Put(z)
	return buf.Bytes(), err
}

func writeBody(w http.ResponseWriter, data []byte, compressed bool) {
	if compressed {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

func writeHubResponse(w http.ResponseWriter, r *http.Request, body []byte) {
	w.Header().Add("Vary", "Accept-Encoding, X-HomeHub-View")
	if len(body) >= 2048 && r.Header.Get("X-HomeHub-View") == "hub" && wantsGzip(r.Header) {
		if data, err := gzipBody(&configWriters, body); err == nil && len(data) < len(body) {
			writeBody(w, data, true)
			return
		}
	}
	writeBody(w, body, false)
}

func (p *pageSlot) body(key pageKey, compress bool, render func() ([]byte, error)) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.raw == nil || p.key != key {
		body, err := render()
		if err != nil {
			return nil, err
		}
		p.raw, p.compressed, p.key = body, nil, key
	}
	if !compress {
		return p.raw, nil
	}
	if p.compressed == nil {
		data, err := gzipBody(&pageWriters, p.raw)
		if err != nil {
			return nil, err
		}
		p.compressed = data
	}
	return p.compressed, nil
}

func (p *pageSlot) serve(w http.ResponseWriter, r *http.Request, key pageKey, render func() ([]byte, error)) {
	compressed := wantsGzip(r.Header)
	data, err := p.body(key, compressed, render)
	if err != nil {
		http.Error(w, "页面生成失败", 500)
		return
	}
	// The caller controls caching. HTML stays no-store, only static assets opt in.
	w.Header().Add("Vary", "Accept-Encoding")
	writeBody(w, data, compressed)
}

var skyStyle = assembleUI("/*ui/sky.css*/")

func (a *App) serveHubPage(w http.ResponseWriter, r *http.Request, isolated bool) {
	hubHeaders(w, isolated)
	slot := &a.pages.hub
	if isolated {
		slot = &a.pages.isolated
	}
	site, key := a.sitePage(!isolated)
	// A browser-side public IP lookup is explicit and unavailable to isolated workspaces.
	if !isolated && site.Widgets.Network {
		w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; connect-src 'self' https://ipinfo.io/json")
	}
	slot.serve(w, r, key, func() ([]byte, error) {
		if isolated {
			return []byte(site.hubPage(true)), nil
		}
		shell := hubScript.shell
		// Start the enabled day strip alongside the core script and config.
		// Disabled widgets must cost no additional request.
		v := site.Widgets
		if v.Weather && v.WeatherScene {
			// Keep an enabled scene in the first paint, even before the UI runs.
			const tag = `<style id="skyStyle">`
			shell = strings.Replace(shell, tag, tag+skyStyle, 1)
		}
		if v.Calendar || v.Weather || v.Trends || v.Costs || v.Network {
			part := hubModules["widget"]
			preload := `<link rel="preload" as="script" href="` + part.path + `" integrity="` + part.integrity + `">`
			shell = strings.Replace(shell, "<style>", preload+"<style>", 1)
		}
		return []byte(site.brandHub(shell, key.sky)), nil
	})
}
