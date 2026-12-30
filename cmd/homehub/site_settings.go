package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type pageLayout struct {
	Width   int `json:"width"`
	Card    int `json:"card"`
	Columns int `json:"columns,omitempty"`
}

func (v pageLayout) valid(nav bool) bool {
	if v.Columns < 0 || v.Columns > 12 || v.Width < 60 || v.Width > 100 || v.Width%5 != 0 {
		return false
	}
	if nav {
		return v.Card >= 144 && v.Card <= 320 && v.Card%8 == 0
	}
	return v.Card >= 200 && v.Card <= 380 && v.Card%10 == 0
}

type siteSettings struct {
	Look        siteLook       `json:"look"`
	Day         []byte         `json:"day,omitempty"`
	Night       []byte         `json:"night,omitempty"`
	Costs       []subscription `json:"subscriptions,omitempty"`
	Widgets     widgetSettings `json:"widgets"`
	Nav         pageLayout     `json:"nav"`
	Hub         pageLayout     `json:"hub"`
	Title       string         `json:"title"`
	HubTitle    string         `json:"hubTitle"`
	Subtitle    string         `json:"subtitle"`
	Keywords    string         `json:"keywords"`
	Description string         `json:"description"`
	Footer      string         `json:"footer"`
	Logo        []byte         `json:"logo,omitempty"`
}

func (a *App) siteBytes() []byte {
	raw, err := os.ReadFile(a.dataPath("site.json"))
	if err != nil {
		return nil
	}
	return raw
}

func (a *App) site() siteSettings {
	s, _ := a.readSite()
	return s
}

func parseSite(raw []byte) siteSettings {
	var s siteSettings
	if json.Unmarshal(raw, &s) != nil {
		s = siteSettings{Title: "我的导航", HubTitle: "我的书签"}
	}
	return s.withLayoutDefaults()
}

func (s siteSettings) withLayoutDefaults() siteSettings {
	if !s.Nav.valid(true) {
		s.Nav = pageLayout{Width: 100, Card: 208}
	}
	if !s.Hub.valid(false) {
		s.Hub = pageLayout{Width: 100, Card: 240}
	}
	return s
}

// Save only the page being edited. A stale tab cannot reset the other page or replace the logo.
func (a *App) layoutAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if !a.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		w.WriteHeader(403)
		return
	}
	var in struct {
		Page string `json:"page"`
		pageLayout
	}
	if !decodeSettings(http.MaxBytesReader(w, r.Body, 1024), &in) || (in.Page != "nav" && in.Page != "hub") || !in.valid(in.Page == "nav") {
		w.WriteHeader(400)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	site := a.site()
	if in.Page == "nav" {
		site.Nav = in.pageLayout
	} else {
		site.Hub = in.pageLayout
	}
	raw, err := json.Marshal(site)
	if err != nil || a.saveSection("site", raw) != nil {
		http.Error(w, "布局保存失败", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(in.pageLayout)
}

// Render the first paint before the configuration request completes.
func (site siteSettings) hubPage(isolated bool) string {
	page := index
	if isolated {
		page = isolatedIndex
	}
	return site.brandHub(page, "")
}

func (site siteSettings) brandHub(page, sky string) string {
	logo, fallback := "hidden", ""
	if len(site.Logo) > 0 {
		logo = `src="` + site.LogoPath() + `"`
		fallback = "hidden"
	}
	layout := fmt.Sprintf("--hub-width:%d%%;--card-width:%dpx;", site.Hub.Width, site.Hub.Card)
	if site.Hub.Columns > 0 {
		layout += fmt.Sprintf("--hub-tracks:repeat(%d,minmax(0,1fr));", site.Hub.Columns)
	}
	attrs := fmt.Sprintf(`<body data-compact="%t" data-sky-hint="%s">`, site.Look.MinimalHub, html.EscapeString(sky))
	look := fmt.Sprintf(`data-day="%s" data-night="%s" data-blur="%d" data-opacity="%d"`, site.DayKey(), site.NightKey(), site.Look.Blur, site.Look.Opacity)
	return strings.NewReplacer("data-wallpaper-settings", look, "<body>", attrs, "/*hub-layout*/", layout, "<!--brand-title-->", html.EscapeString(site.HubTitle), `data-site-image hidden`, logo, "data-default-mark", fallback).Replace(page)
}

func (s siteSettings) summary() map[string]any {
	return map[string]any{"look": s.Look, "dayKey": s.DayKey(), "nightKey": s.NightKey(), "widgets": s.Widgets, "nav": s.Nav, "hub": s.Hub, "title": s.Title, "hubTitle": s.HubTitle, "subtitle": s.Subtitle, "keywords": s.Keywords, "description": s.Description, "footer": s.Footer, "hasLogo": len(s.Logo) > 0}
}
func logoVersion(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:16])
}

