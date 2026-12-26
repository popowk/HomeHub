package main

import (
	"bytes"
	"context"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

const itMobileRank = "https://m.ithome.com/rankm/"
const smzdmDailyPosts = "https://post.smzdm.com/rank/json_more/?unit=1"

type trendFetch func(context.Context, string, any) error

// Fetch only fixed ranking pages. Never follow links or request the individual
// articles. A challenge page with no matching entries is a source failure.
func (s trendSource) readRanking(ctx context.Context, get trendFetch) []trendItem {
	page := func(endpoint string) []trendItem {
		var raw boardPage
		if get(ctx, endpoint, &raw) != nil || len(raw) == 0 {
			return nil
		}
		doc, err := html.Parse(bytes.NewReader(raw))
		if err != nil {
			return nil
		}
		base, _ := url.Parse(endpoint)
		var items []trendItem
		for node := range doc.Descendants() {
			if node.Type != html.ElementNode {
				continue
			}
			var title, link string
			switch {
			case s.id == "smzdm" && rankClass(node, "feed-deal-card__body"):
				for el := range node.Descendants() {
					if el.Data == "a" && rankClass(el, "feed-deal-card__title-link") {
						title, link = rankText(el), rankAttr(el, "href")
					}
				}
				if price := rankChildText(node, "feed-deal-price__main"); price != "" && title != "" {
					title = strings.ReplaceAll(price, " ", "") + " · " + title
				}
			case endpoint == itMobileRank && rankClass(node, "placeholder"):
				title = rankChildText(node, "plc-title")
				for el := range node.Descendants() {
					if el.Data == "a" && rankAttr(el, "href") != "" {
						link = rankAttr(el, "href")
						break
					}
				}
			case s.id == "ithome" && node.Data == "a" && node.Parent != nil &&
				node.Parent.Parent != nil && rankAttr(node.Parent.Parent, "id") == "d-1":
				// d-2 and d-3 are separate weekly and monthly rankings.
				title, link = rankText(node), rankAttr(node, "href")
			default:
				continue
			}
			if title == "" || link == "" {
				continue
			}
			u, err := base.Parse(link)
			if err != nil || u.User != nil || u.Port() != "" {
				continue
			}
			if s.id == "smzdm" && (u.Hostname() != "www.smzdm.com" || !strings.HasPrefix(u.Path, "/p/")) {
				continue
			}
			if s.id == "ithome" && !strings.HasSuffix(u.Path, ".htm") {
				continue
			}
			items = append(items, trendItem{title, u.String()})
		}
		return s.clean(items)
	}
	if items := page(s.endpoint); len(items) > 0 {
		return items
	}
	if s.id == "ithome" {
		return page(itMobileRank)
	}

	// SMZDM's public daily community ranking is distinct from its deals.
	// The UI labels this fallback by the verified post host.
	var posts struct {
		Data []struct {
			Title string
			Link  string `json:"jump_link"`
		}
	}
	if get(ctx, smzdmDailyPosts, &posts) != nil {
		return nil
	}
	var items []trendItem
	for _, post := range posts.Data {
		u, err := url.Parse(post.Link)
		if err == nil && u.Hostname() == "post.smzdm.com" &&
			(strings.HasPrefix(u.Path, "/p/") || strings.HasPrefix(u.Path, "/talk/p/")) {
			items = append(items, trendItem{post.Title, post.Link})
		}
	}
	return s.clean(items)
}

func rankAttr(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func rankClass(n *html.Node, name string) bool {
	return slices.Contains(strings.Fields(rankAttr(n, "class")), name)
}

func rankText(n *html.Node) string {
	var b strings.Builder
	for child := range n.Descendants() {
		if child.Type == html.TextNode {
			b.WriteString(child.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func rankChildText(n *html.Node, class string) string {
	for child := range n.Descendants() {
		if rankClass(child, class) {
			return rankText(child)
		}
	}
	return ""
}
