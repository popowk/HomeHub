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
