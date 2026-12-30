package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"
)

func TestOptInToolsAndPrivateLedger(t *testing.T) {
	a, c := navFixture(t)
	const settings = "/api/site-settings"
	const api = "/api/subscriptions"
	for _, p := range []string{api, "/api/trends", "/api/network"} {
		if navRequest(a, nil, p, "", "").Code != 401 || navRequest(a, c, p, "", "").Code != 404 {
			t.Fatal("widget must be private and opt in", p)
		}
	}
	body := `{"title":"Nav","hubTitle":"Bookmarks","widgets":{"costs":true,"network":true,"trends":true},"look":{"minimalNav":true,"minimalHub":true,"blur":8,"opacity":50}}`
	if got := navRequest(a, c, settings, body, ""); got.Code != 200 {
		t.Fatal(got.Code, got.Body.String())
	}
	if navRequest(a, c, settings, strings.Replace(body, `"blur":8`, `"blur":80`, 1), "").Code != 400 {
		t.Fatal("invalid wallpaper setting")
	}
	const post = `{"revision":"empty","items":[{"name":"OnlyInLedger","cents":5000,"months":12,"currency":"USD","due":"2028-02-29"}]}`
	if navRequest(a, c, api, strings.Replace(post, "2028", "2027", 1), "").Code != 400 {
		t.Fatal("invalid date")
	}
	if got := navRequest(a, c, api, post, ""); got.Code != 200 || navRequest(a, c, api, post, "").Code != 409 {
		t.Fatal("ledger save or conflict", got.Code, got.Body.String())
	}
	if got := navRequest(a, c, settings, `{"title":"Updated","hubTitle":"Bookmarks"}`, ""); got.Code != 200 {
		t.Fatal(got.Code)
	}
	for _, p := range []string{"/", "/hub", "/api/config", settings} {
		w := navRequest(a, c, p, "", "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "OnlyInLedger") {
			t.Fatal("unexpected data", p, w.Code)
		}
	}
	guest := navRequest(a, nil, "/", "", "").Body.String()
	if strings.Contains(guest, "OnlyInLedger") || !strings.Contains(guest, `data-compact="true"`) {
		t.Fatal("guest privacy or appearance")
	}
	s := a.site()
	if len(s.Costs) != 1 || !s.Look.MinimalHub || !s.Widgets.Costs {
		t.Fatal("site edit overwrote saved settings")
	}
	raw, _ := json.Marshal(s)
	if _, err := snapshotSite(raw); err != nil {
		t.Fatal(err)
	}
	rev := costRevision(s.Costs)
	if navRequest(a, c, api, `{"revision":"`+rev+`","items":[]}`, "").Code != 200 || len(a.site().Costs) != 0 {
		t.Fatal("delete")
	}
}

func TestWallpaperVersionAndRemoval(t *testing.T) {
	a, c := navFixture(t)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 20, 10)), nil); err != nil {
		t.Fatal(err)
	}
	save := func(photo string) int {
		return navRequest(a, c, "/api/site-settings", `{"title":"Navigation","hubTitle":"Hub","day":"`+photo+`"}`, "").Code
	}
	if save("YWJj") != 400 || save(base64.StdEncoding.EncodeToString(buf.Bytes())) != 200 {
		t.Fatal("upload validation")
	}
	p := "/site-wallpaper?slot=day&v="+photoKey(buf.Bytes())
	if res := navRequest(a, nil, p, "", ""); res.Code != 200 || !strings.Contains(res.Header().Get("Cache-Control"), "immutable") || !bytes.Equal(res.Body.Bytes(), buf.Bytes()) {
		t.Fatal("wallpaper version", res.Code)
	}
	if save("") != 200 || navRequest(a, nil, p, "", "").Code != 404 {
		t.Fatal("wallpaper removal")
	}
}

