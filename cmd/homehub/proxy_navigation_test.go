package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAdaptiveDefaultPortsStayOnSelectedDevice(t *testing.T) {
	for _, tc := range []struct{ saved, emitted, want string }{
		{"https://192.168.2.1", "https://192.168.2.1:443/login", "/p/router/login"},
		{"https://192.168.2.1:443", "//192.168.2.1/menu", "/p/router/menu"},
		{"http://192.168.2.2", "http://192.168.2.2:80/cgi-bin/luci/", "/p/router/cgi-bin/luci/"},
		{"http://[fd00::1]:80", "http://[fd00::1]/login", "/p/router/login"},
		{"https://192.168.2.1", "https://192.168.2.1:444/login", ""},
		{"http://192.168.2.2", "https://192.168.2.2:443/login", ""},
		{"http://192.168.2.2", "http://192.168.2.3:80/login", ""},
		{"http://192.168.2.2:8000", "http://192.168.2.2:80/login", ""},
	} {
		t.Run(tc.emitted, func(t *testing.T) {
			device, _ := url.Parse(tc.saved)
			link, modified := scopeAdaptiveURL(tc.emitted, device, "/p/router")
			if tc.want == "" {
				if modified || link != tc.emitted {
					t.Fatal("unrelated static URL rewritten:", link)
				}
			} else if !modified || link != tc.want {
				t.Errorf("link = %q, %v; want %q", link, modified, tc.want)
			}
			for _, mode := range []string{"auto", adaptiveMode} {
				got, err := rewriteLocation(tc.emitted, device, device, "/p/router", mode)
				if tc.want == "" {
					if err == nil {
						t.Errorf("unrelated redirect accepted: %q (%s)", got, mode)
					}
				} else if err != nil || got != tc.want {
					t.Errorf("redirect = %q, %v; want %q (%s)", got, err, tc.want, mode)
				}
			}
		})
	}
}

