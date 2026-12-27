package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type cardField struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	Unit  string `json:"unit"`
}
type apiCard struct {
	ID       string      `json:"id"`
	Title    string      `json:"title"`
	Target   string      `json:"target"`
	URL      string      `json:"url"`
	Auth     string      `json:"auth"`
	Token    string      `json:"token,omitempty"`
	HasToken bool        `json:"hasToken,omitempty"`
	Interval int         `json:"interval"`
	Fields   []cardField `json:"fields"`
}
type cardViewItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Ref      string `json:"ref"`
	Interval int    `json:"interval"`
}

// Keep credentials and URLs out of history, exports, and page data. Reuse
// the installation key with distinct authenticated data for this file.
const cardFile = "api-cards.bin"
const cardAAD = "homehub.api-cards.v1"

func (a *App) readCards() ([]apiCard, string, error) {
	a.fillMu.Lock()
	defer a.fillMu.Unlock()
	return a.readCardsLocked()
}
func (a *App) readCardsLocked() ([]apiCard, string, error) {
	raw, err := os.ReadFile(a.dataPath(cardFile))
	if os.IsNotExist(err) {
		return []apiCard{}, "empty", nil
	}
	if err != nil {
		return nil, "", err
	}
	box, err := a.fillCipher(false)
	if err != nil {
		return nil, "", err
	}
	plain, err := box.Open(nil, nil, raw, []byte(cardAAD))
	if err != nil {
		return nil, "", err
	}
	var items []apiCard
	if err = json.Unmarshal(plain, &items); err != nil {
		return nil, "", err
	}
	return items, cardRevision(raw), nil
}
func cardRevision(raw []byte) string {
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

var errCardRevision = errors.New("卡片已变更，请重新打开设置")

func (a *App) saveCards(items []apiCard, rev string) (string, error) {
	a.fillMu.Lock()
	defer a.fillMu.Unlock()
	_, current, err := a.readCardsLocked()
	if err != nil {
		return "", err
	}
	if current != rev {
		return "", errCardRevision
	}
	box, err := a.fillCipher(true)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(items)
	if err != nil {
		return "", err
	}
	raw := box.Seal(nil, nil, plain, []byte(cardAAD))
	return cardRevision(raw), writePrivate(a.dataPath(cardFile), raw)
}

type cardScope struct {
	refs  map[string]string
	local map[string]bool
}

func (s cardScope) allowLocal(raw string) {
	u, err := url.Parse(raw)
	if err == nil && u.User == nil {
		s.local[u.Scheme+"://"+u.Host] = true
	}
}
func (a *App) cardScope(r *http.Request, services []Service) cardScope {
	s := cardScope{map[string]string{}, map[string]bool{}}
	for _, d := range services {
		// A replacement device reusing an ID must not inherit the old binding.
		s.refs["device:"+d.ID+"@"+d.URL] = "d:" + d.ID
		s.allowLocal(d.URL)
	}
	if snap, err := a.readCatalog(); err == nil {
		for raw, ref := range a.visibleRefs(r, snap.catalog) {
			s.refs["site:"+raw] = ref
			if strings.HasPrefix(ref, "b:") {
				s.allowLocal(raw)
			}
		}
	}
	return s
}
func (a *App) currentCardScope(r *http.Request) cardScope {
	a.mu.RLock()
	ss := slices.Clone(a.services)
	a.mu.RUnlock()
	return a.cardScope(r, ss)
}
func (s cardScope) views(items []apiCard, nav bool) []cardViewItem {
	views := []cardViewItem{}
	for _, c := range items {
		ref := s.refs[c.Target]
		if c.Target != "" && ref == "" || nav != strings.HasPrefix(ref, "n:") {
			continue
		}
		views = append(views, cardViewItem{c.ID, c.Title, ref, c.Interval})
	}
	return views
}
func (a *App) hubCardsLocked(r *http.Request) []cardViewItem {
	items, _, err := a.readCards()
	if err != nil || len(items) == 0 {
		return nil
	}
	return a.cardScope(r, a.services).views(items, false)
}

// Public hosts are checked again at connection time. LAN access requires
// an exact registered origin with a literal private address (no DNS).
func (s cardScope) endpoint(raw string) (local bool, problem string) {
	if !validDirect(raw) || strings.Contains(raw, "#") {
		return false, "请填写完整的 HTTP(S) 接口地址，不含账号或片段"
	}
	u, _ := url.Parse(raw)
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false, "接口查询参数无效"
	}
	for name := range q {
		switch strings.ToLower(name) {
		case "token", "access_token", "auth", "key", "api_key", "apikey", "api-key", "password", "secret", "authorization":
			return false, "请通过请求头设置凭据，不要把密钥写进网址"
		}
	}
	if u.Scheme == "https" && titleTarget(u) {
		return false, ""
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && ip.Zone() == "" && ip.IsPrivate() && s.local[u.Scheme+"://"+u.Host] {
		return true, ""
	}
	return false, "公网仅支持 HTTPS 443。内网请使用已添加设备或私密书签的相同协议、私有 IP 和端口"
}
func cardText(s string, limit int) bool {
	return utf8.RuneCountInString(s) <= limit && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (s cardScope) validate(c *apiCard, old apiCard) string {
	c.Title = strings.TrimSpace(c.Title)
	c.URL = strings.TrimSpace(c.URL)
	if c.Title == "" || !cardText(c.Title, 40) {
		return "请填写 1–40 字的卡片名称"
	}
	if c.Target != "" && s.refs[c.Target] == "" {
		return "绑定目标已移除或不可见，请重新选择"
	}
	if _, problem := s.endpoint(c.URL); problem != "" {
		return problem
	}
	if c.Interval < 30 || c.Interval > 86400 {
		return "刷新间隔应为 30–86400 秒"
	}
	c.HasToken = false
	c.Token = strings.TrimSpace(c.Token)
	switch c.Auth {
	case "":
		c.Token = ""
	case "bearer", "key", "authorization":
		if c.Token == "" && c.URL == old.URL && c.Auth == old.Auth {
			c.Token = old.Token
		}
		if c.Token == "" || !cardText(c.Token, 4096) {
			return "请填写有效的请求头凭据，接口或认证类型变更后需要重新输入"
		}
	default:
		return "不支持的认证类型"
	}
	if len(c.Fields) < 1 || len(c.Fields) > 4 {
		return "请设置 1–4 个字段"
	}
	for i := range c.Fields {
		f := &c.Fields[i]
		f.Label = strings.TrimSpace(f.Label)
		f.Path = strings.TrimSpace(f.Path)
		f.Unit = strings.TrimSpace(f.Unit)
		if f.Label == "" || !cardText(f.Label, 24) || !cardText(f.Unit, 16) || !cardText(f.Path, 200) || cardParts(f.Path) == nil {
			return "请检查字段名称、JSON 路径和单位"
		}
	}
	return ""
}

func (a *App) cardSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	out := json.NewEncoder(w)
	fail := func(code int, msg string) { w.WriteHeader(code); out.Encode(map[string]string{"error": msg}) }
	items, rev, err := a.readCards()
	if err != nil {
		fail(500, "无法读取卡片，请检查加密文件和密钥")
		return
	}
	scope := a.currentCardScope(r)
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var req struct {
			Action, Revision string
			Card             apiCard
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || !decodeSettings(http.MaxBytesReader(w, r.Body, 64<<10), &req) {
			fail(400, "请求格式无效")
			return
		}
		if req.Revision != rev {
			fail(409, errCardRevision.Error())
			return
		}
		c := req.Card
		i := slices.IndexFunc(items, func(v apiCard) bool { return v.ID == c.ID })
		var old apiCard
		if i >= 0 {
			old = items[i]
		} else if c.ID != "" || req.Action == "delete" {
			fail(404, "卡片不存在")
			return
		}
		switch req.Action {
		case "test", "save":
			if problem := scope.validate(&c, old); problem != "" {
				fail(400, problem)
				return
			}
			if req.Action == "test" {
				out.Encode(scope.fetch(r.Context(), c))
				return
			}
			if c.Target != "" && slices.ContainsFunc(items, func(v apiCard) bool { return v.Target == c.Target && v.ID != c.ID }) {
				fail(409, "该目标已有一张卡片，请编辑原卡片或改用独立展示")
				return
			}
			if i >= 0 {
				items[i] = c
			} else {
				if len(items) >= 16 {
					fail(400, "最多可保存 16 张卡片")
					return
				}
				c.ID = rand.Text()
				items = append(items, c)
			}
		case "delete":
			items = slices.Delete(items, i, i+1)
		default:
			fail(400, "操作无效")
			return
		}
		rev, err = a.saveCards(items, rev)
		if errors.Is(err, errCardRevision) {
			fail(409, err.Error())
			return
		}
		if err != nil {
			fail(500, "无法保存卡片")
			return
		}
	default:
		w.WriteHeader(405)
		return
	}
	for i := range items {
		items[i].HasToken = items[i].Token != ""
		items[i].Token = ""
	}
	out.Encode(map[string]any{"cards": items, "revision": rev, "views": scope.views(items, false)})
}