func TestWidgetSourcesAndStaleCache(t *testing.T) {
	for _, src := range trendSources {
		if src.id == "ithome" || src.id == "smzdm" {
			continue // HTML layouts and JSON fallback are tested separately.
		}
		raw := map[string]string{
			"hupu": `{"data":{"topicThreads":[{"title":"test","tid":1234}]}}`,
			"bilibili": `{"data":{"list":[{"bvid":"BV11","title":"test"}]}}`,
			"weibo": `{"data":{"realtime":[{"word":"test"}]}}`,
			"douyin": `{"data":{"word_list":[{"word":"test"}]}}`,
			"zhihu": `{"data":[{"target":{"title":"test","url":"https://api.zhihu.com/questions/12"}}]}`,
		}[src.id]
		items := src.read(context.Background(), func(_ context.Context, _ string, out any) error {
			return json.Unmarshal([]byte(raw), out)
		})
		if len(items) != 1 || items[0].Title != "test" || !strings.Contains(items[0].URL, src.domain+"/") {
			t.Fatal(src.id, items)
		}
		if len(src.clean([]trendItem{{"x", "https://"+src.domain+".example/"}, {"a", "data:text/html,foo"}, {"b","https://bad@"+src.domain+"/"}})) != 0 {
			t.Fatal("untrusted destination")
		}
	}
	var cache feedCache[int]
	now := time.Now()
	calls := 0
	get := func() (int, bool) { calls++; return 7, calls == 1 }
	for _, age := range []time.Duration{0, time.Second, time.Minute, 2*time.Hour} {
		v, _, stale := cache.read(now.Add(age), time.Minute, time.Hour, get)
		if (age < time.Hour) != (v == 7) || stale != (age == time.Minute) {
			t.Fatal(age, v, stale)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}

func TestTrendsIndependentCacheAndRefresh(t *testing.T) {
	var c trendCache
	now := time.Now()
	hold := make(chan struct{})
	start := c.start(now, "", func(s trendSource) []trendItem {
		if s.id == "zhihu" {
			<-hold
		}
		if s.id == "weibo" {
			return nil
		}
		return []trendItem{{Title:s.id, URL:"https://"+s.domain}}
	})
	for i, done := range start {
		if trendSources[i].id != "zhihu" {
			<-done
		}
	}
	v := c.snapshot(time.Now())
	if !v.Pending || v.Updated == nil || len(v.Groups[0].Items) == 0 || !v.Groups[2].Pending {
		close(hold)
		t.Fatal("one provider stalled the dashboard", v)
	}
	again := c.start(time.Now(), "", func(trendSource) []trendItem {
		t.Error("cache or in-flight list requested twice")
		return nil
	})
	close(hold)
	for _, ch := range start {
		<-ch
	}
	if len(again) != 1 || again[0] != start[2] {
		t.Fatal("requests did not share the in-flight list")
	}
	retry := c.start(now.Add(time.Minute), "weibo", func(s trendSource) []trendItem {
		return []trendItem{{Title:"test", URL:"https://s.weibo.com/"}}
	})
	if len(retry) != 1 {
		t.Fatal("retry should affect only the missing list")
	}
	<-retry[0]
	v = c.snapshot(time.Now())
	if v.Pending || v.Stale || len(v.Groups[1].Items) != 1 {
		t.Fatal("retry", v)
	}
	for _, done := range c.start(now.Add(time.Hour), "douyin", func(s trendSource) []trendItem { return nil }) {
		<-done
	}
	if v := c.snapshot(now.Add(time.Hour)); !v.Stale || len(v.Groups[0].Items) != 1 {
		t.Fatal("provider failure dropped cached data")
	}
	if v := c.snapshot(now.Add(7*time.Hour)); v.Updated != nil || len(v.Groups[0].Items) != 0 {
		t.Fatal("stale data did not expire")
	}
}

func TestTrendProviderTimestamps(t *testing.T) {
	now := time.Date(2026, 12, 26, 7, 1, 0, 0, time.UTC)
	for _, stamp := range []string{"2026-12-26 15:00:00", "2026-12-26T05:31:52.998Z", "2026-12-26T15:01:00+08:00"} {
		if !validTrendTime(stamp, now) {
			t.Fatalf("rejected recent dashboard %q", stamp)
		}
	}
	for _, stamp := range []string{"", "not a date", "2026-12-26 09:01:00", "2026-12-26T07:07:11Z"} {
		if validTrendTime(stamp, now) {
			t.Fatalf("accepted invalid or stale dashboard %q", stamp)
		}
	}
}

func TestTrendRegionalFormats(t *testing.T) {
	stamp := time.Now().In(time.FixedZone("CST", 8*60*60)).Format(time.DateTime)
	for _, src := range trendSources {
		if src.id != "douyin" && src.id != "weibo" && src.id != "zhihu" {
			continue
		}
		calls := 0
		items := src.read(context.Background(), func(_ context.Context, endpoint string, v any) error {
			calls++
			if calls == 1 && endpoint == src.endpoint {
				return json.Unmarshal([]byte(`{}`), v)
			}
			if endpoint != "https://60s.7se.cn/v2/"+src.id {
				t.Fatal("unexpected fallback", endpoint)
			}
			return json.Unmarshal([]byte(`{"status":200,"update_time":"`+stamp+`","data":[{"title":"regional","url":"https://www.`+src.domain+`/test"},{"title":"wrong host","url":"https://invalid.example/"},{"title":"empty link"}]}`), v)
		})
		if calls != 2 || len(items) != 1 || items[0].Title != "regional" {
			t.Fatal(src.id, calls, items)
		}
	}
}

func TestTrendFallbackAndBoundaries(t *testing.T) {
	stamp := time.Now().UTC().Format(time.RFC3339)
	for _, src := range trendSources {
		if src.id == "ithome" || src.id == "smzdm" {
			continue
		}
		items := src.read(context.Background(), func(_ context.Context, endpoint string, v any) error {
			if endpoint != "https://uapis.cn/api/v1/misc/hotboard?type="+src.id {
				if src.id == "bilibili" && strings.Contains(endpoint, "7se.cn") {
					t.Fatal("unsupported Bilibili endpoint", endpoint)
				}
				return json.Unmarshal([]byte(`{"status":200,"update_time":"2000-01-01 00:00:00","data":[{"title":"old","url":"https://www.`+src.domain+`/test"}]}`), v)
			}
			return json.Unmarshal([]byte(`{"type":"`+src.id+`","update_time":"`+stamp+`","list":[{"title":"new","url":"https://www.`+src.domain+`/test"},{"title":"bad","url":"https://untrusted.example/"}]}`), v)
		})
		if len(items) != 1 || items[0].Title != "new" {
			t.Fatal(src.id, items)
		}
		if bad := src.read(context.Background(), func(_ context.Context, _ string, v any) error {
			return json.Unmarshal([]byte(`{"type":"wrong","update_time":"`+stamp+`","list":[{"title":"bad","url":"https://www.`+src.domain+`/test"}]}`), v)
		}); len(bad) != 0 {
			t.Fatal("wrong board", bad)
		}
	}
	a, c := navFixture(t)
	save := `{"title":"Nav","hubTitle":"Signed","widgets":{"weatherScene":true,"weather":true,"city":"PrivateCity","lat":36.1,"lon":117.2,"trends":true}}`
	if w := navRequest(a,c,"/api/site-settings",save,""); w.Code != 200 {
		t.Fatal(w.Code,w.Body.String())
	}
	if w := navRequest(a,c,"/api/trends?source=unknown","",""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	for _, done := range a.feeds.ranks.start(time.Now(),"",func(s trendSource) []trendItem {
		if s.id == "douyin" {
			return []trendItem{{Title:"sample",URL:"https://www.douyin.com/"}}
		}
		return nil
	}) {
		<-done
	}
	w := navRequest(a,c,"/api/trends","","")
	var result trendResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Groups)!=len(trendSources) || len(result.Groups[0].Items)!=1 || result.Pending {
		t.Fatal("partial list response",w.Code,w.Body.String())
	}
	guest := navRequest(a,nil,"/","","")
	member := navRequest(a,c,"/","","")
	if strings.Contains(guest.Body.String(),"/api/weather") || strings.Contains(guest.Body.String(),"PrivateCity") || strings.Contains(guest.Body.String(),"weather-sky") {
		t.Fatal("guest leaked signed weather")
	}
	if member.Code != 200 || !strings.Contains(member.Body.String(), "/api/weather") || !strings.Contains(member.Header().Get("Content-Security-Policy"),"connect-src 'self'") {
		t.Fatal("weather scene not available on signed navigation")
	}
}

func TestNetworkFallbackShowsCacheAge(t *testing.T) {
	a, c := navFixture(t)
	if got := navRequest(a, c, "/api/site-settings", `{"title":"Nav","hubTitle":"Hub","widgets":{"network":true}}`, ""); got.Code != 200 {
		t.Fatal(got.Code)
	}
	cache := &a.feeds.host
	cache.value = networkExit{IP: "192.0.2.1"}
	cache.next = time.Now().Add(time.Minute)
	cache.updated = time.Now().Add(-3 * time.Minute)
	w := navRequest(a, c, "/api/network", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"stale":true`) || !strings.Contains(w.Body.String(), `"updated":`) || !strings.Contains(w.Body.String(), "192.0.2.1") {
		t.Fatal("missing stale marker", w.Code, w.Body.String())
	}
	cache.updated = time.Now().Add(-11 * time.Minute)
	if w := navRequest(a, c, "/api/network", "", ""); w.Code != 503 || w.Header().Get("Retry-After") == "" || w.Body.Len() != 0 {
		t.Fatal("expired result", w.Code)
	}
}
