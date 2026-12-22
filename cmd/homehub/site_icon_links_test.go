package main

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

type iconTrip func(*http.Request) (*http.Response, error)

func (f iconTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPublicIconDiscovery(t *testing.T) {
	u, _ := url.Parse("https://pages.example.org/secret/path?code=hidden")
	page := `<base href="https://cdn.example.org/static/"><link rel=icon href="//127.0.0.1/x.ico"><link rel=icon href="http://example.org/lower.png"><link rel=icon href="//host.example.org:8888/icon"><link rel=icon href="bad.svg"><link rel="APPLE-TOUCH-ICON" href="logo.png?a=1&amp;b=2"><body><link rel=icon href="/ignored">`
	want := "https://cdn.example.org/static/logo.png?a=1&b=2"
	icons, _ := iconLinks([]byte(page), u, true)
	if !slices.Equal(icons, []string{want}) {
		t.Fatal(icons)
	}
	var calls []string
	client := &http.Client{Transport: iconTrip(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		data := "not an icon"
		if r.URL.Path == "/" {
			data = page
		}
		if r.URL.String() == want {
			data = "\x89PNG\r\n\x1a\n"
		}
		return &http.Response{StatusCode: 200, Request: r, Header: http.Header{"Content-Type": {"text/html; charset=UTF-8"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	root := "https://pages.example.org/"
	if got := discoverIcon(context.Background(), client, u, true); imageType(got) != "image/png" || !slices.Equal(calls, []string{root + "favicon.ico", root, want}) {
		t.Fatal(calls)
	}
	calls = nil
	if got := discoverIcon(context.Background(), client, u, false); got != nil || !slices.Equal(calls, []string{root + "favicon.ico"}) {
		t.Fatal(calls)
	}
}
