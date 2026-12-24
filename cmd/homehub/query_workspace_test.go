package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRootRouteIsolation(t *testing.T) {
	const public = "https://one.example"
	a := &App{origin: "http://192.168.2.3:8098", key: []byte("unit"), services: []Service{
		{ID: "ha", Name: "Home Assistant", URL: "http://192.168.2.4/", Mode: "auto"},
		{ID: "nas", Name: "Disk", URL: "http://192.168.2.5/", Mode: "adapt"},
		{ID: "local", Name: "LAN", URL: "http://192.168.2.6/", Mode: "direct"},
	}}
	session := pinTestSession(t, a)
	defer a.cancelSessionLocked("fixture")
	// Two in-memory HTTP peers, including the real ReverseProxy header path.
	tr := a.upstreamTransport()
	tr.DisableKeepAlives = true
	tr.DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		c, d := net.Pipe()
		d.SetDeadline(time.Now().Add(4 * time.Second))
		go func() {
			defer d.Close()
			r, e := http.ReadRequest(bufio.NewReader(d))
			if e != nil {
				return
			}
			io.Copy(io.Discard, r.Body)
			r.Body.Close()
			id := "ha"
			if addr == "192.168.2.5:80" {
				id = "nas"
			}
			if strings.Contains(r.RequestURI, "hh=") || r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Forwarded-Prefix") != "" || r.Header.Get("X-HomeHub-Application-Auth") != "" || strings.Contains(r.Referer(), "hh=") {
				fmt.Fprint(d, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
				return
			}
			if r.URL.Path == dsmListCGI && id == "nas" {
				fmt.Fprint(d, "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\nConnection: close\r\n\r\nfixture")
				return
			}
			if r.URL.Path == "/start" {
				fmt.Fprint(d, "HTTP/1.1 302 Found\r\nLocation: /auth/authorize?v=2\r\nConnection: close\r\n\r\n")
				return
			}
			if r.URL.Path == "/" {
				fmt.Fprintf(d, "HTTP/1.1 200 OK\r\nReferrer-Policy: no-referrer\r\nContent-Type: text/html\r\nSet-Cookie: sid=%s; Path=/; HttpOnly\r\nConnection: close\r\n\r\n<html><head><script type=module src=/ui.js></script></head></html>", id)
				return
			}
			fmt.Fprintf(d, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nConnection: close\r\n\r\n%s|%s|%s|%s", id, r.RequestURI, r.Header.Get("Cookie"), r.Header.Get("Authorization"))
		}()
		return c, nil
	}
	var jar []*http.Cookie
	do := func(method, path, ref, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, a.origin+path, nil)
		r.RemoteAddr = "192.168.2.7:51000"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Host", "one.example")
		r.Header.Set("X-Forwarded-For", "192.0.2.10")
		r.Header.Set("Origin", public)
		if ref != "" {
			r.Header.Set("Referer", public+ref)
		}
		if r.URL.Path == dsmListCGI {
			r.Header.Set("Sec-Fetch-Dest", "image")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Sec-Fetch-Mode", "no-cors")
		}
		r.Header.Set("Authorization", "Bearer ambient")
		if auth != "" {
			r.Header.Set("X-HomeHub-Application-Auth", auth)
		}
		if session != nil {
			r.AddCookie(session)
		}
		for _, c := range jar {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	var config struct {
		Routes map[string]string `json:"device_routes"`
		DDNS   bool              `json:"ddns_panel"`
	}
	if err := json.Unmarshal(do("GET", "/api/config", "/hub", "").Body.Bytes(), &config); err != nil || len(config.Routes) != 2 || config.DDNS || config.Routes["local"] != "" {
		t.Fatal("routes", err)
	}
	for id, tag := range config.Routes {
		if !routeRE.MatchString(tag) {
			t.Fatal("label")
		}
		w := do("GET", "/?hh="+tag, "/?device="+id, "")
		cookies := w.Result().Cookies()
		if w.Code != 200 || len(cookies) != 1 || cookies[0].Path != "/" || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Value != id || w.Header().Get("Referrer-Policy") != "same-origin" || !strings.Contains(w.Body.String(), "/ui.js?hh="+tag) || !strings.Contains(w.Body.String(), "__hh_bridge=1&amp;hh="+tag) {
			t.Fatal("device document", w.Code, w.Body.String())
		}
		jar = append(jar, cookies...)
	}
	var wg sync.WaitGroup
	for id, tag := range config.Routes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				u := "/api/config?a=1&a=%2B"
				w := do("POST", u+"&hh="+tag, "/?hh="+tag, tag+" Bearer device")
				want := id + "|" + u + "|sid=" + id + "|"
				if id == "ha" {
					want += "Bearer device"
				}
				if w.Code != 200 || w.Body.String() != want {
					t.Errorf("%d %q != %q", w.Code, w.Body.String(), want)
					return
				}
			}
		}()
	}
	wg.Wait()
	thumb := dsmListCGI + "?api=SYNO.Core.Package.Thumb&method=get&name=Test&SynoToken=fixture"
	nasRef := "/?hh=" + config.Routes["nas"]
	for _, path := range []string{thumb, thumb + "&hh=" + config.Routes["nas"], strings.Replace(thumb, "Thumb", "Thumb.Server", 1) + "&link=1"} {
		w := do("GET", path, nasRef, "")
		if w.Code != 200 || w.Body.String() != "fixture" || w.Header().Get("Location") != "" || strings.Join(w.Header().Values("Cache-Control"), ",") != "private, max-age=60, must-revalidate" || !strings.Contains(w.Header().Get("Vary"), "Cookie, Referer") {
			t.Fatal("thumbnail", w.Code, w.Header())
		}
	}
	for _, path := range []string{thumb + "&method=delete", thumb + "&other=1", strings.Replace(thumb, "Thumb", "List", 1)} {
		if w := do("GET", path, nasRef, ""); w.Code != 307 {
			t.Fatal("non-thumbnail fallback", w.Code)
		}
	}
	if w := do("POST", thumb, nasRef, ""); w.Code != 409 {
		t.Fatal("unrouted POST", w.Code)
	}
	if w := do("POST", thumb+"&hh="+config.Routes["nas"], nasRef, ""); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("POST must not be cached", w.Code)
	}
	if w := do("GET", thumb, "/?hh="+config.Routes["ha"], ""); w.Code != 307 {
		t.Fatal("wrong device", w.Code)
	}
	tag := config.Routes["ha"]
	ref := "/?hh=" + tag
	for _, tc := range []struct {
		method, path, from string
		code               int
		loc                string
	}{
		{"GET", "/start?hh=" + tag, ref, 302, "/auth/authorize?v=2&hh=" + tag},
		{"GET", "/auth/authorize?v=1", ref, 307, "/auth/authorize?v=1&hh=" + tag},
		{"GET", "/ui.js", ref, 307, "/ui.js?hh=" + tag},
		{"GET", "/?__hh_bridge=1&hh=" + tag, ref, 200, ""},
		{"GET", "/?device=ha", "/hub", 200, ""},
		{"POST", "/api/config", ref, 409, ""},
		{"GET", "/login?hh=" + tag, "/?hh=" + config.Routes["nas"], 403, ""},
		{"GET", "/api/websocket?hh=" + tag + "&hh=" + tag, "", 400, ""},
		{"GET", "/api/websocket?h%68=" + tag, "", 400, ""},
		{"GET", "/api/websocket?hh=ha", "", 400, ""},
		{"GET", "/api/websocket?hh=" + tag, "", 200, ""},
	} {
		w := do(tc.method, tc.path, tc.from, "")
		if w.Code != tc.code || w.Header().Get("Location") != tc.loc {
			t.Error(tc.path, w.Code, w.Header().Get("Location"))
		}
	}
	a.services[0].URL = "http://192.168.2.10/"
	if w := do("GET", ref, "", ""); w.Code != 403 {
		t.Error("stale route", w.Code)
	}
	session = nil
	if w := do("GET", ref, "", ""); w.Code != 401 {
		t.Error("guest", w.Code)
	}
}

