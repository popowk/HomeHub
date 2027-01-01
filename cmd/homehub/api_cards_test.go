package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func cardFixture(t *testing.T) (*App, *http.Cookie, bookmark, bookmark) {
	t.Helper()
	a, c := navFixture(t)
	pub := bookmark{Group: "公共", Title: "导航站点", URL: "https://example.org/a?q=a&b=2"}
	private := bookmark{Group: "内部", Title: "后台", URL: "http://192.168.2.2:8123/dashboard", Visibility: "signed"}
	catalog := bookmarkCatalog{
		Groups: []bookmarkGroup{{Name: pub.Group}, {Name: private.Group, Visibility: "signed", Hub: true}},
		Items:  []bookmark{pub, private},
	}
	data, _ := json.Marshal(catalog)
	if err := writePrivate(a.dataPath("bookmarks.json"), data); err != nil {
		t.Fatal(err)
	}
	return a, c, pub, private
}
func TestBookmarkNotesVisibilityAndConflicts(t *testing.T) {
	a, c, pub, private := cardFixture(t)
	for _, path := range []string{"/api/cards", "/api/card-values", "/api/bookmark-note"} {
		if w := navRequest(a, nil, path, "{}", ""); w.Code != 401 {
			t.Fatalf("guest %s: %d", path, w.Code)
		}
	}
	for _, ref := range []string{pub.NavRef(), "b:" + a.privateLinkKey(c.Value, private.URL)} {
		post := func(note string, code int) {
			body, _ := json.Marshal(map[string]string{"ref": ref, "previous": "", "note": note})
			w := navRequest(a, c, "/api/bookmark-note", string(body), "")
			if w.Code != code {
				t.Fatalf("write %d %s", w.Code, w.Body)
			}
		}
		post(strings.Repeat("字", 2001), 400)
		post("private-annotation\n两行", 200)
		post("conflict", 409)
		w := navRequest(a, c, "/api/bookmark-note", "{\"ref\":\""+ref+"\"}", "")
		if !strings.Contains(w.Body.String(), "private-annotation") {
			t.Fatal("absent note", w.Code)
		}
	}
	for _, path := range []string{"/", "/api/direct-links", "/api/quick-sites"} {
		w := navRequest(a, c, path, "", "")
		if w.Code != 200 || strings.Contains(w.Body.String(), "private-annotation") {
			t.Fatalf("leak in %s", path)
		}
	}
	signed := navRequest(a, c, "/", "", "").Body.String()
	guest := navRequest(a, nil, "/", "", "").Body.String()
	if !strings.Contains(signed, "data-noted") || !strings.Contains(signed, pub.NavRef()) || strings.Contains(guest, "private-annotation") || strings.Contains(guest, "data-note") || strings.Contains(guest, "/api/") {
		t.Fatal("unexpected note visibility")
	}
}

func TestSharedIndexVisibilityAndNoteIsolation(t *testing.T) {
	a, cookie, pub, private := cardFixture(t)
	r := httptest.NewRequest("GET", a.origin+"/hub", nil)
	r.AddCookie(cookie)
	first, err := a.privateLinks(r)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := a.privateLinks(r); err != nil || again != first {
		t.Fatal("unchanged session did not reuse its index")
	}
	ref := "b:" + a.privateLinkKey(cookie.Value, private.URL)
	read := `{"ref":"` + ref + `"}`
	other := loginTestRequest(a, "").Result().Cookies()[0]
	if navRequest(a, other, "/api/bookmark-note", read, "").Code != 404 ||
		navRequest(a, cookie, "/link-icon/"+pub.NavRef()[2:], "", "").Code != 404 {
		t.Fatal("cross-session or navigation reference accepted")
	}
	write := `{"ref":"` + ref + `","previous":"","note":"updated"}`
	if navRequest(a, cookie, "/api/bookmark-note", write, "").Code != 200 || first.catalog.Items[1].Note != "" {
		t.Fatal("note edit changed the shared snapshot")
	}
	next, err := a.privateLinks(r)
	if err != nil || next == first || !next.sections[0].Items[0].HasNote {
		t.Fatal("new note was not visible")
	}
	catalog, rev, err := a.bookmarks()
	if err != nil {
		t.Fatal(err)
	}
	catalog.Groups[1].Visibility = "hidden"
	body, _ := json.Marshal(catalog)
	if navRequest(a, cookie, "/api/bookmarks", string(body), rev).Code != 200 {
		t.Fatal("could not hide group")
	}
	scope := a.currentCardScope(r)
	if _, problem := scope.endpoint(private.URL); problem == "" || scope.ref("site:"+private.URL) != "" ||
		navRequest(a, cookie, "/api/bookmark-note", read, "").Code != 404 {
		t.Fatal("old private permissions survived the edit")
	}
}

