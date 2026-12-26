package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Only cache rendered HTML whose complete inputs are represented here.
// No cookies, requests, login forms, device prefill or proxy responses.
type pageKey struct {
	site     [32]byte
	revision string
}
type pageSlot struct {
	mu              sync.Mutex
	key             pageKey
	raw, compressed []byte
}
type pageCache struct {
	guest, member, hub, isolated pageSlot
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
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write(p.raw); err != nil {
			return nil, err
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
		p.compressed = buf.Bytes()
	}
	return p.compressed, nil
}

func (p *pageSlot) serve(w http.ResponseWriter, r *http.Request, site []byte, revision string, render func() ([]byte, error)) {
	compressed := wantsGzip(r.Header)
	data, err := p.body(pageKey{sha256.Sum256(site), revision}, compressed, render)
	if err != nil {
		http.Error(w, "页面生成失败", 500)
		return
	}
	// The caller controls caching. HTML stays no-store, only static assets opt in.
	w.Header().Add("Vary", "Accept-Encoding")
	if compressed {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

func (a *App) serveHubPage(w http.ResponseWriter, r *http.Request, isolated bool) {
	hubHeaders(w, isolated)
	slot := &a.pages.hub
	if isolated {
		slot = &a.pages.isolated
	}
	raw := a.siteBytes()
	// A browser-side public IP lookup is explicit and unavailable to isolated workspaces.
	if !isolated && bytes.Contains(raw, []byte(`"network":true`)) {
		w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; connect-src 'self' https://ipinfo.io/json")
	}
	slot.serve(w, r, raw, "", func() ([]byte, error) {
		site := parseSite(raw)
		if isolated {
			return []byte(site.hubPage(true)), nil
		}
		return []byte(site.brandHub(hubScript.shell)), nil
	})
}
