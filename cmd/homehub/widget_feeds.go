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
	mu sync.Mutex
	next, updated time.Time
	value T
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
	ranks feedCache[[]trendGroup]
	host feedCache[networkExit]
}

type trendItem struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}
type trendGroup struct {
	Source string      `json:"source"`
	Items  []trendItem `json:"items"`
}
type networkExit struct {
	IP      string `json:"ip"`
	Country string `json:"country"`
	Region  string `json:"region"`
	City    string `json:"city"`
	Org     string `json:"org"`
	Connection struct {
		ISP string `json:"isp"`
	} `json:"connection"`
}

var widgetHTTP = &http.Client{
	Timeout: 4 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func feedJSON(ctx context.Context, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := widgetHTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New("source unavailable")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(out)
}

func exitInfo() (networkExit, bool) {
	for _, endpoint := range []string{"https://ipwho.is/?lang=zh-CN", "https://ipinfo.io/json"} {
		var data networkExit
		if feedJSON(context.Background(), endpoint, &data) != nil {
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
	data, when, _ := a.feeds.host.read(time.Now(), 2*time.Minute, 2*time.Minute, exitInfo)
	if when.IsZero() {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

type trendSource struct {
	id, endpoint, domain string
}

var trendSources = []trendSource{
	{"douyin", "https://www.douyin.com/aweme/v1/web/hot/search/list/", "douyin.com"},
	{"weibo", "https://weibo.com/ajax/side/hotSearch", "weibo.com"},
	{"zhihu", "https://www.zhihu.com/api/v3/feed/topstory/hot-lists/total?limit=30", "zhihu.com"},
	{"bilibili", "https://api.bilibili.com/x/web-interface/popular?pn=1&ps=30", "bilibili.com"},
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
	case "douyin":
		var r struct {
			Data struct {
				Words []struct{ Word string } `json:"word_list"`
			}
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data.Words {
				items = append(items, trendItem{v.Word, "https://www.douyin.com/search/"+url.PathEscape(v.Word)})
			}
		}
	case "weibo":
		var r struct {
			Data struct{ Realtime []struct{ Word string } }
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data.Realtime {
				items = append(items, trendItem{v.Word, "https://s.weibo.com/weibo?q="+url.QueryEscape(v.Word)})
			}
		}
	case "zhihu":
		var r struct {
			Data []struct{ Target struct{ Title, URL string } }
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data {
				link := strings.Replace(v.Target.URL, "api.zhihu.com/questions/", "www.zhihu.com/question/", 1)
				items = append(items, trendItem{v.Target.Title, link})
			}
		}
	case "bilibili":
		var r struct {
			Data struct{ List []struct{ Title, BVID string } }
		}
		if get(ctx, s.endpoint, &r) == nil {
			for _, v := range r.Data.List {
				if v.BVID != "" {
					items = append(items, trendItem{v.Title, "https://www.bilibili.com/video/"+url.PathEscape(v.BVID)})
				}
			}
		}
	}
	if rows := s.clean(items); len(rows) != 0 {
		return rows
	}
	var alternate struct{ Data []trendItem }
	if get(ctx, "https://api-hot.imsyy.top/"+s.id, &alternate) == nil {
		return s.clean(alternate.Data)
	}
	return nil
}

func loadTrends() ([]trendGroup, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	list := make([]trendGroup, len(trendSources))
	var wg sync.WaitGroup
	for i, src := range trendSources {
		wg.Go(func() {
			list[i] = trendGroup{src.id, src.read(ctx, feedJSON)}
		})
	}
	wg.Wait()
	for _, g := range list {
		if len(g.Items) > 0 {
			return list, true
		}
	}
	return nil, false
}

func (a *App) trends(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	if !a.site().Widgets.Trends {
		w.WriteHeader(404)
		return
	}
	groups, when, stale := a.feeds.ranks.read(time.Now(), 10*time.Minute, 6*time.Hour, loadTrends)
	if when.IsZero() {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"groups": groups, "updated": when, "stale": stale})
}
