package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestRegionalRankings(t *testing.T) {
	sources := make(map[string]trendSource)
	for _, s := range trendSources {
		sources[s.id] = s
	}
	for _, tc := range []struct {
		name, id, primary, fallback string
		want                        trendItem
	}{
		{"thread", "hupu", `{"data":{"topicThreads":[{"tid":0,"title":"invalid"},{"tid":644916296,"title":"讨论","url":"https://other.example/"},{"tid":"644916297","title":"讨论"}]}}`, "",
			trendItem{"讨论", "https://bbs.hupu.com/644916296.html"}},
		{"day only", "ithome", `<ul id="d-1"><li><a href="//www.ithome.com/1/047/628.htm">AI &amp; <b>NAS</b></a></li>
			<li><a href="https://www.ithome.com.example/1.htm">offsite</a></li></ul>
			<ul id="d-2"><li><a href="/1/047/630.htm">weekly</a></li></ul>`, "",
			trendItem{"AI & NAS", "https://www.ithome.com/1/047/628.htm"}},
		{"mobile", "ithome", `<p>unavailable</p>`, `<div class="rank-box"><div class="placeholder"><a href="/html/1047628.htm"><span class="plc-title">日榜</span><span>1评</span></a></div></div>`,
			trendItem{"日榜", "https://m.ithome.com/html/1047628.htm"}},
		{"deals", "smzdm", `<div class="feed-deal-card__body"><a href="/p/123/" class="more feed-deal-card__title-link">硬盘</a>
			<span class="feed-deal-price__main"><i>¥</i> <b>499.</b><i>50</i></span></div>
			<div class="feed-deal-card__body"><a class="feed-deal-card__title-link" href="https://go.smzdm.com/p/x">跳转</a></div>`, "",
			trendItem{"¥499.50 · 硬盘", "https://www.smzdm.com/p/123/"}},
		{"community", "smzdm", `<html>challenge</html>`, `{"data":[{"title":"热文","jump_link":"http://post.smzdm.com/talk/p/test/"},{"title":"外链","jump_link":"https://post.smzdm.com.evil.example/p/ad/"}]}`,
			trendItem{"热文", "https://post.smzdm.com/talk/p/test/"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ok := sources[tc.id]
			if !ok {
				t.Fatal("missing source", tc.id)
			}
			calls := 0
			items := s.read(context.Background(), func(_ context.Context, endpoint string, dst any) error {
				calls++
				body := tc.primary
				if calls == 1 {
					if endpoint != s.endpoint {
						t.Fatal("wrong primary", endpoint)
					}
				} else {
					if tc.fallback == "" || calls > 2 ||
						(tc.id == "smzdm" && endpoint != smzdmDailyPosts) || (tc.id == "ithome" && endpoint != itMobileRank) {
						t.Fatal("unexpected fallback", endpoint)
					}
					body = tc.fallback
				}
				if doc, ok := dst.(*boardPage); ok {
					*doc = boardPage(body)
					return nil
				}
				return json.Unmarshal([]byte(body), dst)
			})
			if len(items) != 1 || items[0] != tc.want {
				t.Fatalf("got %+v, want %+v", items, tc.want)
			}
			if failed := s.read(context.Background(), func(context.Context, string, any) error { return errors.New("offline") }); len(failed) > 0 {
				t.Fatal("offline response", failed)
			}
		})
	}
}
