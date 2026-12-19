package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdaptiveHTMLOnlyRewritesStaticSelectedDeviceURLs(t *testing.T) {
	target, _ := url.Parse("http://192.168.2.5:5000")
	input := []byte(`<!DOCTYPE html><head><base href="/webman/"><link href='/ui/style.css?x=1&amp;y=2' rel="stylesheet">
<script>const root = "/api"; const x = '<a href="/evil">';</script><script src=//192.168.2.5:5000/webman/main.js></script>
<STYLE>.foo {background:url(/bg.png)}</STYLE><!-- <a href='/not-a-tag'> -->
</head><body><form method=POST action=/webman/login.cgi><input name=password><input type=submit formaction="/login">
<a href="/webman/index.cgi#news">link</a><img src="//external.invalid/image"><img src="/p/nas/ready">
<a href="next">next</a><textarea><a href="/not-a-link"></textarea></form></body></html>`)
	got, changed := adaptDeviceHTMLWithQuickstart(input, target, "/p/nas", "")
	if !changed {
		t.Fatal("expected HTML to be transformed")
	}
	for _, want := range []string{
		`<!DOCTYPE html>`, `href="/p/nas/webman/"`, `href="/p/nas/ui/style.css?x=1&amp;y=2"`, `src="/p/nas/webman/main.js"`,
		`action="/p/nas/webman/login.cgi"`, `formaction="/p/nas/login"`, `href="/p/nas/webman/index.cgi#news"`,
		`<script>const root = "/api"; const x = '<a href="/evil">';</script>`, `<STYLE>.foo {background:url(/bg.png)}</STYLE>`,
		`<!-- <a href='/not-a-tag'> -->`, `src="//external.invalid/image"`, `src="/p/nas/ready"`, `href="next"`,
		`<textarea><a href="/not-a-link"></textarea>`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("missing %q", want)
		}
	}
	if out, changed := adaptDeviceHTMLWithQuickstart([]byte{0x80, 0xff}, target, "/p/nas", ""); changed || !bytes.Equal(out, []byte{0x80, 0xff}) {
		t.Fatal("non UTF-8 passed through tokenizer")
	}
}

func TestAdaptiveResponsePreservesLargeDocumentsAndDownloads(t *testing.T) {
	target, _ := url.Parse("http://192.168.2.5:5000")
	small := strings.Repeat(`<a href="/file">download</a>`, 2)
	large := strings.Repeat(small, maxAdaptiveHTML/len(small)+1)
	for _, c := range []struct {
		name, input, contentType, disposition string
		size                                  int64
	}{
		{"unknown-size large streaming HTML", large, "text/html", "", -1},
		{"HTML download", small, "text/html", "attachment; filename=foo.html", int64(len(small))},
		{"CSS stays as received", small, "text/css", "", int64(len(small))},
		{"unsupported charset", small, "text/html; charset=GBK", "", int64(len(small))},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: 200, Request: httptest.NewRequest("GET", "http://example.test/", nil), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(c.input)), ContentLength: c.size}
			resp.Header.Set("Content-Type", c.contentType)
			resp.Header.Set("Content-Disposition", c.disposition)
			if err := adaptDeviceResponseWithWorkspace(resp, target, "/p/nas", false); err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || string(b) != c.input {
				t.Fatalf("body not preserved: %v, %d bytes", err, len(b))
			}
		})
	}
}

