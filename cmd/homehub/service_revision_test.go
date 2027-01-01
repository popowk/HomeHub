package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServicesRevisionPreventsStaleDraftOverwrite(t *testing.T) {
	const origin = "https://hub.fixture.test"
	a := &App{file: filepath.Join(t.TempDir(), "services.json"), origin: origin, secure: true, key: []byte("isolated test key")}
	nas := Service{ID: "nas", Name: " Keep NAS ", URL: "https://10.1.2.9/", Mode: adaptiveMode, Group: " Keep ", TopNav: "on"}
	nas.TLSPin = strings.Repeat("a", 64)
	nas.TLSPinTarget = devicePinTarget(nas)
	a.mu.Lock()
	err := a.saveLocked([]Service{nas})
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("test", until)
	payload := until.Format(time.RFC3339) + ".test"
	request := func(method string, ss any, expected string, auth bool) *httptest.ResponseRecorder {
		b, e := json.Marshal(ss)
		if e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest(method, origin+"/api/config", bytes.NewReader(b))
		if method == http.MethodPost {
			r.Header.Set("Origin", origin)
		}
		if expected != "" {
			r.Header.Set(serviceRevisionHeader, expected)
		}
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: payload + "." + a.sign(payload)})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	read := func() string {
		t.Helper()
		w := request(http.MethodGet, nil, "", true)
		rev := w.Header().Get(serviceRevisionHeader)
		if w.Code != 200 || !validServiceRevision(rev) || strings.Contains(w.Body.String(), rev) {
			t.Fatalf("revision unavailable in header or changes legacy JSON, status %d", w.Code)
		}
		return rev
	}
	rev := read()
	if w := request(http.MethodGet, nil, "", false); w.Code != 401 || w.Header().Get(serviceRevisionHeader) != "" || strings.Contains(w.Body.String(), rev) {
		t.Fatal("revision exposed without login")
	}
	draft := nas
	draft.TLSPin = ""
	draft.TLSPinTarget = ""
	q := Service{ID: "qbit", Name: "New download", URL: "http://10.1.2.10:8080/", Mode: "direct"}
	j := Service{ID: "jellyfin", Name: "Stale media", URL: "http://10.1.2.10:8096/", Mode: "direct"}
	if w := request(http.MethodPost, []Service{draft, q}, "invalid", true); w.Code != 400 {
		t.Fatalf("invalid revision: %d", w.Code)
	}
	if w := request(http.MethodPost, []Service{draft, q}, rev, true); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if rev == read() {
		t.Fatal("revision did not change")
	}
	before, e := os.ReadFile(a.file)
	if e != nil {
		t.Fatal(e)
	}
	if w := request(http.MethodPost, []Service{draft, j}, rev, true); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale batch: %d", w.Code)
	}
	after, e := os.ReadFile(a.file)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("stale batch touched the file", e)
	}
	var saved []Service
	if json.Unmarshal(after, &saved) != nil || len(saved) != 2 || saved[0] != nas || saved[1] != q {
		t.Fatal("existing objects or the successful addition were lost")
	}
	if w := request(http.MethodPost, []Service{draft, q, j}, "", true); w.Code != 200 {
		t.Fatalf("legacy save: %d", w.Code)
	}

	// Unchanged URLs belong to the matching ID and revision, even after reordering.
	current := read()
	reordered := json.RawMessage(`[{"id":"qbit","keep_url":true,"name":"Media","mode":"direct"},{"id":"nas","keep_url":true,"name":"NAS","mode":"adapt"},{"id":"jellyfin","name":"Video","mode":"direct","url":"http://10.1.2.11:8096/new/"}]`)
	for _, tc := range []struct {
		body json.RawMessage
		rev  string
		code int
	}{
		{reordered, "", 400},
		{reordered, rev, 412},
		{json.RawMessage(`[{"id":"missing","name":"New","mode":"direct","keep_url":true}]`), current, 400},
		{json.RawMessage(`[{"id":"nas","name":"NAS","mode":"adapt","url":"https://10.1.2.9/","keep_url":true}]`), current, 400},
		{json.RawMessage(`[{"id":"nas","name":"NAS","mode":"adapt","keep_url":true,"extra":1}]`), current, 400},
	} {
		if w := request(http.MethodPost, tc.body, tc.rev, true); w.Code != tc.code || current != read() {
			t.Fatalf("invalid update got %d, want %d with no changes", w.Code, tc.code)
		}
	}
	if w := request(http.MethodPost, reordered, current, true); w.Code != 200 {
		t.Fatalf("reuse failed: %d %s", w.Code, w.Body.String())
	}
	got := a.serviceSnapshot()
	if len(got) != 3 || got[0].URL != q.URL || got[0].Name != "Media" || got[1].URL != nas.URL || got[1].TLSPin != nas.TLSPin ||
		got[2].URL != "http://10.1.2.11:8096/new/" {
		t.Fatal("address, binding or order lost")
	}
}

func TestRevisionBoundAccountSave(t *testing.T) {
	a, cookie := navFixture(t)
	box := a.services[0]
	post := func(path, body, rev string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", a.origin+path, strings.NewReader(body))
		r.Header.Set("Origin", a.origin)
		r.Header.Set("Content-Type", "application/json")
		if rev != "" {
			r.Header.Set(serviceRevisionHeader, rev)
		}
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: got %d, want %d", path, w.Code, code)
		}
		return w
	}
	const login = "/api/device-login"
	const account = `{"id":"box","mode":"adapt","password":"fixture"}`
	before := serviceRevision(a.services)
	w := post("/api/config", `[{"id":"box","mode":"adapt","name":"Renamed","keep_url":true}]`, before, 200)
	current := w.Header().Get(serviceRevisionHeader)
	if current == before || current != serviceRevision(a.services) {
		t.Fatal("config response must identify exactly the saved draft")
	}
	post(login, account, "", 409)
	post(login, account, before, 412)
	post(login, account, "broken", 400)
	post(login, `{"id":"box","mode":"direct","remove":true}`, current, 409)
	post(login, `{"id":"box","remove":true}`, current, 400)
	post(login, `{"id":"box","mode":"adapt","url":"https://10.1.1.5","remove":true}`, current, 400)
	post(login, account, current, 200)
	post(login, `{"id":"box","mode":"adapt","remove":true}`, before, 412)
	if _, ok := a.savedLogin(box); !ok {
		t.Fatal("stale removal changed a saved login")
	}
	post(login, `{"id":"box","mode":"adapt","remove":true}`, current, 200)
	if _, ok := a.savedLogin(box); ok {
		t.Fatal("account not cleared")
	}
}
