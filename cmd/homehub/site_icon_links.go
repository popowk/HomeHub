package main

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"
)

// Use only the origin, never the bookmark's path, query or fragment. Private
// bookmarks don't use page discovery or third-party fallback.
func pageIcons(ctx context.Context, client *http.Client, root string) []string {
	req, err := http.NewRequestWithContext(ctx, "GET", root, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != 200 || kind != "text/html" && kind != "application/xhtml+xml" {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if err != nil {
		return nil
	}
	targets, _ := iconLinks(body, resp.Request.URL, true)
	return targets
}

func discoverIcon(ctx context.Context, client *http.Client, u *url.URL, public bool) []byte {
	root := u.Scheme + "://" + u.Host + "/"
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	seen := map[string]bool{}
	get := func(target string) []byte {
		if seen[target] {
			return nil
		}
		seen[target] = true
		req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
		if err != nil {
			return nil
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, iconLimit+1))
		if err != nil {
			return nil
		}
		safe, _ := safeIcon(data, false)
		return safe
	}
	if data := get(root + "favicon.ico"); len(data) > 0 || !public {
		return data
	}
	for _, target := range pageIcons(ctx, client, root) {
		if data := get(target); len(data) > 0 {
			return data
		}
	}
	return get("https://t0.gstatic.cn/faviconV2?client=SOCIAL&type=FAVICON&size=48&url=" + url.QueryEscape(u.Hostname()))
}
