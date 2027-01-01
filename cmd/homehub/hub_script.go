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
	path, shell, integrity string
	source                 []byte
	cache                  pageSlot
}

var hubScript, hubModules = newHubBundle(index)

var hubAssets = func() map[string]*hubBundle {
	assets := map[string]*hubBundle{hubScript.path: hubScript}
	for _, part := range hubModules {
		assets[part.path] = part
	}
	return assets
}()

func bundleFor(script string) *hubBundle {
	src := []byte(script)
	digest := sha256.Sum256(src)
	return &hubBundle{source: src, path: "/api/ui/" + hex.EncodeToString(digest[:]) + ".js",
		integrity: "sha256-" + base64.StdEncoding.EncodeToString(digest[:])}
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
func bundleFragments(shell *string, name string) string {
	marker := name + "-fragment-->"
	var setup, page strings.Builder
	rest := *shell
	for i := 0; ; i++ {
		head, tail, ok := strings.Cut(rest, "<!--"+marker)
		page.WriteString(head)
		if !ok {
			break
		}
		content, after, end := strings.Cut(tail, "<!--/"+marker)
		if !end || strings.Contains(content, "<!--") || strings.Contains(content, "<script") || strings.Contains(content, "{{") {
			panic("invalid fragment for " + name)
		}
		id := name + "Fragment" + strconv.Itoa(i)
		page.WriteString(`<template id="` + id + `"></template>`)
		setup.WriteString(`document.getElementById("` + id + `").outerHTML=` + strconv.Quote(content) + ";\n")
		rest = after
	}
	*shell = page.String()
	return setup.String()
}

// The full template runs unchanged for native workspaces and prefill POSTs.
// The ordinary /hub shell only references static, authenticated modules.
func newHubBundle(page string) (*hubBundle, map[string]*hubBundle) {
	before, tail, ok := strings.Cut(page, `<script id="hubUI">`)
	script, after, closed := strings.Cut(tail, "</script>")
	if !ok || !closed || script == "" {
		panic("missing hub UI script")
	}
	parts := make(map[string]*hubBundle)
	var attrs strings.Builder
	add := func(name, source string) {
		part := bundleFor(source)
		parts[name] = part
		attrs.WriteString(` data-` + name + `="` + part.path + `" data-` + name + `-integrity="` + part.integrity + `"`)
	}
	// The live preview can enable a scene without reloading the page.
	add("sky", bundleStyle(&before, "skyStyle"))
	for _, name := range []string{"access", "search", "tools", "widget", "cards", "probe", "admin"} {
		head, tail, start := strings.Cut(script, "/*"+name+"-start*/")
		js, rest, end := strings.Cut(tail, "/*"+name+"-end*/")
		if !start || !end || js == "" {
			panic("missing UI module " + name)
		}
		script = head + rest
		var css string
		if strings.Contains(before, `<style id="`+name+`Style">`) {
			css = bundleStyle(&before, name+"Style")
		}
		add(name, css+bundleFragments(&before, name)+js)
	}
	hub := bundleFor(bundleStyle(&before, "toolStyle") + script)
	tag := `<script id="hubUI" defer src="` + hub.path + `" integrity="` + hub.integrity + `"` + attrs.String() + ` onerror="addEventListener('DOMContentLoaded',()=>document.getElementById('hubLoadError').hidden=false,{once:true})"></script>`
	fallback := `<p hidden id="hubLoadError" role="alert">页面资源加载失败，<a href="/hub">重新加载</a></p>`
	// Discover the deferred script before the inline CSS, right after the
	// wallpaper hint and early config fetch.
	shell := strings.Replace(before+fallback+after, "<style>", tag+"<style>", 1)
	hub.shell = shell
	return hub, parts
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
