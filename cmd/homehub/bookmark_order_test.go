package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestBookmarkOrderAndUndo(t *testing.T) {
	a, c := navFixture(t)
	const route = "/api/bookmarks/order"
	const initial = `{"groups":[{"name":"Work"},{"name":"Private","hub":true,"visibility":"signed"}],"items":[{"group":"Work","title":"A","url":"https://one.example.org/"},{"group":"Private","title":"internal","url":"http://192.168.2.20/","visibility":"signed"},{"group":"Work","title":"B","url":"https://two.example.org/"}]}`
	if err := os.WriteFile(a.dataPath("bookmarks.json"), []byte(initial), 0600); err != nil {
		t.Fatal(err)
	}
	_, rev, err := a.bookmarks()
	if err != nil {
		t.Fatal(err)
	}
	original := rev
	const move = `{"kind":"bookmark","from":0,"to":2}`
	if navRequest(a, nil, route, move, rev).Code != 401 {
		t.Fatal("anonymous reorder")
	}
	for _, body := range []string{`{"kind":"bookmark","from":1,"to":2}`, `{"kind":"category","from":-1,"to":0}`, `{"kind":"category","to":0}`, `{"kind":"bookmark","from":0,"to":3}`} {
		if w := navRequest(a, c, route, body, rev); w.Code != 400 {
			t.Fatalf("%s accepted: %d", body, w.Code)
		}
	}
	update := func(body string) bookmarkCatalog {
		t.Helper()
		w := navRequest(a, c, route, body, rev)
		var result struct{ Revision string }
		saved, digest, err := a.bookmarks()
		if err != nil || w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Revision != digest || digest == rev {
			t.Fatal(w.Code, w.Body, err)
		}
		rev = digest
		return saved
	}
	changed := update(move)
	if changed.Items[0].Title != "B" || changed.Items[1].Title != "internal" || changed.Items[2].Title != "A" {
		t.Fatal("wrong positions")
	}
	if w := navRequest(a, c, route, move, original); w.Code != 409 {
		t.Fatal("stale move accepted")
	}
	restored := update(`{"kind":"bookmark","from":2,"to":0}`)
	if restored.Items[0].Title != "A" || restored.Items[1].Title != "internal" || restored.Items[2].Title != "B" {
		t.Fatal("undo")
	}
	groups := update(`{"kind":"category","from":0,"to":1}`)
	if !groups.Groups[0].Hub || strings.Contains(navRequest(a, nil, "/", "", "").Body.String(), "192.168.2.20") {
		t.Fatal("private group exposure")
	}
}
