package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Fixed sources only. No caller URLs, cookies, forwarded IPs or search terms.
type feedCache[T any] struct {
	mu            sync.Mutex
	next, updated time.Time
	value         T
}

func (c *feedCache[T]) read(now time.Time, ttl, stale time.Duration, get func() (T, bool)) (T, time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !now.Before(c.next) {
		c.next = now.Add(time.Minute)
		if v, ok := get(); ok {
			c.value, c.updated, c.next = v, now, now.Add(ttl)
		}
	}
	if c.updated.IsZero() || now.Sub(c.updated) >= stale {
		var zero T
		return zero, time.Time{}, false
	}
	return c.value, c.updated, now.Sub(c.updated) >= ttl
}

type widgetFeeds struct {
	ranks trendCache
	host  feedCache[networkExit]
}

type trendItem struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}
type trendGroup struct {
	Source  string      `json:"source"`
	Items   []trendItem `json:"items"`
	Updated *time.Time  `json:"updated,omitempty"`
	Pending bool        `json:"pending,omitempty"`
	Stale   bool        `json:"stale,omitempty"`
	Retry   int         `json:"retry,omitempty"`
}
type networkExit struct {
	IP         string `json:"ip"`
	Country    string `json:"country"`
	Region     string `json:"region"`
	City       string `json:"city"`
	Org        string `json:"org"`
	Connection struct {
		ISP string `json:"isp"`
	} `json:"connection"`
}

var widgetHTTP = &http.Client{
	Timeout:       3 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// The three HTML ranking pages use the same bounded client as the JSON feeds.
type boardPage []byte

func feedRequest(ctx context.Context, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return err
	}
	page, isPage := out.(*boardPage)
	if isPage {
		req.Header.Set("Accept", "text/html")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("User-Agent", "HomeHub (+https://github.com/popowk/HomeHub)")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	res, err := widgetHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New("source unavailable")
	}
	if isPage {
		data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		*page = data
		return err
	}
	return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(out)
}

func exitInfo() (networkExit, bool) {
	for _, endpoint := range []string{"https://ipwho.is/?lang=zh-CN", "https://ipinfo.io/json"} {
		var data networkExit
		if feedRequest(context.Background(), endpoint, &data) != nil {
			continue
		}
		ip, e := netip.ParseAddr(data.IP)
		if e != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			continue
		}
		if data.Org == "" {
			data.Org = data.Connection.ISP
		}
		return data, true
	}
	return networkExit{}, false
}

func (a *App) networkInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	if !a.site().Widgets.Network {
		w.WriteHeader(404)
		return
	}
	data, when, stale := a.feeds.host.read(time.Now(), 2*time.Minute, 10*time.Minute, exitInfo)
	w.Header().Set("Cache-Control", "no-store")
	if when.IsZero() {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		networkExit
		Updated time.Time `json:"updated"`
		Stale   bool      `json:"stale,omitempty"`
	}{data, when, stale})
}

type trendSource struct {
	id, endpoint, domain string
}

var trendSources = [...]trendSource{
	{"douyin", "https://www.douyin.com/aweme/v1/web/hot/search/list/", "douyin.com"},
	{"weibo", "https://weibo.com/ajax/side/hotSearch", "weibo.com"},
	{"zhihu", "https://www.zhihu.com/api/v3/feed/topstory/hot-lists/total?limit=30", "zhihu.com"},
	{"bilibili", "https://api.bilibili.com/x/web-interface/popular?pn=1&ps=30", "bilibili.com"},
	{"hupu", "https://m.hupu.com/api/v2/bbs/topicThreads?topicId=1&page=1", "hupu.com"},
	{"ithome", "https://www.ithome.com/block/rank.html", "ithome.com"},
	{"smzdm", "https://www.smzdm.com/top/", "smzdm.com"},
}

