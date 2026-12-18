package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Production ServeHTTP and ReverseProxy, but all sockets end at loopback
// fixtures. No real login, token, LAN service, DNS or external call.
func TestAppAuthMountedNativeFlows(t *testing.T) {
	const jf = `MediaBrowser Client="Jellyfin Web", Device="Browser", DeviceId="fixture", Version="9"`
	const media = jf + `, Token="fixture-only"`
	const bearer = "Bearer fixture-only"
	calls := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, e := r.Cookie(cookieName); e == nil {
			t.Error("hub cookie reached upstream")
		}
		if _, e := r.Cookie(pbhProofCookie); e == nil {
			t.Error("PBH proof reached upstream")
		}
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("transport credential reached upstream")
		}
		// Each completed exchange is observed synchronously by the test caller.
		switch r.URL.Path {
		case "/Users/AuthenticateByName":
			if r.Method != "POST" || r.Header.Get("Authorization") != jf {
				http.Error(w, "Missing client metadata", 400)
				return
			}
			var body struct {
				Username string
				Pw       string
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Username != "fixture" || body.Pw != "fixture-only" {
				http.Error(w, "Invalid fixture", 400)
				return
			}
			fmt.Fprint(w, `{"AccessToken":"fixture-only"}`)
		case "/Users/Me":
			if r.Header.Get("Authorization") != media {
				http.Error(w, "No session", 401)
				return
			}
			fmt.Fprint(w, `{"Name":"Fixture"}`)
		case "/api/auth/login":
			body, _ := io.ReadAll(r.Body)
			if r.Header.Get("Authorization") != bearer || string(body) != `{"token":"fixture-only"}` {
				http.Error(w, "Invalid", 401)
				return
			}
			fmt.Fprint(w, `{"success":true}`)
		case "/api/general/global":
			if r.Header.Get("Authorization") != bearer {
				http.Error(w, "No session", 401)
				return
			}
			fmt.Fprint(w, `{"success":true,"data":{}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	one := "http://192.168.2.5:8096"
	two := "http://192.168.2.5:9898"
	a := &App{secure: true, origin: "https://portal.test", key: bytes.Repeat([]byte{42}, 32), services: []Service{{ID: "jellyfin", Name: "J", URL: one, Mode: "adapt"}, {ID: "peerbanhelper", Name: "P", URL: two + "/dashboard", Mode: "auto"}}, appAuthOrigins: map[string]string{"jellyfin": one, "peerbanhelper": two}}
	a.transportOnce.Do(func() {
		a.proxyTransport = &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", u.Host)
		}}
	})
	defer a.proxyTransport.CloseIdleConnections()
	until := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	if !a.addSession("test", until) {
		t.Fatal("session")
	}
	part := until.Format(time.RFC3339) + ".test"
	sess := &http.Cookie{Name: cookieName, Value: part + "." + a.sign(part)}
	req := func(id, path, m, header, body string, cookie *http.Cookie) *http.Response {
		r := httptest.NewRequest(m, "https://portal.test/p/"+id+path, strings.NewReader(body))
		r.Header.Set("Authorization", header)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://portal.test")
		if id != "jellyfin" {
			r.Header.Set("Referer", "https://portal.test/p/"+id+"/app")
		} else if m == http.MethodGet {
			r.Header.Del("Origin") // Jellyfin's no-referrer, same-origin GET
		}
		r.Header.Set("Proxy-Authorization", "Basic fixture-only")
		r.AddCookie(sess)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		calls++
		return w.Result()
	}
	if resp := req("jellyfin", "/Users/AuthenticateByName", "POST", jf, `{"Username":"fixture","Pw":"fixture-only"}`, nil); resp.StatusCode != 200 {
		t.Fatalf("Jellyfin login %d", resp.StatusCode)
	}
	if resp := req("jellyfin", "/Users/Me", "GET", media, "", nil); resp.StatusCode != 200 {
		t.Fatalf("Jellyfin current user %d", resp.StatusCode)
	}
	if resp := req("peerbanhelper", "/api/general/global", "GET", bearer, "", nil); resp.StatusCode != 401 {
		t.Fatal("unbound bearer allowed")
	}
	pres := req("peerbanhelper", "/api/auth/login", "POST", bearer, `{"token":"fixture-only"}`, nil)
	cs := pres.Cookies()
	if pres.StatusCode != 200 || len(cs) != 1 || cs[0].Name != pbhProofCookie || !cs[0].Secure {
		t.Fatalf("PBH login code=%d cookies=%d", pres.StatusCode, len(cs))
	}
	if resp := req("peerbanhelper", "/api/general/global", "GET", bearer, "", cs[0]); resp.StatusCode != 200 {
		t.Fatalf("PBH post-login %d", resp.StatusCode)
	}
	if resp := req("peerbanhelper", "/api/general/global", "GET", "Bearer different-edge-fixture", "", cs[0]); resp.StatusCode != 401 {
		t.Fatal("other bearer forwarded")
	}
	if calls != 6 {
		t.Fatal("flow incomplete")
	}
}
