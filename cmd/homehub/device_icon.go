package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Restrict discovery to declared icon links on this device. Never send
// browser cookies, credentials or an internal address to an icon service.
func declaredIcons(page []byte, base *url.URL) ([]string, bool) {
	var luci bool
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
		// OpenWrt's root document redirects to the LuCI login page via HTML.
		// Only follow this fixed destination, once, never arbitrary refresh URLs.
		if t.Data == "meta" && base.Path == "/" {
			var refresh, login bool
			for _, a := range t.Attr {
				if a.Key == "http-equiv" {
					refresh = strings.EqualFold(a.Val, "refresh")
				}
				if a.Key == "content" {
					v := strings.ToLower(strings.ReplaceAll(a.Val, " ", ""))
					login = v == "0;url=cgi-bin/luci/" || v == "0;url=/cgi-bin/luci/"
				}
			}
			luci = luci || refresh && login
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
		case ".ico", ".png", ".gif", ".jpg", ".jpeg", ".webp", ".svg":
			result = append(result, u.String())
		}
	}
	return result, luci
}

func deviceImage(ctx context.Context, s Service, tr http.RoundTripper) []byte {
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
		if resp.StatusCode != 200 && !(page && (resp.StatusCode == 403 || resp.StatusCode == 401)) {
			return nil, nil
		}
		data, e := io.ReadAll(io.LimitReader(resp.Body, iconLimit+1))
		if e != nil {
			return nil, nil
		}
		if page || len(data) <= iconLimit && imageType(data) != "" {
			return data, resp.Request.URL
		}
		if len(data) <= iconLimit && strings.HasSuffix(strings.ToLower(resp.Request.URL.Path), ".svg") {
			return deviceVector(data), resp.Request.URL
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
	targets, luci := declaredIcons(body, u)
	if len(targets) == 0 && luci {
		body, u = read(base.Scheme+"://"+base.Host+"/cgi-bin/luci/", true)
		if u != nil {
			targets, _ = declaredIcons(body, u)
		}
	}
	for _, target := range targets {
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
	// A local copy also works for panels that protect all static assets.
	file := a.dataPath("device-icons/" + s.ID + ".ico")
	if fi, err := os.Lstat(file); err == nil && fi.Mode().IsRegular() && fi.Size() <= iconLimit {
		if data, err := os.ReadFile(file); err == nil && imageType(data) != "" {
			sendIcon(w, data)
			return
		}
	}
	key := a.deviceIconKey(s)
	a.cachedIcon(w, r, key, func(ctx context.Context) []byte {
		tr := a.transportFor(s).Clone()
		tr.DisableKeepAlives = true
		tr.MaxResponseHeaderBytes = 65536
		return deviceImage(ctx, s, tr)
	})
}

// Rebuild simple SVGs from geometry only. Never serve the original markup,
// CSS, URL references, animation, event attributes or embedded content.
type deviceGlyph struct {
	XMLName xml.Name `xml:"http://www.w3.org/2000/svg svg"`
	Box     string   `xml:"viewBox,attr"`
	Paths   []struct {
		D      string `xml:"d,attr"`
		Fill   string `xml:"fill,attr,omitempty"`
		Rule   string `xml:"fill-rule,attr,omitempty"`
		Stroke string `xml:"stroke,attr,omitempty"`
		Width  string `xml:"stroke-width,attr,omitempty"`
		Join   string `xml:"stroke-linejoin,attr,omitempty"`
	} `xml:"path"`
}

var (
	boxValue   = regexp.MustCompile(`^[-+0-9.eE, ]{1,96}$`)
	pathValue  = regexp.MustCompile(`^[Mm][-+0-9.,\sMmLlHhVvZzCcSsQqTtAaEe]+$`)
	paintValue = regexp.MustCompile(`^(|none|currentColor|black|white|#[0-9a-fA-F]{3,8})$`)
)

func deviceVector(raw []byte) []byte {
	var g deviceGlyph
	if len(raw) > iconLimit || xml.Unmarshal(raw, &g) != nil || !boxValue.MatchString(g.Box) || len(g.Paths) < 1 || len(g.Paths) > 256 {
		return nil
	}
	for _, p := range g.Paths {
		if !pathValue.MatchString(p.D) || !paintValue.MatchString(p.Fill) || !paintValue.MatchString(p.Stroke) ||
			(p.Width != "" && !boxValue.MatchString(p.Width)) ||
			(p.Rule != "" && p.Rule != "evenodd" && p.Rule != "nonzero") ||
			(p.Join != "" && p.Join != "round" && p.Join != "miter" && p.Join != "bevel") {
			return nil
		}
	}
	out, err := xml.Marshal(g)
	if err != nil || len(out) > iconLimit {
		return nil
	}
	return out
}