func (s trendSource) clean(items []trendItem) []trendItem {
	seen := make(map[string]bool)
	var out []trendItem
	for _, item := range items {
		item.Title = strings.TrimSpace(item.Title)
		if seen[item.Title] || item.Title == "" || utf8.RuneCountInString(item.Title) > 200 || len(item.URL) > 2048 {
			continue
		}
		u, e := url.Parse(item.URL)
		if e != nil || u.User != nil || u.Port() != "" || (u.Scheme != "https" && u.Scheme != "http") ||
			(u.Hostname() != s.domain && !strings.HasSuffix(u.Hostname(), "."+s.domain)) {
			continue
		}
		u.Scheme = "https"
		item.URL = u.String()
		out = append(out, item)
		seen[item.Title] = true
		if len(out) >= 30 {
			break
		}
	}
	return out
}

func (s trendSource) read(ctx context.Context, get func(context.Context, string, any) error) []trendItem {
	var items []trendItem
	switch s.id {
	case "hupu":
		var r struct {
			Data struct {
				TopicThreads []struct {
					TID   json.Number
					Title string
				}
			}
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, thread := range r.Data.TopicThreads {
				if tid, err := thread.TID.Int64(); err == nil && tid > 0 {
					items = append(items, trendItem{thread.Title, "https://bbs.hupu.com/" + thread.TID.String() + ".html"})
				}
			}
		}
	case "ithome", "smzdm":
		return s.readRanking(ctx, get)
	case "douyin":
		var r struct {
			Data struct {
				Words []struct{ Word string } `json:"word_list"`
			}
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data.Words {
				items = append(items, trendItem{v.Word, "https://www.douyin.com/search/" + url.PathEscape(v.Word)})
			}
		}
	case "weibo":
		var r struct {
			Data struct{ Realtime []struct{ Word string } }
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data.Realtime {
				items = append(items, trendItem{v.Word, "https://s.weibo.com/weibo?q=" + url.QueryEscape(v.Word)})
			}
		}
	case "zhihu":
		var r struct {
			Data []struct {
				Target struct {
					Title, URL string
					ID         json.Number
				}
			}
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data {
				link := strings.Replace(v.Target.URL, "api.zhihu.com/questions/", "www.zhihu.com/question/", 1)
				if link == "" && v.Target.ID != "" {
					link = "https://www.zhihu.com/question/" + url.PathEscape(v.Target.ID.String())
				}
				items = append(items, trendItem{v.Target.Title, link})
			}
		}
	case "bilibili":
		var r struct {
			Data struct {
				List []struct{ Title, BVID string }
			}
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data.List {
				if v.BVID != "" {
					items = append(items, trendItem{v.Title, "https://www.bilibili.com/video/" + url.PathEscape(v.BVID)})
				}
			}
		}
	}
	if rows := s.clean(items); len(rows) != 0 {
		return rows
	}
	if s.id == "bilibili" {
		var hot struct{ List []struct{ Keyword string } }
		if get(ctx, "https://s.search.bilibili.com/main/hotword", &hot) == nil {
			for _, v := range hot.List {
				items = append(items, trendItem{v.Keyword, "https://search.bilibili.com/all?keyword=" + url.QueryEscape(v.Keyword)})
			}
			if rows := s.clean(items); len(rows) != 0 {
				return rows
			}
		}
	}
	// Only query platforms with a known 60s endpoint.
	if s.id == "douyin" || s.id == "weibo" || s.id == "zhihu" {
		var daily struct {
			Status  int
			Updated string `json:"update_time"`
			Data    []trendItem
		}
		if get(ctx, "https://60s.7se.cn/v2/"+s.id, &daily) == nil && daily.Status == 200 &&
			validTrendTime(daily.Updated, time.Now()) {
			if rows := s.clean(daily.Data); len(rows) > 0 {
				return rows
			}
		}
	}
	var board struct {
		Type    string
		Updated string `json:"update_time"`
		List    []trendItem
	}
	if get(ctx, "https://uapis.cn/api/v1/misc/hotboard?type="+s.id, &board) == nil && board.Type == s.id &&
		validTrendTime(board.Updated, time.Now()) {
		return s.clean(board.List)
	}
	return nil
}

