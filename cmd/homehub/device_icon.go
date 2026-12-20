package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Restrict discovery to declared icon links on this device. Never send
// browser cookies, credentials or an internal address to an icon service.
func declaredIcons(page []byte, base *url.URL) []string {
	z := html.NewTokenizer(bytes.NewReader(page))
	var result []string
	for len(result) < 4 {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		if t.Data == "body" {
			break
		}
		if t.Data != "link" {
			continue
		}
		var href, rel string
		for _, a := range t.Attr {
			switch a.Key {
			case "href":
				href = a.Val
			case "rel":
				rel = " " + strings.ToLower(a.Val) + " "
			}
		}
		if !strings.Contains(rel, " icon ") && !strings.Contains(rel, " apple-touch-icon ") {
			continue
		}
		u, e := base.Parse(href)
		if e != nil || u.User != nil || u.Host != base.Host || u.Scheme != base.Scheme || strings.ContainsAny(href, "\\\r\n") {
			continue
		}
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".ico", ".png", ".gif", ".jpg", ".jpeg", ".webp":
			result = append(result, u.String())
		}
	}
	return result
}

func deviceImage(ctx context.Context, s Service, tr *http.Transport) []byte {
	base, e := url.Parse(s.URL)
	if e != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := http.Client{Transport: tr, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 || next.URL.User != nil || next.URL.Host != base.Host || next.URL.Scheme != base.Scheme {
			return http.ErrUseLastResponse
		}
		next.Header.Del("Referer")
		return nil
	}}
	read := func(target string, page bool) ([]byte, *url.URL) {
		req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
		if e != nil {
			return nil, nil
		}
		resp, e := client.Do(req)
		if e != nil {
			return nil, nil
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, nil
		}
		data, e := io.ReadAll(io.LimitReader(resp.Body, iconLimit+1))
		if e != nil {
			return nil, nil
		}
		if page || len(data) <= iconLimit && imageType(data) != "" {
			return data, resp.Request.URL
		}
		return nil, nil
	}
	root := base.Scheme + "://" + base.Host + "/favicon.ico"
	if icon, _ := read(root, false); icon != nil {
		return icon
	}
	body, u := read(s.URL, true)
	if u == nil {
		return nil
	}
	for _, target := range declaredIcons(body, u) {
		if target == root {
			continue
		}
		if icon, _ := read(target, false); icon != nil {
			return icon
		}
	}
	return nil
}

func (a *App) deviceIconKey(s Service) string {
	return "dev-" + a.sign("device-icon/v1\x00"+string(fillBinding(s)))
}

func (a *App) deviceIcon(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/device-icon/")
	if r.Method != "GET" || !idRE.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	a.mu.RLock()
	var s Service
	for _, d := range a.services {
		if d.ID == id {
			s = d
			break
		}
	}
	a.mu.RUnlock()
	if s.ID == "" || validate([]Service{s}) != nil {
		http.NotFound(w, r)
		return
	}
	key := a.deviceIconKey(s)
	a.cachedIcon(w, r, key, func(ctx context.Context) []byte {
		tr := a.transportFor(s).Clone()
		tr.DisableKeepAlives = true
		tr.MaxResponseHeaderBytes = 65536
		return deviceImage(ctx, s, tr)
	})
}
