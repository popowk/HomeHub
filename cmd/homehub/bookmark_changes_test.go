package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBookmarkChangesAreAtomicAndScoped(t *testing.T) {
	a, cookie := navFixture(t)
	const path = "/api/bookmarks/changes"
	const initial = `{"groups":[{"name":"Public"},{"name":"My","hub":true,"visibility":"signed"}],"items":[{"title":"A","url":"https://example.org/","group":"Public","note":"preserve"},{"title":"LAN","url":"http://10.0.1.5:8080/","group":"My","note":"secret"}]}`
	_, rev, _ := a.bookmarks()
	if w := navRequest(a, cookie, "/api/bookmarks", initial, rev); w.Code != 200 {
		t.Fatal(w.Code)
	}
	_, rev, _ = a.bookmarks()
	const rename = `{"items":[{"index":0,"set":{"title":"B"}}]}`
	if w := navRequest(a, nil, path, rename, rev); w.Code != 401 {
		t.Fatal("guest write", w.Code)
	}
	w := navRequest(a, cookie, path, rename, rev)
	items, current, err := a.bookmarks()
	if w.Code != 200 || err != nil || current == rev || !strings.Contains(w.Body.String(), current) ||
		strings.Contains(w.Body.String(), "direct_links") || len(items.Items) != 2 || items.Items[0].Title != "B" ||
		items.Items[0].Note != "preserve" || items.Items[1].Note != "secret" {
		t.Fatal("rename changed unrelated data or returned private rows")
	}
	if w := navRequest(a, cookie, path, rename, rev); w.Code != 409 {
		t.Fatal("stale edit", w.Code)
	}
	for _, bad := range []string{
		`{}`, `{"items":[{}]}`, `{"groups":[{"index":0,"remove":true}]}`,
		`{"items":[{"index":0,"set":{"extra":1}}]}`,
		`{"items":[{"index":0,"set":{"url":"http://10.0.1.6"}}]}`,
		`{"items":[{"index":0,"set":{"title":"new"}},{"index":0,"remove":true}]}`,
		`{"items":[{"index":-1,"remove":true}]}`, `{"items":[{"index":4,"set":{}}]}`,
		`{"items":[{"index":0,"remove":true,"set":{}}]}`,
	} {
		w := navRequest(a, cookie, path, bad, current)
		if _, v, _ := a.bookmarks(); w.Code != 400 || v != current {
			t.Fatal("invalid patch persisted", bad, w.Code)
		}
	}
	const mixed = `{"items":[{"index":0,"remove":true},{"index":1,"set":{"note":"","title":"Private"}},{"index":2,"set":{"title":"C","url":"https://example.net/","group":"More"}}],"groups":[{"index":2,"set":{"name":"More"}}],"links":true}`
	w = navRequest(a, cookie, path, mixed, current)
	items, current, err = a.bookmarks()
	var result struct {
		Links []hubSection `json:"direct_links"`
	}
	if w.Code != 200 || err != nil || len(items.Items) != 2 || items.Items[0].Note != "" || items.Items[1].Title != "C" ||
		json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Links) != 1 || len(result.Links[0].Items) != 1 ||
		result.Links[0].Items[0].Title != "Private" || result.Links[0].Items[0].URL != "http://10.0.1.5:8080/" {
		t.Fatal("bad batch", w.Code)
	}
	w = navRequest(a, cookie, path, `{"groups":[{"index":1,"set":{"visibility":"hidden"}}],"links":true}`, current)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"direct_links":[]`) {
		t.Fatal("hidden bookmarks remained visible", w.Code)
	}
}
