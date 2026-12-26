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
	if res := navRequest(a, nil, p, "", ""); res.Code != 200 || !bytes.Equal(res.Body.Bytes(), buf.Bytes()) {
		t.Fatal("wallpaper version", res.Code)
	}
	if save("") != 200 || navRequest(a, nil, p, "", "").Code != 404 {
		t.Fatal("wallpaper removal")
	}
}

func TestWidgetSourcesAndStaleCache(t *testing.T) {
	for _, src := range trendSources {
		raw := map[string]string{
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

func TestTrendFallbackAndBoundaries(t *testing.T) {
	for _, src := range trendSources {
		items := src.read(context.Background(), func(_ context.Context, endpoint string, v any) error {
			if !strings.HasPrefix(endpoint, "https://newsnow.busiyi.world/api/s?id=") {
				return json.Unmarshal([]byte(`{"data":null}`),v)
			}
			if src.id == "bilibili" && !strings.HasSuffix(endpoint, "bilibili-hot-search") {
				t.Fatal("wrong Bilibili source")
			}
			return json.Unmarshal([]byte(`{"items":[{"title":"new","url":"https://www.`+src.domain+`/test"},{"title":"bad","url":"https://untrusted.example/"}]}`),v)
		})
		if len(items) != 1 || items[0].Title != "new" {
			t.Fatal(src.id, items)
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
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Groups)!=4 || len(result.Groups[0].Items)!=1 || result.Pending {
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
