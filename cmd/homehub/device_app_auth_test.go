package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func appFixture(t *testing.T, id, path, method string, body *bytes.Reader, auth string) (*App, Service, *url.URL, string, *http.Request) {
	t.Helper()
	bind := "{\"jellyfin\":\"http://192.168.2.5:8096\",\"peerbanhelper\":\"http://192.168.2.5:9898\"}"
	a := &App{origin: "http://portal.test", key: bytes.Repeat([]byte("k"), 32), appAuthOrigins: deviceAuthOrigins(bind)}
	base := "/p/" + id
	target, _ := url.Parse(a.appAuthOrigins[id])
	s := Service{ID: id, URL: target.String(), Mode: "adapt"}
	var data io.Reader
	if body != nil {
		data = body
	}
	r := httptest.NewRequest(method, "http://portal.test"+base+path, data)
	r.Header.Set("Authorization", auth)
	r.Header.Set("Referer", "http://portal.test"+base+"/web/")
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: cookieName, Value: "fixture-session"})
	return a, s, target, base, r
}

func TestScopedJellyWebAuth(t *testing.T) {
	const header = `MediaBrowser Client="Jellyfin Web", Device="Test browser", DeviceId="fixture", Version="10.11"`
	const tokenHeader = header + `, Token="test-only"`
	a, s, u, b, r := appFixture(t, "jellyfin", "/Users/AuthenticateByName", "POST", nil, header)
	if got := a.scopedAppAuth(r, s, u, b); got.header != header || got.pbhProof != "" {
		t.Fatal("native Jellyfin client metadata did not arrive")
	}
	r.URL.Path = b + "/Items"
	r.Method = "GET"
	r.Header.Set("Authorization", tokenHeader)
	if a.scopedAppAuth(r, s, u, b).header != tokenHeader {
		t.Fatal("scoped Jellyfin Web credential removed")
	}
	for _, v := range []string{"Basic abc", "Bearer fixture", "Digest x", "MediaBrowser Token=\"only\"",
		header + ", NotInProtocol=\"bad\"", header + `, Version="twice"`, header + ", Bearer bad", header + "\r\nOther: value"} {
		r.Header.Set("Authorization", v)
		if a.scopedAppAuth(r, s, u, b).header != "" {
			t.Fatal("wrong scheme or malformed field passed")
		}
	}
	r.Header.Set("Authorization", header)
	r.Header.Add("Authorization", header)
	if a.scopedAppAuth(r, s, u, b).header != "" {
		t.Fatal("duplicate header accepted")
	}
	for _, test := range []struct {
		name   string
		change func(*http.Request)
	}{
		{"connection field", func(r *http.Request) { r.Header.Add("Connection", "keep-alive, Authorization") }},
		{"foreign referer", func(r *http.Request) { r.Header.Set("Referer", "http://another.test"+b+"/web/") }},
		{"sibling referer", func(r *http.Request) { r.Header.Set("Referer", "http://portal.test/p/nas/web/") }},
		{"write with no origin or referer", func(r *http.Request) { r.Method = "POST"; r.Header.Del("Referer"); r.Header.Del("Origin") }},
		{"origin", func(r *http.Request) { r.Header.Set("Origin", "null") }},
		{"site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
		{"dest", func(r *http.Request) { r.Header.Set("Sec-Fetch-Dest", "iframe") }},
		{"other mount", func(r *http.Request) { r.URL.Path = "/p/other/Users/Me" }},
		{"static", func(r *http.Request) { r.URL.Path = b + "/web/test.js" }},
		{"root escape", func(r *http.Request) { r.URL.Path = b + "/Users/../api/other" }},
		{"encoded path", func(r *http.Request) { r.URL.RawPath = b + "/%55sers/Me" }},
		{"duplicate referer", func(r *http.Request) { r.Header.Add("Referer", r.Referer()) }},
		{"foreign redirect", func(r *http.Request) { r.URL.Path = b + "/../p/nas/Users/Me" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, _, _, req := appFixture(t, "jellyfin", "/Users/Me", "GET", nil, header)
			test.change(req)
			if a.scopedAppAuth(req, s, u, b).header != "" {
				t.Fatal("credentials passed")
			}
		})
	}
	_, _, _, _, r = appFixture(t, "jellyfin", "/Users/Me", "GET", nil, header)
	moved, _ := url.Parse("http://192.168.2.6:8096")
	if a.scopedAppAuth(r, s, moved, b).header != "" {
		t.Fatal("retargeted service accepted")
	}
	s.Mode = "direct"
	if a.scopedAppAuth(r, s, u, b).header != "" {
		t.Fatal("direct mode")
	}
	a.appAuthOrigins = nil
	s.Mode = "auto"
	if a.scopedAppAuth(r, s, u, b).header != "" {
		t.Fatal("must be explicit opt-in")
	}
}

func TestPBHNativeGrantDoesNotForwardAmbientAuth(t *testing.T) {
	const token = "fixture-only"
	hdr := "Bearer " + token
	input := []byte(`{"token":"fixture-only"}`)
	a, s, u, b, r := appFixture(t, "peerbanhelper", "/api/auth/login", "POST", bytes.NewReader(input), hdr)
	state := a.scopedAppAuth(r, s, u, b)
	if state.header != hdr || state.pbhProof == "" || strings.Contains(state.pbhProof, token) {
		t.Fatal("native PBH request not recognized")
	}
	got, e := io.ReadAll(r.Body)
	if e != nil || !bytes.Equal(got, input) {
		t.Fatal("login body changed")
	}
	response := func(code int, ct string, body string) *http.Response {
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
	}
	ok := response(200, "application/json", `{"success":true}`)
	state.finishPBH(a, r, ok, b)
	cs := ok.Cookies()
	if len(cs) != 1 || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteStrictMode || cs[0].Path != b+"/api/" || strings.Contains(cs[0].Value, token) {
		t.Fatal("wrong proof cookie")
	}
	_, _, _, _, next := appFixture(t, "peerbanhelper", "/api/general/global", "GET", nil, hdr)
	if a.scopedAppAuth(next, s, u, b).header != "" {
		t.Fatal("unenrolled bearer accepted")
	}
	next.AddCookie(cs[0])
	if a.scopedAppAuth(next, s, u, b).header != hdr {
		t.Fatal("enrolled app credential removed")
	}
	next.Header.Set("Authorization", "Bearer edge-fixture")
	if a.scopedAppAuth(next, s, u, b).header != "" {
		t.Fatal("unrelated ambient edge credential forwarded")
	}
	next.Header.Set("Authorization", hdr)
	next.Header.Del("Cookie")
	next.AddCookie(&http.Cookie{Name: cookieName, Value: "other-session"})
	next.AddCookie(cs[0])
	if a.scopedAppAuth(next, s, u, b).header != "" {
		t.Fatal("cross-session proof accepted")
	}
	_, _, _, _, next = appFixture(t, "peerbanhelper", "/dashboard", "GET", nil, hdr)
	next.AddCookie(cs[0])
	if a.scopedAppAuth(next, s, u, b).header != "" {
		t.Fatal("bearer forwarded to non-API page")
	}
	for _, resp := range []*http.Response{response(200, "application/json", `{"success":false}`), response(200, "application/json", "{}"), response(401, "application/json", `{"success":false}`), response(200, "text/html", "login"), response(302, "application/json", "")} {
		state.finishPBH(a, r, resp, b)
		if len(resp.Cookies()) > 0 {
			t.Fatal("failed login enrolled")
		}
	}
	for _, bad := range []string{`{"token":"wrong"}`, `{"token":"wrong","token":"fixture-only"}`, `{"TOKEN":"fixture-only"}`, `not-json`, `{}`, strings.Repeat("x", 8200)} {
		_, _, _, _, req := appFixture(t, "peerbanhelper", "/api/auth/login", "POST", bytes.NewReader([]byte(bad)), hdr)
		if st := a.scopedAppAuth(req, s, u, b); st.header != "" || st.pbhProof != "" {
			t.Fatal("unrelated credential accepted on login")
		}
		got, e := io.ReadAll(req.Body)
		if e != nil || string(got) != bad {
			t.Fatal("rejected input not forwarded intact")
		}
	}
}

func TestDeviceAuthBindingsValidate(t *testing.T) {
	for _, raw := range []string{"", `{"other":"http://192.168.2.5:8096"}`, `{"jellyfin":"https://example.com"}`, `{"jellyfin":"http://u:p@192.168.2.5:8096"}`, `{"jellyfin":"http://192.168.2.5/path"}`, `{"peerbanhelper":"http://192.168.2.5?q=1"}`, `{"jellyfin":"ftp://192.168.2.5"}`} {
		if len(deviceAuthOrigins(raw)) != 0 {
			t.Fatal("invalid auth target accepted")
		}
	}
	ok := map[string]string{"jellyfin": "http://192.168.2.5:8096", "peerbanhelper": "https://[fd00::5]:9898"}
	buf, _ := json.Marshal(ok)
	if len(deviceAuthOrigins(string(buf))) != 2 {
		t.Fatal("valid private origins rejected")
	}
}

func TestJellyfinBrowserOmitsRefererWithoutBroadeningOtherAuth(t *testing.T) {
	target, _ := url.Parse("http://192.168.2.5:8096")
	a := &App{origin: "http://portal.test", appAuthOrigins: map[string]string{"jellyfin": "http://192.168.2.5:8096"}}
	s := Service{ID: "jellyfin", Mode: "auto"}
	const media = `MediaBrowser Client="Jellyfin Web", Device="Edge", DeviceId="fixture", Version="10.11.5"`
	for _, tt := range []struct {
		method, path, format, origin, ref, site string
		want                                    bool
	}{
		{"POST", "/Users/AuthenticateByName", media, "http://portal.test", "", "", true},
		{"GET", "/Users/Me", media, "", "", "", true},
		{"GET", "/Playback/BitrateTest", media, "", "", "", true},
		{"GET", "/SyncPlay/List", media, "", "", "", true},
		{"POST", "/SyncPlay/List", media, "http://portal.test", "", "", false},
		{"GET", "/SyncPlay/Other", media, "", "", "", false},
		{"GET", "/Playback/BitrateTest", "Bearer other-edge-token", "", "", "", false},
		{"POST", "/Users/AuthenticateByName", media, "", "", "", false},
		{"POST", "/Users/AuthenticateByName", media, "null", "", "", false},
		{"POST", "/Users/AuthenticateByName", media, "http://portal.test", "http://portal.test/p/nas/", "", false},
		{"POST", "/Users/AuthenticateByName", media, "http://portal.test", "", "cross-site", false},
		{"POST", "/Users/AuthenticateByName", "Bearer other-edge-token", "http://portal.test", "", "", false},
		{"POST", "/web/anything", media, "http://portal.test", "", "", false},
	} {
		r := httptest.NewRequest(tt.method, "http://portal.test/p/jellyfin"+tt.path, nil)
		r.Header.Set("Authorization", tt.format)
		if tt.origin != "" {
			r.Header.Set("Origin", tt.origin)
		}
		if tt.ref != "" {
			r.Header.Set("Referer", tt.ref)
		}
		if tt.site != "" {
			r.Header.Set("Sec-Fetch-Site", tt.site)
		}
		if got := a.scopedAppAuth(r, s, target, "/p/jellyfin").header != ""; got != tt.want {
			t.Errorf("%v: got %t", tt, got)
		}
	}
}