func TestRootLinks(t *testing.T) {
	base, _ := url.Parse("http://192.168.2.5:5000/a/b")
	tag := "nas." + strings.Repeat("b", 22)
	out := string(queryHTML([]byte(`<head><script type="module" src="./a.js"></script><link href="/a.css?v=1"></head><body><form action="/login"><img src="https://other.test/img"><a href="#a">go</a></form></body>`), tag, serviceCookiePrefix(tag), base))
	for _, part := range []string{"/a/a.js?hh=" + tag, "/a.css?v=1&amp;hh=" + tag, "/login?hh=" + tag, `src="https://other.test/img"`, `href="#a"`, `type="importmap"`} {
		if !strings.Contains(out, part) {
			t.Error(part, out)
		}
	}
	if strings.Contains(out, "/p/") || strings.Count(out, "__hh_bridge") != 1 {
		t.Fatal(out)
	}
	css := string(rewriteRefs([]byte("p{background:url(../b.svg#x)}"), queryCSS, tag, base))
	if !strings.Contains(css, "/b.svg?hh="+tag+"#x") {
		t.Error(css)
	}
}

// Exercise the real 101 tunnel, not only the browser-side URL constructor.
// A pipe replaces both listeners so nothing reaches an external device.
type rootSocketRecorder struct {
	*httptest.ResponseRecorder
	conn net.Conn
}

