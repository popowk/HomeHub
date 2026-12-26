package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
)

// Extract only the static script, before any branding or device substitutions.
// Native workspaces and credential-bearing POST replies keep their inline script.
type hubBundle struct {
	path, shell string
	source      []byte
	cache       pageSlot
}

var hubScript, adminScript = newHubBundle(index)

func bundleFor(script string) *hubBundle {
	digest := sha256.Sum256([]byte(script))
	return &hubBundle{path: "/api/ui/" + hex.EncodeToString(digest[:]) + ".js", source: []byte(script)}
}

func (b *hubBundle) integrity() string {
	digest := sha256.Sum256(b.source)
	return "sha256-" + base64.StdEncoding.EncodeToString(digest[:])
}

func newHubBundle(page string) (*hubBundle, *hubBundle) {
	before, tail, ok := strings.Cut(page, `<script id="hubUI">`)
	script, after, closed := strings.Cut(tail, "</script>")
	if !ok || !closed || script == "" {
		panic("missing hub UI script")
	}
	core, tail, ok := strings.Cut(script, "/*admin-start*/")
	admin, boot, end := strings.Cut(tail, "/*admin-end*/")
	if !ok || !end || admin == "" {
		panic("missing admin UI script")
	}
	hub, settings := bundleFor(core+boot), bundleFor(admin)
	tag := `<script id="hubUI" defer src="` + hub.path + `" integrity="` + hub.integrity() + `" data-admin="` + settings.path + `" data-integrity="` + settings.integrity() + `" onerror="addEventListener('DOMContentLoaded',()=>document.getElementById('hubLoadError').hidden=false,{once:true})"></script>`
	fallback := `<p hidden id="hubLoadError" role="alert">页面资源加载失败，<a href="/hub">重新加载</a></p>`
	shell := strings.Replace(before+fallback+after, "</head>", tag+"</head>", 1)
	hub.shell = shell
	return hub, settings
}

func (b *hubBundle) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	b.cache.serve(w, r, pageKey{}, func() ([]byte, error) { return b.source, nil })
}
