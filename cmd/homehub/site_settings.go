package main

import (
	"bytes"
	"context"
	"encoding/json"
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

type siteSettings struct {
	Title       string `json:"title"`
	HubTitle    string `json:"hubTitle"`
	Subtitle    string `json:"subtitle"`
	Keywords    string `json:"keywords"`
	Description string `json:"description"`
	Footer      string `json:"footer"`
	Logo        []byte `json:"logo,omitempty"`
}

func (a *App) site() siteSettings {
	var s siteSettings
	raw, err := os.ReadFile(a.dataPath("site.json"))
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return siteSettings{Title: "我的导航", HubTitle: "HomeHub"}
	}
	return s
}
func (s siteSettings) summary() map[string]any {
	return map[string]any{"title": s.Title, "hubTitle": s.HubTitle, "subtitle": s.Subtitle, "keywords": s.Keywords, "description": s.Description, "footer": s.Footer, "hasLogo": len(s.Logo) > 0}
}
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
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return false
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return err == nil
}

func (a *App) siteSettingsAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(a.site().summary())
	case "POST":
		var in struct {
			siteSettings
			LogoURL    string `json:"logoURL"`
			RemoveLogo bool   `json:"removeLogo"`
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || !decodeSettings(http.MaxBytesReader(w, r.Body, 300<<10), &in) {
			http.Error(w, "设置格式无效", 400)
			return
		}
		s := in.siteSettings
		s.Title = strings.TrimSpace(s.Title)
		s.HubTitle = strings.TrimSpace(s.HubTitle)
		valid := func(v string, n int) bool {
			return utf8.RuneCountInString(v) <= n && strings.IndexFunc(v, unicode.IsControl) < 0
		}
		if s.Title == "" || s.HubTitle == "" || !valid(s.Title, 60) || !valid(s.HubTitle, 60) || !valid(s.Subtitle, 96) || !valid(s.Keywords, 256) || !valid(s.Description, 512) || !valid(s.Footer, 256) {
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
				http.Error(w, "请选择 200 KB 以内的 PNG、JPG 或 GIF 图片，尺寸不超过 2048 像素", 400)
				return
			}
		}
		a.bookMu.Lock()
		defer a.bookMu.Unlock()
		if !in.RemoveLogo && s.Logo == nil {
			s.Logo = a.site().Logo
		}
		raw, err := json.Marshal(s)
		if err != nil || writePrivate(a.dataPath("site.json"), raw) != nil {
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
	Title       string `json:"title"`
	Description string `json:"description"`
	Key         string `json:"key"`
}
type hubSection struct {
	Name  string
	Items []hubLink
}

func (a *App) hubLinks(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	cookie, err := r.Cookie(requestSessionCookie(r))
	if err != nil {
		w.WriteHeader(401)
		return
	}
	catalog, _, err := a.bookmarks()
	if err != nil {
		http.Error(w, "书签读取失败", 500)
		return
	}
	list := r.URL.Path == "/api/direct-links"
	result := []hubSection{}
	for _, g := range catalog.sections(true, true) {
		section := hubSection{Name: g.Name}
		for _, b := range g.Items {
			key := a.sign("private-link/v1\x00" + cookie.Value + "\x00" + b.URL)[:32]
			if list {
				section.Items = append(section.Items, hubLink{b.Title, b.Description, key})
				continue
			}
			switch r.URL.Path {
			case "/go/" + key:
				if dst := r.Header.Get("Sec-Fetch-Dest"); dst != "" && dst != "document" {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Referrer-Policy", "no-referrer")
				w.Header().Set("Location", b.URL)
				w.WriteHeader(http.StatusFound)
				return
			case "/link-icon/" + key:
				// Do not fetch private paths, tokens or send domains to an icon service.
				a.cachedIcon(w, r, b.IconKey(), func(ctx context.Context) []byte { return fetchIcon(ctx, b, false) })
				return
			}
		}
		if list {
			result = append(result, section)
		}
	}
	if !list {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}