func TestAdaptiveProxyAuthenticatedSeparateDevices(t *testing.T) {
	upstream := func(id string, requests *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cf-Access-Jwt-Assertion") != "" {
				t.Error("edge identity reached target")
			}
			if _, e := r.Cookie(cookieName); e == nil {
				t.Error("HomeHub session reached target")
			}
			switch r.URL.Path {
			case "/":
				w.Header().Set("Content-Type", "text/html")
				w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
				w.Header().Set("X-Frame-Options", "DENY")
				w.Header().Set("Etag", "upstream")
				io.WriteString(w, `<link rel="stylesheet" href="/style.css"><form action="/login" method="POST"><input name="password"></form>`)
			case "/login":
				if r.Method != "POST" || r.Header.Get("Origin") != "http://"+r.Host {
					t.Error("native form did not reach its selected upstream")
				}
				http.SetCookie(w, &http.Cookie{Name: "shared-name", Value: id, Path: "/", HttpOnly: true})
				w.Header().Set("Location", "/dashboard")
				w.WriteHeader(302)
			case "/dashboard":
				cookies := r.Cookies()
				if len(cookies) != 1 || cookies[0].Name != "shared-name" || cookies[0].Value != id {
					t.Errorf("unexpected upstream cookie scope for %s", id)
				}
				io.WriteString(w, id)
			case "/style.css":
				w.Header().Set("Content-Type", "text/css")
				io.WriteString(w, "/* untouched CSS */")
			default:
				http.NotFound(w, r)
			}
		}))
	}
	var ik, nasRequests atomic.Int32
	iKuai, nas := upstream("ikuai", &ik), upstream("nas", &nasRequests)
	defer iKuai.Close()
	defer nas.Close()
	a := &App{services: []Service{{ID: "ikuai", Name: "iKuai", URL: iKuai.URL, Mode: adaptiveMode}, {ID: "nas", Name: "NAS", URL: nas.URL, Mode: adaptiveMode}}, key: []byte("test-key"), origin: "https://hub", secure: true}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	session := &http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)}
	req := func(method, path, origin string, signedIn bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://hub"+path, nil)
		if signedIn {
			r.AddCookie(session)
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("Authorization", "Bearer edge")
		r.Header.Set("Cf-Access-Jwt-Assertion", "edge")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	for _, c := range []struct {
		name, method, path, origin string
		signedIn                   bool
		status                     int
	}{
		{"unauthenticated", "GET", "/p/ikuai/", "", false, 401},
		{"unknown device", "GET", "/p/unknown/", "", true, 404},
		{"opaque origin", "POST", "/p/nas/login", "null", true, 403},
		{"decoded traversal", "GET", "/p/nas/%2e%2e/login", "", true, 400},
	} {
		w := req(c.method, c.path, c.origin, c.signedIn)
		if w.Code != c.status || ik.Load() != 0 || nasRequests.Load() != 0 {
			t.Fatalf("%s: attempted upstream or got %d", c.name, w.Code)
		}
	}
	var cookies []*http.Cookie
	for _, id := range []string{"ikuai", "nas"} {
		page := req("GET", "/p/"+id+"/", "", true)
		if page.Code != 200 || !strings.Contains(page.Body.String(), `href="/p/`+id+`/style.css"`) ||
			!strings.Contains(page.Body.String(), `action="/p/`+id+`/login"`) ||
			page.Header().Get("Content-Security-Policy") != "default-src 'self'; frame-ancestors 'none'" ||
			page.Header().Get("X-Frame-Options") != "DENY" || page.Header().Get("Etag") != "" {
			t.Fatal(page.Code, page.Header(), page.Body.String())
		}
		if w := req("GET", "/p/"+id+"/style.css", "", true); w.Code != 200 || w.Body.String() != "/* untouched CSS */" {
			t.Fatal("resource request did not reach selected device", w.Code)
		}
		login := req("POST", "/p/"+id+"/login", "https://hub", true)
		if login.Code != 302 || login.Header().Get("Location") != "/p/"+id+"/dashboard" {
			t.Fatal(login.Code, login.Header())
		}
		if cs := login.Result().Cookies(); len(cs) == 1 && cs[0].Secure && cs[0].HttpOnly && cs[0].Path == "/p/"+id+"/" && cs[0].Name == encodeServiceCookie(id, "shared-name") {
			cookies = append(cookies, cs[0])
		} else {
			t.Fatalf("unexpected cookie attributes: %v", cs)
		}
	}
	for _, id := range []string{"ikuai", "nas"} {
		w := req("GET", "/p/"+id+"/dashboard", "", true, cookies...)
		if w.Code != 200 || w.Body.String() != id {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
