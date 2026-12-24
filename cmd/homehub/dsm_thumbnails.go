package main

import (
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// DSM emits untagged image URLs in dynamic markup. This narrow fast path runs
// only AFTER checking the session and the signed same-origin NAS referer.
func dsmPackageImage(r *http.Request, id, raw string) bool {
	if id != "nas" || r.Method != http.MethodGet || r.URL.Path != dsmListCGI || r.URL.RawPath != "" ||
		len(raw) > 8192 || r.Header.Get("Upgrade") != "" || r.Header.Get("Range") != "" ||
		r.Header.Get("Sec-Fetch-User") != "" || len(r.Header.Values("Referer")) != 1 ||
		r.Header.Get("Sec-Fetch-Dest") != "image" || r.Header.Get("Sec-Fetch-Site") != "same-origin" ||
		r.Header.Get("Sec-Fetch-Mode") != "no-cors" {
		return false
	}
	q, err := url.ParseQuery(raw)
	if err != nil || q.Get("method") != "get" || q.Get("name") == "" || q.Get("SynoToken") == "" {
		return false
	}
	switch q.Get("api") {
	case "SYNO.Core.Package.Thumb", "SYNO.Core.Package.Thumb.Server":
	default:
		return false
	}
	for k, v := range q {
		if len(v) != 1 {
			return false
		}
		switch k {
		case "api", "method", "version", "name", "size", "SynoToken", "ver", "link", "bls":
		default:
			return false
		}
	}
	return true
}

// Keep reuse private to the browser and vary by both sessions and document.
// A different cookie, device route or non-image request must miss. Never
// extend an upstream lifetime or cache redirects, errors, API data or cookies.
func cacheDSMThumbnail(w http.ResponseWriter, resp *http.Response) bool {
	h := resp.Header
	if resp.StatusCode != http.StatusOK || len(h.Values("Set-Cookie")) != 0 || h.Get("Content-Range") != "" ||
		h.Get("Content-Disposition") != "" || h.Get("Pragma") != "" || h.Get("Expires") != "" && h.Get("Cache-Control") == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		return false
	}
	switch mt {
	case "image/png", "image/jpeg", "image/webp", "image/gif", "image/avif":
	default:
		return false
	}
	for _, line := range h.Values("Cache-Control") {
		for _, part := range strings.Split(line, ",") {
			key, value, _ := strings.Cut(strings.ToLower(strings.TrimSpace(part)), "=")
			switch key {
			case "private", "public", "immutable", "must-revalidate":
			case "max-age":
				if seconds, err := strconv.Atoi(value); err != nil || seconds < 60 {
					return false
				}
			default:
				return false
			}
		}
	}
	w.Header().Del("Cache-Control")
	h.Set("Cache-Control", "private, max-age=60, must-revalidate")
	h.Add("Vary", "Cookie, Referer, Sec-Fetch-Dest, Sec-Fetch-Mode, Sec-Fetch-Site")
	return true
}
