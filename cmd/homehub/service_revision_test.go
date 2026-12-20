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
	request := func(method string, ss []Service, expected string, auth bool) *httptest.ResponseRecorder {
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
}