func TestDeviceRefreshNavigationThroughPortal(t *testing.T) {
	const csp = "default-src 'self'; frame-ancestors 'none'"
	const doc = `<!doctype html><html><head><META HTTP-EQUIV="Refresh" content="0; URL='/web/start?view=2&amp;sort=name'"></head><body>Starting device</body></html>`
	device := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(cookieName); err == nil {
			t.Error("portal credential reached upstream")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", csp)
		w.Header().Set("X-Frame-Options", "DENY")
		switch r.URL.Path {
		case "/":
			io.WriteString(w, doc)
		case "/web/start":
			if r.URL.Query().Get("view") != "2" || r.URL.Query().Get("sort") != "name" {
				t.Error("lost device query")
			}
			w.Header().Set("Refresh", "0; url=/dashboard#home")
			io.WriteString(w, "<html><body>Loading</body></html>")
		case "/dashboard":
			io.WriteString(w, "<html><body><h1>Device ready</h1></body></html>")
		case "/untouched":
			w.Header().Set("Cache-Control", "private, no-transform")
			w.Header().Set("Refresh", "0; url=/dashboard")
			io.WriteString(w, `<html><body><a href="/device">Device</a></body></html>`)
		case "/not-a-navigation":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Refresh", "0; url=/dashboard")
			fmt.Fprint(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer device.Close()
	const origin = "https://hub.test"
	a := &App{origin: origin, secure: true, key: []byte("test-key"), services: []Service{{ID: "router", Name: "Fixture", URL: device.URL, Mode: adaptiveMode, TopNav: "on"}}}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("test", until)
	token := until.Format(time.RFC3339) + ".test"
	request := func(path string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", origin+path, nil)
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		if auth {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	if w := request("/p/router/", false); w.Code != 401 {
		t.Fatalf("logged out: %d", w.Code)
	}
	first := request("/p/router/", true)
	if first.Code != 200 || !strings.Contains(first.Body.String(), "/p/router/web/start?view=2&amp;sort=name") {
		t.Errorf("meta refresh not scoped: %s", first.Body.String())
	}
	second := request("/p/router/web/start?view=2&sort=name", true)
	if got := second.Header().Get("Refresh"); got != "0; url=/p/router/dashboard#home" {
		t.Errorf("HTTP refresh not scoped: %q", got)
	}
	last := request("/p/router/dashboard", true)
	if !strings.Contains(last.Body.String(), "Device ready") {
		t.Errorf("missing destination: %d", last.Code)
	}
	for _, w := range []*httptest.ResponseRecorder{first, second, last} {
		if w.Code != 200 || strings.Count(w.Body.String(), `id="homehub-device-top-nav"`) != 1 || w.Header().Get("Content-Security-Policy") != csp || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Error("navigation or original browser policy missing")
		}
	}
	unchanged := request("/p/router/untouched", true)
	if got := unchanged.Body.String(); got != `<html><body><a href="/device">Device</a></body></html>` {
		t.Errorf("no-transform changed: %s", got)
	}
	if unchanged.Header().Get("Refresh") != "0; url=/dashboard" || !noTransform(unchanged.Header()) {
		t.Error("no-transform directive or untouched refresh missing")
	}
	if w := request("/p/router/not-a-navigation", true); w.Header().Get("Refresh") != "0; url=/dashboard" || w.Body.String() != `{"ok":true}` {
		t.Error("non-HTML response changed")
	}
}

func TestOnlyUnambiguousDeviceRefreshIsAdapted(t *testing.T) {
	target, _ := url.Parse("https://192.168.2.1")
	for _, tc := range []struct{ value, want string }{
		{"0; URL='/login?next=1#pane'", "0; url=/p/router/login?next=1#pane"},
		{" 1.5 ; url = \"//192.168.2.1:443/status\"", "1.5; url=/p/router/status"},
		{"0", ""}, {"0; URL=relative.html", ""}, {"0; URL=#this", ""}, {"0; url=/p/router/login", ""},
		{"0; url=https://192.168.2.2/dashboard", ""}, {"0;URL=http://192.168.2.1/home", ""},
		{"0; URL=//192.168.2.1:8443/home", ""}, {"0; url='/open' junk", ""}, {"not a delay;URL=/x", ""},
		{"0; url=/x\nmore", ""}, {"0;URL=javascript:other()", ""},
	} {
		got, ok := scopeDeviceRefresh(tc.value, target, "/p/router")
		if tc.want == "" {
			if ok || got != tc.value {
				t.Errorf("%q unexpectedly changed: %q", tc.value, got)
			}
		} else if !ok || got != tc.want {
			t.Errorf("%q = %q,%v; want %q", tc.value, got, ok, tc.want)
		}
	}
	for _, doc := range []string{
		`<head><meta name="description" content="0;url=/home"></head>`,
		`<head><meta http-equiv="other" http-equiv="refresh" content="0;url=/home"></head>`,
		`<head><base href="//other.invalid/site"><meta http-equiv="refresh" content="0;url=/home"></head>`,
		`<head><meta http-equiv="refresh" content="0;url=/home"><base href="//other.invalid/site"></head>`,
		`<template><meta http-equiv="refresh" content="0;url=/home"></template>`,
		`<svg><meta http-equiv="refresh" content="0;url=/home"/></svg>`,
		`<script>let text='<meta http-equiv="refresh" content="0;url=/home">'</script>`,
	} {
		out, ok := adaptDeviceHTMLWithQuickstart([]byte(doc), target, "/p/router", "")
		if ok || string(out) != doc {
			t.Errorf("ambiguous/inert content changed: %s", out)
		}
	}
	for _, doc := range []string{
		`<head><meta http-equiv="refresh" content="0;url=/home" content="0;url=/ignored"></head>`,
		`<head><base href="/web/"><meta http-equiv="refresh" content="0;url=/home"></head>`,
		`<head><base href="https://192.168.2.1:443/web/"><meta http-equiv="refresh" content="0;url=/home"></head>`,
	} {
		out, ok := adaptDeviceHTMLWithQuickstart([]byte(doc), target, "/p/router", "")
		if !ok || !strings.Contains(string(out), "0; url=/p/router/home") {
			t.Errorf("same-device refresh not scoped: %s", out)
		}
	}
}
