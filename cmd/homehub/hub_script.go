package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
)

// Extract only the static script, before any branding or device substitutions.
// Native workspaces and credential-bearing POST replies keep their inline script.
type hubBundle struct {
	path, shell string
	source      []byte
	cache       pageSlot
}

var hubScript, adminScript, probeScript = newHubBundle(index)

func bundleFor(script string) *hubBundle {
	digest := sha256.Sum256([]byte(script))
	return &hubBundle{path: "/api/ui/" + hex.EncodeToString(digest[:]) + ".js", source: []byte(script)}
}

func (b *hubBundle) integrity() string {
	digest := sha256.Sum256(b.source)
	return "sha256-" + base64.StdEncoding.EncodeToString(digest[:])
}

// Keep the above-the-fold layout in the shell. Ship the remaining styles
// with the existing immutable bundles so there is no extra network round trip.
// Preserve each style's position in the cascade, including on first load.
func bundleStyle(shell *string, id string) string {
	tag := `<style id="` + id + `">`
	head, tail, start := strings.Cut(*shell, tag)
	css, rest, end := strings.Cut(tail, "</style>")
	if !start || !end || css == "" || strings.Contains(css, "/*hub-layout*/") {
		panic("invalid UI style " + id)
	}
	*shell = head + tag + "</style>" + rest
	return `document.getElementById("` + id + `").textContent=` + strconv.Quote(css) + ";\n"
}

// Only compile explicitly marked, static markup from the embedded source.
// No user-provided data, logos or page substitutions enter these fragments.
// Keep the original inline form for prefill posts and isolated workspaces.
func adminFragments(shell *string) string {
	var setup, page strings.Builder
	rest := *shell
	for i := 0; ; i++ {
		head, tail, ok := strings.Cut(rest, "<!--admin-fragment-->")
		page.WriteString(head)
		if !ok {
			break
		}
		content, after, end := strings.Cut(tail, "<!--/admin-fragment-->")
		if !end || strings.Contains(content, "<!--") || strings.Contains(content, "<script") || strings.Contains(content, "{{") {
			panic("invalid admin fragment")
		}
		id := "adminFragment" + strconv.Itoa(i)
		page.WriteString(`<template id="` + id + `"></template>`)
		setup.WriteString(`document.getElementById("` + id + `").outerHTML=` + strconv.Quote(content) + ";\n")
		rest = after
	}
	*shell = page.String()
	return setup.String()
}

func newHubBundle(page string) (*hubBundle, *hubBundle, *hubBundle) {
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
	core, tail, ok = strings.Cut(core, "/*probe-start*/")
	probe, rest, end := strings.Cut(tail, "/*probe-end*/")
	if !ok || !end || probe == "" || strings.TrimSpace(rest) != "" {
		panic("missing connection test UI script")
	}
	report := bundleFor(bundleStyle(&before, "probeStyle") + probe)
	settingsCSS := bundleStyle(&before, "adminStyle")
	widgetsCSS := bundleStyle(&before, "widgetStyle")
	toolsCSS := bundleStyle(&before, "toolStyle")
	forms := adminFragments(&before)
	hub := bundleFor(widgetsCSS + toolsCSS + core + boot)
	settings := bundleFor(settingsCSS + forms + admin)
	tag := `<script id="hubUI" defer src="` + hub.path + `" integrity="` + hub.integrity() + `" data-admin="` + settings.path + `" data-integrity="` + settings.integrity() + `" data-probe="` + report.path + `" data-probe-integrity="` + report.integrity() + `" onerror="addEventListener('DOMContentLoaded',()=>document.getElementById('hubLoadError').hidden=false,{once:true})"></script>`
	fallback := `<p hidden id="hubLoadError" role="alert">页面资源加载失败，<a href="/hub">重新加载</a></p>`
	// Discover the deferred script before the inline CSS, right after the
	// wallpaper hint and early config fetch.
	shell := strings.Replace(before+fallback+after, "<style>", tag+"<style>", 1)
	hub.shell = shell
	return hub, settings, report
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