func (w rootSocketRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}
func TestRootSocketUpgrade(t *testing.T) {
	a, _ := workspaceFixture(t)
	session := pinTestSession(t, a)
	defer a.cancelSessionLocked("fixture")
	tr := a.upstreamTransport()
	tr.DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
		up, down := net.Pipe()
		down.SetDeadline(time.Now().Add(5 * time.Second))
		go func() {
			defer down.Close()
			br := bufio.NewReader(down)
			req, e := http.ReadRequest(br)
			if e != nil || req.RequestURI != "/api/websocket" || req.Header.Get("Upgrade") != "websocket" || req.Header.Get("Origin") != "http://"+req.Host || req.Header.Get("Cookie") != "" {
				return
			}
			fmt.Fprint(down, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			io.Copy(down, io.MultiReader(strings.NewReader(addr+"\n"), br))
		}()
		return up, nil
	}
	var clients []net.Conn
	var readers []*bufio.Reader
	for _, s := range a.services[:2] {
		r := httptest.NewRequest("GET", a.origin+"/api/websocket", nil)
		r.AddCookie(session)
		r.URL.RawQuery = "hh=" + a.routeLabel(r, s)
		r.Header.Set("Origin", a.origin)
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
		c, d := net.Pipe()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		defer c.Close()
		rec := rootSocketRecorder{httptest.NewRecorder(), d}
		go func() { defer d.Close(); a.ServeHTTP(rec, r) }()
		reader := bufio.NewReader(c)
		resp, err := http.ReadResponse(reader, r)
		if err != nil || resp.StatusCode != 101 {
			t.Fatalf("upgrade failed %v", err)
		}
		line, _ := reader.ReadString('\n')
		u, _ := url.Parse(s.URL)
		want := u.Host
		if u.Port() == "" {
			want += ":80"
		}
		if strings.TrimSpace(line) != want {
			t.Fatalf("socket reached %q, expected %q", line, want)
		}
		clients = append(clients, c)
		readers = append(readers, reader)
	}
	for i, c := range clients {
		if _, err := fmt.Fprintf(c, "message-%d\n", i); err != nil {
			t.Fatal(err)
		}
	}
	for i, reader := range readers {
		if line, e := reader.ReadString('\n'); e != nil || line != fmt.Sprintf("message-%d\n", i) {
			t.Fatal("mixed device streams", line, e)
		}
	}
	a.authMu.Lock()
	a.cancelSessionLocked("fixture")
	a.authMu.Unlock()
	for _, reader := range readers {
		if _, err := reader.ReadByte(); err != io.EOF {
			t.Fatal("session cancellation did not close device stream", err)
		}
	}
}

func TestRootJellyfinArtworkReferrer(t *testing.T) {
	doc, _ := url.Parse("http://192.168.2.5:8096/web/")
	src := []byte("<head><meta content='no-referrer' name='referrer'><meta name='other' content='no-referrer'></head>")
	for _, id := range []string{"jellyfin", "jellyfin2", "nas"} {
		out := string(queryHTML(src, id+"."+strings.Repeat("a", 22), "hhp_", doc))
		if strings.Contains(out, "same-origin") != (id == "jellyfin") || !strings.Contains(out, "name='other' content='no-referrer'") {
			t.Fatalf("unexpected referrer for %s: %s", id, out)
		}
	}
}

func TestRootQBitFragmentIcons(t *testing.T) {
	doc, _ := url.Parse("http://192.168.2.5:8095/views/transferlist.html")
	src := []byte("<img src='images/tags.svg'><img src='extra.svg'><script src='images/other.js'></script>")
	for _, id := range []string{"qbit", "nas"} {
		tag := id + "." + strings.Repeat("a", 22)
		out := string(queryHTML(src, tag, "hhp_", doc))
		if strings.Contains(out, "/views/images/tags.svg?hh=") != (id == "nas") || !strings.Contains(out, "/images/tags.svg?hh="+tag) || !strings.Contains(out, "/views/extra.svg?hh="+tag) || !strings.Contains(out, "/views/images/other.js?hh="+tag) {
			t.Fatal(out)
		}
	}
}

func TestDSMThumbnailCacheExclusions(t *testing.T) {
	for _, tc := range []struct {
		code int
		k, v string
	}{
		{403, "Content-Type", "image/png"}, {200, "Content-Type", "application/json"}, {200, "Content-Type", "image/svg+xml"},
		{200, "Set-Cookie", "sid=fixture"}, {200, "Cache-Control", "private, no-store"}, {200, "Cache-Control", "max-age=5"},
		{200, "Cache-Control", "no-cache"}, {200, "Content-Disposition", "attachment"}, {200, "Pragma", "no-cache"},
	} {
		h := http.Header{}
		h.Set("Content-Type", "image/png")
		h.Set(tc.k, tc.v)
		w := httptest.NewRecorder()
		w.Header().Set("Cache-Control", "no-store")
		if cacheDSMThumbnail(w, &http.Response{Header: h, StatusCode: tc.code}) || w.Header().Get("Cache-Control") != "no-store" {
			t.Error(tc.k, tc.v)
		}
	}
}