// Do not republish an obsolete upstream snapshot as a newly fetched list.
// UAPI timestamps include a timezone. 60s reports a Beijing wall clock.
func validTrendTime(stamp string, now time.Time) bool {
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		t, err = time.ParseInLocation(time.DateTime, stamp, time.FixedZone("UTC+8", 8*60*60))
	}
	return err == nil && now.Sub(t) < trendMaxAge && !t.After(now.Add(5*time.Minute))
}

// A slow or unavailable website must not invalidate the other lists.
// A shared in-flight request per platform also bounds simultaneous tab opens.
type trendSlot struct {
	items         []trendItem
	updated, next time.Time
	done          chan struct{}
}

type trendCache struct {
	mu    sync.Mutex
	slots [len(trendSources)]trendSlot
}

const trendTTL = 10 * time.Minute
const trendMaxAge = 6 * time.Hour

func (c *trendCache) start(now time.Time, source string, load func(trendSource) []trendItem) []chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	var pending []chan struct{}
	for i, src := range trendSources {
		slot := &c.slots[i]
		if source != "" && source != src.id {
			continue
		}
		if slot.done == nil && !now.Before(slot.next) {
			slot.done = make(chan struct{})
			go func() {
				items := load(src)
				c.mu.Lock()
				defer c.mu.Unlock()
				finished := time.Now()
				if len(items) > 0 {
					slot.items, slot.updated = items, finished
					slot.next = finished.Add(trendTTL)
				} else {
					slot.next = finished.Add(12 * time.Second)
				}
				close(slot.done)
				slot.done = nil
			}()
		}
		if slot.done != nil {
			pending = append(pending, slot.done)
		}
	}
	return pending
}

type trendResult struct {
	Groups  []trendGroup `json:"groups"`
	Updated *time.Time   `json:"updated,omitempty"`
	Stale   bool         `json:"stale"`
	Pending bool         `json:"pending"`
}

func (c *trendCache) snapshot(now time.Time) trendResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := trendResult{}
	for i, src := range trendSources {
		s := c.slots[i]
		g := trendGroup{Source: src.id, Pending: s.done != nil}
		if !s.updated.IsZero() && now.Sub(s.updated) < trendMaxAge {
			g.Items, g.Updated = s.items, &s.updated
			g.Stale = now.Sub(s.updated) >= trendTTL
			if out.Updated == nil || s.updated.After(*out.Updated) {
				out.Updated = g.Updated
			}
		}
		if !g.Pending && (g.Stale || len(g.Items) == 0) && now.Before(s.next) {
			g.Retry = 1 + int(s.next.Sub(now)/time.Second)
		}
		out.Pending = out.Pending || g.Pending
		out.Stale = out.Stale || g.Stale
		out.Groups = append(out.Groups, g)
	}
	return out
}

func loadTrendSource(src trendSource) []trendItem {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return src.read(ctx, feedRequest)
}

func (a *App) trends(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	if !a.site().Widgets.Trends {
		http.NotFound(w, r)
		return
	}
	query := r.URL.Query()
	source := query.Get("source")
	if source != "" {
		found := false
		for _, src := range trendSources {
			found = found || source == src.id
		}
		if !found {
			http.Error(w, "未知平台", 400)
			return
		}
	}
	// Return the available lists quickly. The open shelf can make one bounded
	// follow-up request while the remaining providers finish in the background.
	cache := &a.feeds.ranks
	pending := cache.start(time.Now(), source, loadTrendSource)
	budget := 850 * time.Millisecond
	if query.Get("wait") == "1" {
		budget = 11 * time.Second
	} else if cache.snapshot(time.Now()).Updated != nil {
		budget = 0
	}
	if len(pending) != 0 && budget != 0 {
		timer := time.NewTimer(budget)
		defer timer.Stop()
	wait:
		for _, done := range pending {
			select {
			case <-r.Context().Done():
				return
			case <-timer.C:
				break wait
			case <-done:
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(cache.snapshot(time.Now()))
}
