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
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

//go:embed bookmarks.json
var initialBookmarks []byte

//go:embed navigation.html
var navigationHTML string

var navigationPage = template.Must(template.New("navigation").Parse(withPageSwitch(assembleUI(navigationHTML))))

type bookmark struct {
	Note        string `json:"note,omitempty"`
	Visibility  string `json:"visibility,omitempty"`
	Keywords    string `json:"keywords,omitempty"`
	Description string `json:"description,omitempty"`
	Group       string `json:"group"`
	Title       string `json:"title"`
	URL         string `json:"url"`
}

type bookmarkSection struct {
	public bool
	Icon   string
	Name   string
	Items  []bookmark
}

var categorySymbols = map[string]int{
	"新媒体后台": 0, "违规词检测": 1, "素材搜集": 2, "AI工具": 3,
	"客资&投流": 4, "Tmd.Pet": 5, "个人&娱乐": 6, "各种VPS": 7,
	"IP检测工具": 8, "站长工具": 9, "软件网站": 10,
}

func (s bookmarkSection) Symbol() int {
	if i, ok := categorySymbols[s.Name]; ok {
		return i
	}
	return 11
}

func (b bookmark) Domain() string {
	u, _ := url.Parse(b.URL)
	return strings.TrimPrefix(u.Hostname(), "www.")
}
func (b bookmark) Initial() string { return strings.ToUpper(string([]rune(b.Title)[0])) }

func (a *App) dataPath(file string) string { return filepath.Join(filepath.Dir(a.file), file) }