func (s siteSettings) LogoPath() string { return "/site-logo?v=" + logoVersion(s.Logo) }

func (a *App) siteLogo(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	blob := a.site().Logo
	if len(blob) == 0 {
		w.WriteHeader(204)
		return
	}
	if r.URL.Query().Get("v") == logoVersion(blob) {
		w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	}
	sendIcon(w, blob)
}

const logoLimit = 200 << 10

// Import once, without giving the remote site the visitor's IP or cookies.
func importLogo(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || !titleTarget(u) {
		return nil, errTitle
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, err
	}
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: titleDial, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errTitle
	}
	return io.ReadAll(io.LimitReader(resp.Body, logoLimit+1))
}

func validLogo(data []byte) bool {
	if len(data) == 0 || len(data) > logoLimit {
		return false
	}
	if imageType(data) == "image/x-icon" || imageType(data) == "image/vnd.microsoft.icon" {
		return validSiteICO(data)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return false
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return err == nil
}

func (s siteSettings) validText() bool {
	valid := func(v string, n int) bool {
		return utf8.RuneCountInString(v) <= n && strings.IndexFunc(v, unicode.IsControl) < 0
	}
	return s.Look.valid() && validBackground(s.Day) && validBackground(s.Night) && validSubscriptions(s.Costs) && s.Widgets.valid() && !(s.Title == "" || s.HubTitle == "" || !valid(s.Title, 60) || !valid(s.HubTitle, 60) || !valid(s.Subtitle, 96) || !valid(s.Keywords, 256) || !valid(s.Description, 512) || !valid(s.Footer, 256))
}
func (a *App) siteSettingsAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(a.site().summary())
	case "POST":
		var in struct {
			siteSettings
			Look       *siteLook       `json:"look"`
			Widgets    *widgetSettings `json:"widgets"`
			LogoURL    string          `json:"logoURL"`
			RemoveLogo bool            `json:"removeLogo"`
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || !decodeSettings(http.MaxBytesReader(w, r.Body, 1536<<10), &in) {
			http.Error(w, "设置格式无效", 400)
			return
		}
		s := in.siteSettings
		if in.Look != nil {
			s.Look = *in.Look
		}
		if in.Widgets != nil {
			s.Widgets = *in.Widgets
		}
		s.Title = strings.TrimSpace(s.Title)
		s.HubTitle = strings.TrimSpace(s.HubTitle)
		if !s.validText() {
			http.Error(w, "请检查标题和文本长度", 400)
			return
		}
		if in.LogoURL != "" {
			logo, err := importLogo(r.Context(), in.LogoURL)
			if err != nil {
				http.Error(w, "无法获取图片，请上传本地文件", 400)
				return
			}
			s.Logo = logo
		}
		if in.RemoveLogo {
			s.Logo = nil
		} else if in.LogoURL != "" || s.Logo != nil {
			if !validLogo(s.Logo) {
				http.Error(w, "请选择 200 KB 以内的 PNG、JPG、GIF 或 ICO 图片，尺寸不超过 2048 像素", 400)
				return
			}
		}
		a.configMu.Lock()
		defer a.configMu.Unlock()
		prev := a.site()
		s.Costs = prev.Costs
		if in.Look == nil {
			s.Look = prev.Look
		}
		if s.Day == nil {
			s.Day = prev.Day
		}
		if s.Night == nil {
			s.Night = prev.Night
		}
		if in.Widgets == nil {
			s.Widgets = prev.Widgets
		}
		s.Nav, s.Hub = prev.Nav, prev.Hub
		if !in.RemoveLogo && s.Logo == nil {
			s.Logo = prev.Logo
		}
		raw, err := json.Marshal(s)
		if err != nil || a.saveSection("site", raw) != nil {
			http.Error(w, "站点设置保存失败", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.summary())
	default:
		w.WriteHeader(405)
	}
}

// A saved private link is resolved only for the session that listed it.
// Re-check visibility at click time, even for a stale tab.
type hubLink struct {
	HasNote     bool   `json:"hasNote,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Key         string `json:"key"`
}
type hubSection struct {
	Icon  string `json:"Icon,omitempty"`
	Name  string
	Items []hubLink
}

func (a *App) privateLinkKey(cookie, target string) string {
	return a.sign("private-link/v1\x00" + cookie + "\x00" + target)[:32]
}

// The snapshot is replaced on any catalog change. Keep at most eight
// session indices per snapshot and never retain raw cookie values.
type privateIndex struct {
	session  [32]byte
	catalog  bookmarkCatalog
	sections []hubSection
	byRef    map[string]int
	targets  cardTargets
}

func (a *App) privateLinks(r *http.Request) (*privateIndex, error) {
	snap, err := a.readCatalog()
	if err != nil {
		return nil, err
	}
	return a.indexFor(r, snap)
}

func (a *App) indexFor(r *http.Request, snap *catalogSnapshot) (*privateIndex, error) {
	cookie, err := r.Cookie(requestSessionCookie(r))
	if err != nil {
		return nil, err
	}
	session := sha256.Sum256([]byte(cookie.Value))
	snap.linksMu.Lock()
	defer snap.linksMu.Unlock()
	for _, index := range snap.links {
		if index.session == session {
			return index, nil
		}
	}

	// Notes, redirects and card bindings share the same visibility decision.
	c := snap.catalog
	index := &privateIndex{session: session, catalog: c, sections: []hubSection{}, byRef: make(map[string]int), targets: newTargets()}
	for _, g := range c.Groups {
		section := hubSection{Name: g.Name, Icon: g.Icon}
		for _, i := range snap.members[g.Name] {
			b := c.Items[i]
			var ref string
			if g.Hub {
				key := a.privateLinkKey(cookie.Value, b.URL)
				ref = "b:" + key
				index.targets.allowLocal(b.URL)
				section.Items = append(section.Items, hubLink{Title: b.Title, Description: b.Description, Key: key, HasNote: b.Note != ""})
			} else {
				ref = b.NavRef()
			}
			index.targets.refs[b.URL] = ref
			index.byRef[ref] = i
		}
		if len(section.Items) > 0 {
			index.sections = append(index.sections, section)
		}
	}
	if len(snap.links) == 8 {
		copy(snap.links, snap.links[1:])
		snap.links = snap.links[:7]
	}
	snap.links = append(snap.links, index)
	return index, nil
}

// Only send navigation items already visible on the signed-in front page.
// The search text never leaves the browser.
func (a *App) quickSites(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	snap, err := a.readCatalog()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	sites := []bookmark{}
	for _, g := range snap.nav[true] {
		for _, b := range g.Items {
			b.Note = ""
			sites = append(sites, b)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sites)
}

func (a *App) hubLinks(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	index, err := a.privateLinks(r)
	if err != nil {
		if err == http.ErrNoCookie {
			w.WriteHeader(401)
		} else {
			http.Error(w, "书签读取失败", 500)
		}
		return
	}
	if r.URL.Path == "/api/direct-links" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(index.sections)
		return
	}
	prefix, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	i, ok := index.byRef["b:"+key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	b := index.catalog.Items[i]
	switch prefix {
	case "go":
		if dst := r.Header.Get("Sec-Fetch-Dest"); dst != "" && dst != "document" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Location", b.URL)
		w.WriteHeader(http.StatusFound)
	case "link-icon":
		a.cachedIcon(w, r, b.IconKey(), func(ctx context.Context) []byte { return fetchIcon(ctx, b, false) })
	default:
		http.NotFound(w, r)
	}
}
