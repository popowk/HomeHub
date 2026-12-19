package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/net/html"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

//go:embed bookmarks.json
var initialBookmarks []byte

//go:embed navigation.html
var navigationHTML string

var navigationPage = template.Must(template.New("navigation").Parse(navigationHTML))

type bookmark struct {
	Group string `json:"group"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

type bookmarkSection struct {
	Name  string
	Items []bookmark
}

func (b bookmark) Domain() string {
	u, _ := url.Parse(b.URL)
	return strings.TrimPrefix(u.Hostname(), "www.")
}
func (b bookmark) Initial() string { return strings.ToUpper(string([]rune(b.Title)[0])) }

func (a *App) dataPath(file string) string { return filepath.Join(filepath.Dir(a.file), file) }

// Always publish a complete file, never a partially written settings update.
func writePrivate(path string, content []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(content); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func decodeSettings(r io.Reader, dst any) bool {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil && d.Decode(new(any)) == io.EOF
}

func publicLink(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 4096 || strings.ContainsAny(raw, "\\ \t\r\n") || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !strings.Contains(host, ".") || strings.ContainsAny(host, ":%") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip, e := netip.ParseAddr(host); e == nil {
		return publicIPv4(ip)
	}
	// Exclude numeric shorthand hosts interpreted as IPs by browsers.
	last := host[strings.LastIndexByte(host, '.')+1:]
	return strings.IndexFunc(last, unicode.IsLetter) >= 0 && !strings.HasPrefix(last, "0x")
}

func parseBookmarks(r io.Reader) ([]bookmark, error) {
	var items []bookmark
	bad := errors.New("invalid bookmarks")
	if !decodeSettings(r, &items) || items == nil || len(items) > 1500 {
		return nil, bad
	}
	seen := map[string]bool{}
	for i := range items {
		b := &items[i]
		b.Title = strings.TrimSpace(b.Title)
		b.Group = strings.TrimSpace(b.Group)
		if b.Group == "" || b.Title == "" || len(b.Title) > 1024 || len(b.Group) > 128 || strings.IndexFunc(b.Title+b.Group, unicode.IsControl) >= 0 || !publicLink(b.URL) || seen[b.URL] {
			return nil, bad
		}
		seen[b.URL] = true
	}
	return items, nil
}

func (a *App) bookmarks() ([]bookmark, string, error) {
	raw, e := os.ReadFile(a.dataPath("bookmarks.json"))
	if os.IsNotExist(e) {
		raw = initialBookmarks
	} else if e != nil {
		return nil, "", e
	}
	digest := sha256.Sum256(raw)
	items, e := parseBookmarks(bytes.NewReader(raw))
	return items, hex.EncodeToString(digest[:]), e
}

func (a *App) navigation(w http.ResponseWriter, signed bool) {
	items, _, err := a.bookmarks()
	if err != nil {
		http.Error(w, "书签配置读取失败，请检查 bookmarks.json", 500)
		return
	}
	var groups []bookmarkSection
	byName := map[string]int{}
	for _, b := range items {
		i, ok := byName[b.Group]
		if !ok {
			i = len(groups)
			byName[b.Group] = i
			groups = append(groups, bookmarkSection{Name: b.Group})
		}
		groups[i].Items = append(groups[i].Items, b)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src https://t0.gstatic.cn; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	_ = navigationPage.Execute(w, struct {
		Signed bool
		Groups []bookmarkSection
	}{signed, groups})
}

func (a *App) editBookmarks(w http.ResponseWriter, r *http.Request) {
	a.bookMu.Lock()
	defer a.bookMu.Unlock()
	items, rev, e := a.bookmarks()
	if e != nil {
		http.Error(w, "无法读取书签", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case "GET":
		json.NewEncoder(w).Encode(map[string]any{"items": items, "revision": rev})
	case "POST":
		if r.Header.Get("If-Match") != rev {
			http.Error(w, "书签已更新，请重新打开设置", 409)
			return
		}
		updated, e := parseBookmarks(http.MaxBytesReader(w, r.Body, 2<<20))
		if e != nil {
			http.Error(w, "请检查分类、标题和网址，避免重复或内网地址", 400)
			return
		}
		raw, _ := json.Marshal(updated)
		if len(raw) > 2<<20 {
			http.Error(w, "书签过多", 413)
			return
		}
		if writePrivate(a.dataPath("bookmarks.json"), raw) != nil {
			http.Error(w, "书签保存失败", 500)
			return
		}
		io.WriteString(w, "{}")
	default:
		http.Error(w, "Method not allowed", 405)
	}
}

var reservedIPv4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func publicIPv4(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range reservedIPv4 {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

var errTitle = errors.New("no public HTML title")

func titleTarget(u *url.URL) bool {
	return publicLink(u.String()) && (u.Port() == "" || u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80")
}

// Resolve at dial time and connect only to a checked literal address, including redirects.
func titleDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil || (port != "80" && port != "443") {
		return nil, errTitle
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if e != nil || len(ips) == 0 {
		return nil, errTitle
	}
	for _, ip := range ips {
		if !publicIPv4(ip.Unmap()) {
			return nil, errTitle
		}
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	return d.DialContext(ctx, "tcp4", net.JoinHostPort(ips[0].Unmap().String(), port))
}

func readPageTitle(body io.Reader) string {
	z := html.NewTokenizer(io.LimitReader(body, 256<<10))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "body":
				return ""
			case "title":
				if z.Next() != html.TextToken {
					return ""
				}
				s := strings.Join(strings.Fields(string(z.Text())), " ")
				if z.Next() != html.EndTagToken || strings.ContainsRune(s, '\uFFFD') || strings.IndexFunc(s, unicode.IsControl) >= 0 {
					return ""
				}
				t := []rune(s)
				if len(t) > 160 {
					t = t[:160]
				}
				return string(t)
			}
		}
	}
}

var titleSlots = make(chan struct{}, 4)

func (a *App) bookmarkTitle(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", 405)
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if !decodeSettings(http.MaxBytesReader(w, r.Body, 8192), &in) || !publicLink(in.URL) {
		http.Error(w, "需要公开网址", 400)
		return
	}
	req, e := http.NewRequestWithContext(r.Context(), "GET", in.URL, nil)
	if e != nil || !titleTarget(req.URL) {
		http.Error(w, "仅支持标准网页端口", 400)
		return
	}
	select {
	case titleSlots <- struct{}{}:
		defer func() { <-titleSlots }()
	default:
		http.Error(w, "稍后再试", 429)
		return
	}
	tr := &http.Transport{DialContext: titleDial, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768}
	client := http.Client{Transport: tr, Timeout: 6 * time.Second, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 4 || !titleTarget(next.URL) || via[len(via)-1].URL.Scheme == "https" && next.URL.Scheme != "https" {
			return errTitle
		}
		next.Header.Del("Referer")
		return nil
	}}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, e := client.Do(req)
	title := ""
	if e == nil {
		defer resp.Body.Close()
		kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if resp.StatusCode == 200 && (kind == "text/html" || kind == "application/xhtml+xml") {
			title = readPageTitle(resp.Body)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"title": title})
}
