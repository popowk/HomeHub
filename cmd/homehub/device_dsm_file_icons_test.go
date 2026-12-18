package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const knownFileIcon = dsmFileIconRoot + "folder.png"

func dsmImageFixture(t *testing.T, plainLAN bool) (*App, func(string, string, bool) *http.Request) {
	t.Helper()
	a, _ := workspaceFixture(t)
	origin := shellTestOrigin
	if plainLAN {
		origin = "http://192.168.2.3:8098"
		a.origin, a.secure = origin, false
		if err := a.setAppLAN(lanHTTPSettings{Origin: origin, Subnet: "192.168.2.0/24"}, false); err != nil {
			t.Fatal(err)
		}
	}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("dsm_test_session", until)
	token := until.Format(time.RFC3339) + ".dsm_test_session"
	return a, func(method, requestPath string, loggedIn bool) *http.Request {
		r := httptest.NewRequest(method, origin+requestPath, nil)
		r.RemoteAddr = "192.168.2.8:12000"
		r.Header.Set("Referer", origin+"/p/nas/?private=must-not-be-copied")
		r.Header.Set("Accept", "image/avif,image/webp,image/png,image/*,*/*;q=0.8")
		if !plainLAN {
			r.Header.Set("Sec-Fetch-Dest", "image")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Sec-Fetch-Mode", "no-cors")
		}
		if loggedIn {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
		}
		return r
	}
}

func TestDSMFileIconRedirectOnlyUsesAuthorizedNASProxy(t *testing.T) {
	for _, ipEntry := range []bool{false, true} {
		t.Run(fmt.Sprintf("LAN_HTTP=%v", ipEntry), func(t *testing.T) {
			a, request := dsmImageFixture(t, ipEntry)
			var calls atomic.Int32
			// Trace the old root request and browser's same-origin redirect
			// separately. Only the canonical /p/nas request reaches DSM.
			dev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != knownFileIcon || r.URL.RawQuery != "v=7.2.2-72806" {
					t.Error("unexpected URL reached NAS fixture")
				}
				if _, err := r.Cookie(cookieName); err == nil {
					t.Error("HomeHub session leaked to DSM")
				}
				w.Header().Set("Content-Type", "image/png")
				w.Header().Set("X-Frame-Options", "SAMEORIGIN")
				fmt.Fprint(w, "fixture PNG")
			}))
			defer dev.Close()
			a.upstreamTransport().DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr != "192.168.2.5:5000" {
					return nil, fmt.Errorf("unexpected dial endpoint")
				}
				return (&net.Dialer{}).DialContext(ctx, network, dev.Listener.Addr().String())
			}
			r := request("GET", knownFileIcon+"?v=7.2.2-72806", true)
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			location := w.Header().Get("Location")
			if w.Code != 307 || location != "/p/nas"+knownFileIcon+"?v=7.2.2-72806" ||
				w.Header().Get("Cache-Control") != "no-store" || calls.Load() != 0 {
				t.Fatalf("unsafe redirect: %d %q calls=%d", w.Code, location, calls.Load())
			}
			w = httptest.NewRecorder()
			a.ServeHTTP(w, request("GET", location, true))
			if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" ||
				w.Header().Get("X-Frame-Options") != "SAMEORIGIN" || calls.Load() != 1 {
				t.Fatalf("existing proxy did not deliver the image unchanged: %d, %v, calls=%d", w.Code, w.Header(), calls.Load())
			}
			w = httptest.NewRecorder()
			a.ServeHTTP(w, request("GET", location, false))
			if w.Code != 401 || calls.Load() != 1 {
				t.Fatalf("redirect target could bypass authentication: %d calls=%d", w.Code, calls.Load())
			}
		})
	}
}

func TestDSMFileIconRetinaSameAuthorization(t *testing.T) {
	for _, plainLAN := range []bool{false, true} {
		a, request := dsmImageFixture(t, plainLAN)
		for _, basename := range dsmFileIconNames {
			path := dsmRetinaFileIconRoot + basename + "?v=7.2.2-72806"
			w := httptest.NewRecorder()
			a.ServeHTTP(w, request(http.MethodGet, path, true))
			if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != "/p/nas"+path ||
				w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("2x %s LAN HTTP=%v: %d %v", basename, plainLAN, w.Code, w.Header())
			}
		}
	}
}

func TestDSMFileIconRedirectFailsClosed(t *testing.T) {
	a, request := dsmImageFixture(t, false)
	for _, row := range []struct {
		name, method, path string
		auth               bool
		change             func(*http.Request)
	}{
		{"unsigned", "GET", knownFileIcon, false, nil},
		{"post", "POST", knownFileIcon, true, nil},
		{"non-icon", "GET", dsmFileIconRoot + "not-reviewed.png", true, nil},
		{"unknown retina icon", "GET", dsmRetinaFileIconRoot + "not-reviewed.png", true, nil},
		{"unknown density", "GET", "/webman/modules/FileBrowser/images/3x/files_ext/folder.png", true, nil},
		{"unsigned retina icon", "GET", dsmRetinaFileIconRoot + "folder.png", false, nil},
		{"retina alias", "GET", dsmRetinaFileIconRoot + "%66older.png", true, nil},
		{"retina icon from non-NAS document", "GET", dsmRetinaFileIconRoot + "folder.png", true, func(r *http.Request) {
			r.Header.Set("Referer", shellTestOrigin+"/p/openwrt/")
		}},
		{"device login", "GET", "/webman/login", true, nil},
		{"alternate spelling", "GET", dsmFileIconRoot + "%66older.png", true, nil},
		{"unverified version query", "GET", knownFileIcon + "?v=1&another=2", true, nil},
		{"empty version", "GET", knownFileIcon + "?v=", true, nil},
		{"encoded version", "GET", knownFileIcon + "?v=1%2F2", true, nil},
		{"referrer unknown", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Del("Referer") }},
		{"referrer different device", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Set("Referer", shellTestOrigin+"/p/openwrt/") }},
		{"referrer origin only", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Set("Referer", shellTestOrigin+"/") }},
		{"referrer other origin", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Set("Referer", "https://other.example/p/nas/") }},
		{"navigation", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Set("Sec-Fetch-Dest", "document") }},
		{"unverified fetch metadata on HTTPS", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Del("Sec-Fetch-Dest") }},
		{"opaque fetch", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
		{"protocol upgrade", "GET", knownFileIcon, true, func(r *http.Request) { r.Header.Set("Upgrade", "websocket") }},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := request(row.method, row.path, row.auth)
			if row.change != nil {
				row.change(r)
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code == 307 || w.Header().Get("Location") != "" {
				t.Fatalf("unexpected redirect: %d %v", w.Code, w.Header())
			}
		})
	}

	delete(a.deviceWorkspaces, "nas")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, request("GET", knownFileIcon, true))
	if w.Code != 404 {
		t.Fatalf("unregistered workspace got icon redirect: %d", w.Code)
	}

	a, request = dsmImageFixture(t, true)
	r := request("GET", knownFileIcon, true)
	r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	w = httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("ambiguous plain-HTTP navigation got icon redirect: %d", w.Code)
	}
}