func TestAPICardStorageAndAccess(t *testing.T) {
	a, c, pub, private := cardFixture(t)
	scope := a.currentCardScope(func() *http.Request { r := httptest.NewRequest("GET", a.origin+"/", nil); r.AddCookie(c); return r }())
	for _, raw := range []string{"http://127.0.0.1/", "http://169.254.169.254/", "http://192.168.2.88", "https://192.168.2.88:8000", "https://example.org:90", "https://example.org/?access_token=a", "https://user@example.org", "http://example.org/", "http://[::1]"} {
		if _, problem := scope.endpoint(raw); problem == "" {
			t.Fatalf("invalid address accepted %s", raw)
		}
	}
	for _, raw := range []string{private.URL, "https://192.168.2.88/data", "https://example.org/data"} {
		if _, problem := scope.endpoint(raw); problem != "" {
			t.Fatalf("valid address blocked %s", raw)
		}
	}
	card := apiCard{Title: "MyStatus", Target: "site:" + pub.URL, URL: "https://192.168.2.88/status", Auth: "bearer", Token: "sample-credential", Interval: 60, Fields: []cardField{{"数量", "data.count", "个"}}}
	rev := "empty"
	post := func(action string, expected int) {
		b, _ := json.Marshal(map[string]any{"action": action, "revision": rev, "card": card})
		w := navRequest(a, c, "/api/cards", string(b), "")
		if w.Code != expected || strings.Contains(w.Body.String(), "sample-credential") {
			t.Fatalf("unexpected response %d %s", w.Code, w.Body)
		}
	}
	post("save", 200)
	post("save", 409)
	raw, err := os.ReadFile(a.dataPath(cardFile))
	if err != nil || bytes.Contains(raw, []byte(card.Token)) || bytes.Contains(raw, []byte(card.URL)) {
		t.Fatal("plaintext or missing file")
	}
	saved, newRev, err := a.readCards()
	if err != nil || len(saved) != 1 || saved[0].Token != card.Token {
		t.Fatal("restore failed")
	}
	card.ID = saved[0].ID
	card.Token = ""
	rev = newRev
	if w := navRequest(a, c, "/api/cards", "", ""); !strings.Contains(w.Body.String(), "\"hasToken\":true") || strings.Contains(w.Body.String(), "sample-credential") {
		t.Fatal("settings should redact credential")
	}
	signed := navRequest(a, c, "/", "", "").Body.String()
	if !strings.Contains(signed, card.Title) || strings.Contains(signed, card.URL) || strings.Contains(signed, "sample-credential") || strings.Contains(navRequest(a, nil, "/", "", "").Body.String(), card.Title) {
		t.Fatal("card visibility")
	}
	card.URL += "/moved"
	post("save", 400)
	card.URL = saved[0].URL
	card.Target = "site:" + private.URL
	post("save", 200)
	saved, rev, err = a.readCards()
	if err != nil || len(saved) != 1 || saved[0].Token != "sample-credential" {
		t.Fatal("missing retained credential")
	}
	if strings.Contains(navRequest(a, c, "/", "", "").Body.String(), card.Title) {
		t.Fatal("stale navigation cache")
	}
	if views := scope.views(saved, false); len(views) != 1 || views[0].Ref != "b:"+a.privateLinkKey(c.Value, private.URL) {
		t.Fatal("missing private binding")
	}
	if err = writePrivate(a.dataPath("bookmarks.json"), []byte("[]")); err != nil {
		t.Fatal(err)
	}
	if w := navRequest(a, c, "/api/card-values", "{\"id\":\""+card.ID+"\"}", ""); w.Code != 404 {
		t.Fatalf("removed binding %d", w.Code)
	}
	post("delete", 200)
	if got, _, e := a.readCards(); e != nil || len(got) != 0 {
		t.Fatal("not deleted")
	}
}
func TestAPICardExtractAndCache(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer sample-header" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected headers")
		}
		ioData := "{\"items\":[{\"ok\":false,\"count\":0,\"id\":1234567890123456789}],\"private\":\"ignore this\",\"echo\":\"sample-header\"}"
		w.Write([]byte(ioData))
	}))
	defer server.Close()
	c := apiCard{ID: "one", URL: server.URL, Interval: 30, Auth: "bearer", Token: "sample-header", Fields: []cardField{{"状态", "items[0].ok", ""}, {"数量", "items.0.count", "个"}, {"ID", "items[0].id", ""}, {"空", "missing", "个"}}}
	var cache cardCache
	var group sync.WaitGroup
	fetch := func() {
		defer group.Done()
		result := cache.get(context.Background(), []apiCard{c}, "v1", c, func() cardResult { return requestCard(context.Background(), server.Client(), c) })
		v := result.Values
		if len(v) != 4 || v[0].Value != "false" || v[1].Value != "0" || v[2].Value != "1234567890123456789" || v[3].Unit != "" {
			t.Error("field mismatch", result)
		}
	}
	for range 10 {
		group.Add(1)
		go fetch()
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal("expected one upstream fetch")
	}
	for _, data := range []string{"{}", "{} {}", "<html>", "[1]", strings.Repeat(" ", 1<<20+1)} {
		if extractCard(strings.NewReader(data), c).Error == "" {
			t.Fatal("expected failed extraction")
		}
	}
}
