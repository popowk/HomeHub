package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Fixture only: emulate LuCI dispatcher's POST, 302 and path-scoped HttpOnly
// session, using a loopback upstream and an in-process HomeHub transport.
func TestLuCIAuthenticatedRedirectRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		name, origin, nativeLocation string
		secure                       bool
	}{
		{"LAN-HTTP-8098-path-redirect", "http://10.231.149.10:8098", "/cgi-bin/luci/admin/status/overview", false},
		{"HTTPS-absolute-redirect", "https://luci-fixture.test", "http://10.231.149.20/cgi-bin/luci/admin/status/overview", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const mount = "/p/openwrt"
			const luCIPath = "/cgi-bin/luci"
			const destination = luCIPath + "/admin/status/overview"
			const upstreamOrigin = "http://10.231.149.20"
			const fixtureCookieName = "sysauth_http"
			const fixtureCookieValue = "luci-generated-fixture-session"
			var mu sync.Mutex
			var upstreamMethods []string
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				upstreamMethods = append(upstreamMethods, r.Method)
				mu.Unlock()
				if r.Host != "10.231.149.20" || r.URL.Path != destination || r.URL.RawQuery != "" {
					t.Errorf("unexpected fixture upstream routing: method %s, path %q", r.Method, r.URL.Path)
					http.Error(w, "fixture routing mismatch", 500)
					return
				}
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cf-Access-Jwt-Assertion") != "" {
					t.Error("HomeHub or edge authorization header reached LuCI")
				}
				switch r.Method {
				case http.MethodPost:
					if len(r.Cookies()) != 0 || r.Header.Get("Origin") != upstreamOrigin || r.Referer() != upstreamOrigin+destination {
						t.Error("unexpected session or origin at fixture login")
					}
					if err := r.ParseForm(); err != nil || r.PostForm.Get("luci_username") != "fixture-user" || r.PostForm.Get("luci_password") != "fixture-only" {
						t.Error("synthetic form values not forwarded")
						http.Error(w, "fixture form mismatch", 400)
						return
					}
					http.SetCookie(w, &http.Cookie{Name: fixtureCookieName, Value: fixtureCookieValue, Path: luCIPath, HttpOnly: true, SameSite: http.SameSiteStrictMode})
					w.Header().Set("Location", tt.nativeLocation)
					w.WriteHeader(http.StatusFound)
				case http.MethodGet:
					cookies := r.Cookies()
					if len(cookies) != 1 || cookies[0].Name != fixtureCookieName || cookies[0].Value != fixtureCookieValue {
						t.Error("redirect did not use exactly the original LuCI fixture session")
						http.Error(w, "fixture session missing", 401)
						return
					}
					_, _ = fmt.Fprint(w, "LuCI fixture authenticated")
				default:
					http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
				}
			}))
			defer fixture.Close()
			a := &App{origin: tt.origin, secure: tt.secure, key: []byte("luci-local-regression-only"),
				services: []Service{{ID: "openwrt", Name: "Synthetic LuCI", URL: upstreamOrigin + "/", Mode: "auto"}}}
			if !tt.secure {
				if err := a.setAppLAN(lanHTTPSettings{Origin: tt.origin, Subnet: "10.231.149.0/24"}, false); err != nil {
					t.Fatal(err)
				}
			}
			tr := a.upstreamTransport()
			defer tr.CloseIdleConnections()
			tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				if address != "10.231.149.20:80" {
					return nil, fmt.Errorf("non-fixture upstream forbidden")
				}
				return (&net.Dialer{}).DialContext(ctx, network, fixture.Listener.Addr().String())
			}
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			a.addSession("fixture-luci", until)
			part := until.Format(time.RFC3339) + ".fixture-luci"
			jar, err := cookiejar.New(nil)
			if err != nil {
				t.Fatal(err)
			}
			entry, err := url.Parse(tt.origin + mount + destination)
			if err != nil {
				t.Fatal(err)
			}
			jar.SetCookies(entry, []*http.Cookie{
				{Name: cookieName, Value: part + "." + a.sign(part), Path: "/", Secure: tt.secure, HttpOnly: true},
				{Name: encodeServiceCookie("nas", fixtureCookieName), Value: "other-device-fixture", Path: mount + "/", Secure: tt.secure},
			})
			var redirectCount int
			client := &http.Client{Jar: jar, Transport: luciFixtureRoundTrip(func(request *http.Request) (*http.Response, error) {
				r := request.Clone(request.Context())
				// net/http's client leaves Host empty on a relative redirect;
				// its wire transport and HTTP server restore it from the URL.
				if r.Host == "" {
					r.Host = r.URL.Host
				}
				if tt.secure {
					// NewRequest's TLS state mirrors an HTTPS browser ingress.
					r.TLS = httptest.NewRequest(r.Method, entry.String(), nil).TLS
				}
				r.RemoteAddr = "10.231.149.11:42000"
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				reply := w.Result()
				reply.Request = request
				if request.Method == http.MethodPost && reply.StatusCode == http.StatusFound {
					cookies := reply.Cookies()
					if len(cookies) != 1 {
						t.Errorf("expected only one scoped LuCI cookie; got %d", len(cookies))
					} else {
						c := cookies[0]
						if c.Name != encodeServiceCookie("openwrt", fixtureCookieName) || c.Value != fixtureCookieValue || c.Path != mount+luCIPath || c.Domain != "" || !c.HttpOnly || c.Secure != tt.secure || c.SameSite != http.SameSiteStrictMode {
							t.Error("browser-side cookie scope or flags changed")
						}
					}
				}
				return reply, nil
			}), CheckRedirect: func(r *http.Request, via []*http.Request) error {
				redirectCount++
				if redirectCount != 1 || len(via) != 1 || r.Method != http.MethodGet || r.URL.String() != entry.String() {
					return fmt.Errorf("unexpected LuCI redirect: %s", r.Method)
				}
				return nil
			}}
			form := url.Values{"luci_username": {"fixture-user"}, "luci_password": {"fixture-only"}}
			req, err := http.NewRequest(http.MethodPost, entry.String(), strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Origin", tt.origin)
			req.Header.Set("Referer", entry.String())
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.Header.Set("Authorization", "fixture-edge-value")
			req.Header.Set("Cf-Access-Jwt-Assertion", "fixture-edge-value")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil || resp.StatusCode != 200 || string(body) != "LuCI fixture authenticated" || redirectCount != 1 {
				t.Fatalf("authenticated mounted redirect failed: HTTP %d, %d redirects; homehub_reason=%q; synthetic body=%q", resp.StatusCode, redirectCount, resp.Header.Get("X-HomeHub-Auth-Reason"), body)
			}
			for _, path := range []string{"/", "/cgi-bin/luci/", "/p/nas/cgi-bin/luci/"} {
				dst := entry.ResolveReference(&url.URL{Path: path})
				for _, cookie := range jar.Cookies(dst) {
					if cookie.Name == encodeServiceCookie("openwrt", fixtureCookieName) {
						t.Error("LuCI cookie escaped its mount")
					}
				}
			}
			mu.Lock()
			got := append([]string{}, upstreamMethods...)
			mu.Unlock()
			if !reflect.DeepEqual(got, []string{http.MethodPost, http.MethodGet}) {
				t.Errorf("unintended upstream operations: %v", got)
			}
		})
	}
}

type luciFixtureRoundTrip func(*http.Request) (*http.Response, error)

func (f luciFixtureRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