func contentRevision(raw []byte) string {
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func writePrivate(path string, content []byte) error {
	return writeBytes(path, ".settings-*", content)
}

func writeBytes(path, pattern string, content []byte) error {
	return atomicWrite(path, pattern, func(f *os.File) error {
		_, err := f.Write(content)
		return err
	})
}

func writePrivateJSON(path, pattern string, value any) error {
	return atomicWrite(path, pattern, func(f *os.File) error {
		return json.NewEncoder(f).Encode(value)
	})
}

// Publish only complete private files. Callers that also sync the directory
// handle a sync failure after the rename separately.
func atomicWrite(path, pattern string, write func(*os.File) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = write(f); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func decodeSettings(r io.Reader, dst any) bool {
	return decodeOne(r, dst, "unexpected trailing JSON") == nil
}

func decodeOne(r io.Reader, dst any, trailing string) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New(trailing)
	}
	return nil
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

type bookmarkGroup struct {
	Icon       string `json:"icon,omitempty"`
	Name       string `json:"name"`
	Visibility string `json:"visibility,omitempty"`
	Hub        bool   `json:"hub,omitempty"`
}
type bookmarkCatalog struct {
	Items  []bookmark      `json:"items"`
	Groups []bookmarkGroup `json:"groups"`
}

func validAudience(s string) bool { return s == "" || s == "signed" || s == "guest" || s == "hidden" }
func visibleTo(s string, signed bool) bool {
	return s == "" || s == "signed" && signed || s == "guest" && !signed
}

func validDirect(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || len(raw) > 4096 || strings.ContainsAny(raw, "\\ \t\r\n") || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	return true
}
func parseCatalog(raw []byte) (bookmarkCatalog, error) {
	var c bookmarkCatalog
	bad := errors.New("invalid bookmarks")
	if len(raw) > 2<<20 {
		return c, bad
	}
	raw = bytes.TrimSpace(raw)
	// Read the original flat array without modifying the user's file.
	if bytes.HasPrefix(raw, []byte("[")) {
		if !decodeSettings(bytes.NewReader(raw), &c.Items) {
			return c, bad
		}
		c.Groups = []bookmarkGroup{}
		found := map[string]bool{}
		for i := range c.Items {
			b := &c.Items[i]
			b.Group = strings.TrimSpace(b.Group)
			if !found[b.Group] {
				found[b.Group] = true
				c.Groups = append(c.Groups, bookmarkGroup{Name: b.Group})
			}
		}
	} else if !decodeSettings(bytes.NewReader(raw), &c) {
		return c, bad
	}
	return validateCatalog(c)
}

func validateCatalog(c bookmarkCatalog) (bookmarkCatalog, error) {
	bad := errors.New("invalid bookmarks")
	if c.Items == nil || c.Groups == nil || len(c.Items) > 1500 || len(c.Groups) > 256 {
		return c, bad
	}
	groups := map[string]bookmarkGroup{}
	for i := range c.Groups {
		g := &c.Groups[i]
		g.Name = strings.TrimSpace(g.Name)
		if _, ok := groups[g.Name]; ok || g.Name == "" || len(g.Name) > 128 || !validAudience(g.Visibility) || strings.IndexFunc(g.Name, unicode.IsControl) >= 0 || g.Hub && g.Visibility != "signed" && g.Visibility != "hidden" {
			return c, bad
		}
		g.Icon = strings.TrimSpace(g.Icon)
		if len([]rune(g.Icon)) > 4 || strings.IndexFunc(g.Icon, unicode.IsControl) >= 0 {
			return c, bad
		}
		groups[g.Name] = *g
	}
	seen := map[string]bool{}
	for i := range c.Items {
		b := &c.Items[i]
		b.Title = strings.TrimSpace(b.Title)
		b.Group = strings.TrimSpace(b.Group)
		g, ok := groups[b.Group]
		if !ok || !validBookmarkNote(b.Note) || b.Title == "" || len(b.Title) > 1024 || len(b.Description) > 1024 || len(b.Keywords) > 512 || strings.IndexFunc(b.Title+b.Description+b.Keywords, unicode.IsControl) >= 0 || !validAudience(b.Visibility) || !validDirect(b.URL) || !g.Hub && !publicLink(b.URL) || seen[b.URL] {
			return c, bad
		}
		seen[b.URL] = true
	}
	return c, nil
}

// Page and editor reads always verify the content digest. A burst of icon
// requests can share that snapshot while the file identity is unchanged.
type catalogCache struct {
	mu      sync.Mutex
	info    os.FileInfo
	current *catalogSnapshot
}

type catalogSnapshot struct {
	revision string
	catalog  bookmarkCatalog
	icons    map[bool]map[string]iconSource
	nav      map[bool][]bookmarkSection
	members  map[string][]int
	linksMu  sync.Mutex
	links    []*privateIndex
}

type iconSource struct {
	site   bookmark
	public bool
}

func (a *App) readCatalog() (*catalogSnapshot, error) {
	return a.catalogFor(false)
}

func (a *App) catalogFor(icon bool) (*catalogSnapshot, error) {
	cache := &a.catalogCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	path := a.dataPath("bookmarks.json")
	info, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if icon && cache.current != nil && ((info == nil && cache.info == nil) ||
		(info != nil && cache.info != nil && sameCatalogFile(cache.info, info))) {
		return cache.current, nil
	}
	raw := initialBookmarks
	if info != nil {
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	}
	rev := contentRevision(raw)
	if cache.current != nil && cache.current.revision == rev {
		cache.info = info
		return cache.current, nil
	}
	catalog, err := parseCatalog(raw)
	if err != nil {
		return nil, err
	}
	snap := &catalogSnapshot{revision: rev, catalog: catalog, icons: make(map[bool]map[string]iconSource), nav: make(map[bool][]bookmarkSection)}
	for _, signed := range []bool{false, true} {
		groups, visible := catalog.sections(signed)
		snap.nav[signed] = groups
		if signed {
			snap.members = visible
		}
		byKey := make(map[string]iconSource)
		for _, section := range groups {
			for _, site := range section.Items {
				key := site.IconKey()
				if _, ok := byKey[key]; !ok {
					byKey[key] = iconSource{site, section.public && site.Visibility == ""}
				}
			}
		}
		snap.icons[signed] = byKey
	}
	cache.current, cache.info = snap, info
	return snap, nil
}

// Callers may reorder their copy, never the shared snapshot.
func (a *App) bookmarks() (bookmarkCatalog, string, error) {
	snap, err := a.readCatalog()
	if err != nil {
		return bookmarkCatalog{}, "", err
	}
	c := snap.catalog
	c.Groups = slices.Clone(c.Groups)
	c.Items = slices.Clone(c.Items)
	return c, snap.revision, nil
}

// Keep item positions for private links and note edits. Never put hub groups in navigation.
func (c bookmarkCatalog) sections(signed bool) ([]bookmarkSection, map[string][]int) {
	visible := make(map[string][]int)
	for _, g := range c.Groups {
		if visibleTo(g.Visibility, signed) && (!g.Hub || signed) {
			visible[g.Name] = nil
		}
	}
	for i, b := range c.Items {
		if _, ok := visible[b.Group]; ok && visibleTo(b.Visibility, signed) {
			visible[b.Group] = append(visible[b.Group], i)
		}
	}
	var result []bookmarkSection
	for _, g := range c.Groups {
		ids := visible[g.Name]
		if g.Hub || len(ids) == 0 {
			continue
		}
		items := make([]bookmark, len(ids))
		for j, i := range ids {
			items[j] = c.Items[i]
			if !signed {
				items[j].Note = ""
			}
		}
		result = append(result, bookmarkSection{public: g.Visibility == "", Name: g.Name, Icon: g.Icon, Items: items})
	}
	return result, visible
}

func (a *App) navigation(w http.ResponseWriter, r *http.Request, signed bool) {
	snap, err := a.readCatalog()
	if err != nil {
		http.Error(w, "书签配置读取失败，请检查 bookmarks.json", 500)
		return
	}
	slot := &a.pages.guest
	if signed {
		slot = &a.pages.member
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	policy := "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'"
	if signed {
		policy += "; connect-src 'self'"
	}
	w.Header().Set("Content-Security-Policy", policy)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	site, key := a.sitePage(signed)
	key.revision = snap.revision
	var items []apiCard
	if signed {
		var rev string
		items, rev, _ = a.readCards()
		key.revision += rev
	}
	slot.serve(w, r, key, func() ([]byte, error) {
		var cards []cardViewItem
		if len(items) > 0 {
			links, _ := a.indexFor(r, snap)
			cards = scopeFor(links, nil).views(items, true)
		}
		var body bytes.Buffer
		err := navigationPage.Execute(&body, struct {
			Signed bool
			Groups []bookmarkSection
			Site   siteSettings
			Sky    string
			Cards  []cardViewItem
		}{signed, snap.nav[signed], site, key.sky, cards})
		return body.Bytes(), err
	})
}

// An order change references the exact catalog the user saw. Never transfer
// a bookmark to a different audience or accept replacement URLs here.
func moveInList[T any](list []T, from, to int) {
	v := list[from]
	if from < to {
		copy(list[from:to], list[from+1:to+1])
	} else {
		copy(list[to+1:from+1], list[to:from])
	}
	list[to] = v
}
func (a *App) orderBookmarks(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	if !a.sameOrigin(r) || !isJSON(r) {
		w.WriteHeader(403)
		return
	}
	var move struct {
		Kind string `json:"kind"`
		From *int   `json:"from"`
		To   *int   `json:"to"`
	}
	if !decodeBody(w, r, 512, &move) || move.From == nil || move.To == nil {
		w.WriteHeader(400)
		return
	}
	from, to := *move.From, *move.To
	a.configMu.Lock()
	defer a.configMu.Unlock()
	c, rev, err := a.bookmarks()
	if err != nil {
		w.WriteHeader(500)
		return
	}
	if r.Header.Get("If-Match") != rev {
		w.WriteHeader(409)
		return
	}
	valid := func(n int) bool { return from >= 0 && to >= 0 && from < n && to < n && from != to }
	switch {
	case move.Kind == "category" && valid(len(c.Groups)):
		moveInList(c.Groups, from, to)
	case move.Kind == "bookmark" && valid(len(c.Items)) && c.Items[from].Group == c.Items[to].Group:
		// Entries from different groups can be interleaved on disk.
		// Keep their slots fixed so the inverse move is exact.
		step := 1
		if from > to {
			step = -1
		}
		for i := from + step; i != to+step; i += step {
			if c.Items[i].Group == c.Items[from].Group {
				c.Items[from], c.Items[i] = c.Items[i], c.Items[from]
				from = i
			}
		}
	default:
		w.WriteHeader(400)
		return
	}
	raw, err := json.Marshal(c)
	if err != nil || len(raw) > 2<<20 || a.saveSection("bookmarks", raw) != nil {
		w.WriteHeader(500)
		return
	}
	writeJSON(w, map[string]string{"revision": contentRevision(raw)})
}
func (a *App) editBookmarks(w http.ResponseWriter, r *http.Request) {
	patch := r.URL.Path == "/api/bookmarks/changes"
	if patch && !a.requireJSONPost(w, r) {
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	items, rev, e := a.bookmarks()
	if e != nil {
		http.Error(w, "无法读取书签", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case "GET":
		json.NewEncoder(w).Encode(map[string]any{"items": items.Items, "groups": items.Groups, "revision": rev})
	case "POST":
		if r.Header.Get("If-Match") != rev {
			http.Error(w, "书签已更新，请重新打开设置", 409)
			return
		}
		var updated bookmarkCatalog
		var links bool
		if patch {
			updated, links, e = readCatalogChanges(http.MaxBytesReader(w, r.Body, (2<<20)+(128<<10)), items)
		} else {
			var input []byte
			input, e = io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
			if e != nil {
				http.Error(w, "书签过多", 413)
				return
			}
			if bytes.HasPrefix(bytes.TrimSpace(input), []byte("[")) {
				for _, g := range items.Groups {
					if g.Visibility != "" || g.Hub {
						http.Error(w, "请刷新管理页", 409)
						return
					}
				}
				for _, b := range items.Items {
					if b.Visibility != "" || b.Note != "" {
						http.Error(w, "请刷新管理页", 409)
						return
					}
				}
			}
			updated, e = parseCatalog(input)
		}
		if e != nil {
			http.Error(w, "请检查分类、标题和网址，避免重复或内网地址", 400)
			return
		}
		raw, _ := json.Marshal(updated)
		if len(raw) > 2<<20 {
			http.Error(w, "书签过多", 413)
			return
		}
		if a.saveSection("bookmarks", raw) != nil {
			http.Error(w, "书签保存失败", 500)
			return
		}
		a.pruneBookmarkIcons(updated)
		if !patch {
			io.WriteString(w, "{}")
			return
		}
		result := map[string]any{"revision": contentRevision(raw)}
		if links {
			if index, err := a.privateLinks(r); err == nil {
				result["direct_links"] = index.sections
			}
		}
		writeJSON(w, result)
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
	if !decodeBody(w, r, 8192, &in) || !publicLink(in.URL) {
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
	writeJSON(w, map[string]string{"title": title})
}
