package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const qbitROFixtureRows = `[{"name":"测试 <sample>","state":"downloading","progress":0.25,"dlspeed":12,"upspeed":3,"save_path":"/secret-fixture","tracker":"secret-tracker","hash":"secret-hash"}]`
const qbitROFixtureRates = `{"dl_info_speed":42,"up_info_speed":7,"dl_info_data":999}`

func qbitROTestConfig(t *testing.T, h http.HandlerFunc) qbitROConfig {
	t.Helper()
	s := httptest.NewTLSServer(h)
	t.Cleanup(s.Close)
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	return qbitROConfig{Addr: netip.MustParseAddrPort(s.Listener.Addr().String()), Roots: pool}
}
func qbitROTestDevice(t *testing.T, c qbitROConfig) *qbitRODevice {
	t.Helper()
	d, e := newQBitRODevice(c)
	if e != nil {
		t.Fatalf("register: %v", e)
	}
	t.Cleanup(d.http.CloseIdleConnections)
	return d
}
func qbitROTestLogin(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: "SID", Value: "only-a-fixture", Path: "/", HttpOnly: true})
	fmt.Fprint(w, "Ok.")
}
func qbitROTestJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	fmt.Fprint(w, body)
}

func TestQBitROSessionAndProjection(t *testing.T) {
	for _, tc := range []struct {
		label, name, configured string
		status                  int
	}{
		{"v50", "SID", "", 200}, {"v52", "QBT_SID_8080", "", 204}, {"custom", "TestInstanceSID", "TestInstanceSID", 204},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var lock sync.Mutex
			var calls []string
			c := qbitROTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				lock.Lock()
				calls = append(calls, r.Method+" "+r.URL.RequestURI())
				lock.Unlock()
				if r.TLS == nil || r.Header.Get("Origin") != "https://"+r.Host || !strings.HasPrefix(r.Host, "example.com:") {
					t.Error("incorrect TLS origin, DNS pin or Host")
					return
				}
				if r.Header.Get("Authorization") != "" {
					t.Error("unexpected Authorization header")
					return
				}
				if r.URL.Path == qbitROLogin {
					if r.Method != "POST" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" || r.FormValue("username") != "sample-user" || r.FormValue("password") != "sample +& pass" {
						t.Error("bad login request")
						return
					}
					http.SetCookie(w, &http.Cookie{Name: "load_balancer", Value: "never-forward", Path: "/"})
					http.SetCookie(w, &http.Cookie{Name: tc.name, Value: "owned-session", Path: "/", HttpOnly: true})
					w.WriteHeader(tc.status)
					if tc.status == 200 {
						fmt.Fprint(w, "Ok.")
					}
					return
				}
				if len(r.Cookies()) != 1 || r.Cookies()[0].Name != tc.name || r.Cookies()[0].Value != "owned-session" {
					t.Error("incorrect cookie binding")
					return
				}
				switch r.URL.RequestURI() {
				case qbitROTasks:
					qbitROTestJSON(w, qbitROFixtureRows)
				case qbitRORates:
					qbitROTestJSON(w, qbitROFixtureRates)
				case qbitROLogout:
					w.WriteHeader(200)
				default:
					t.Error("unexpected upstream route")
				}
			})
			c.TLSName = "example.com"
			c.CookieName = tc.configured
			d := qbitROTestDevice(t, c)
			s, e := d.Login(t.Context(), "sample-user", "sample +& pass")
			if e != nil {
				t.Fatal(e)
			}
			snap, e := s.Snapshot(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			if len(snap.Tasks) != 1 || snap.Tasks[0] != (qbitROTask{"测试 <sample>", "downloading", .25, 12, 3}) || snap.Rates != (qbitRORate{42, 7}) {
				t.Fatalf("unexpected projection: %+v", snap)
			}
			raw, e := json.Marshal(snap)
			if e != nil {
				t.Fatal(e)
			}
			for _, secret := range []string{"secret-", "owned-session", "sample-user", "save_path", "dl_info_data", "<sample>"} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("unwanted data in typed output: %s", secret)
				}
			}
			if e = s.Logout(t.Context()); e != nil {
				t.Fatal(e)
			}
			if result, e := s.Snapshot(t.Context()); result != nil || !errors.Is(e, errQBitROAuth) {
				t.Fatal("local revocation failed")
			}
			if e = s.Logout(t.Context()); e != nil {
				t.Fatal(e)
			}
			lock.Lock()
			defer lock.Unlock()
			want := "POST " + qbitROLogin + ";GET " + qbitROTasks + ";GET " + qbitRORates + ";POST " + qbitROLogout
			if strings.Join(calls, ";") != want {
				t.Fatalf("unexpected requests: %q", calls)
			}
		})
	}
}

func TestQBitRORegistrationAndVerifiedTLS(t *testing.T) {
	for _, s := range []string{"0.0.0.0:123", "169.254.169.254:80", "8.8.8.8:443", "[ff00::1]:443", "127.0.0.1:0", "[fe80::1%lo0]:443"} {
		c := qbitROConfig{Addr: netip.MustParseAddrPort(s)}
		if _, e := newQBitRODevice(c); !errors.Is(e, errQBitROConfig) {
			t.Fatal("unregistered/unsafe endpoint accepted", s)
		}
	}
	var served atomic.Int32
	c := qbitROTestConfig(t, func(w http.ResponseWriter, _ *http.Request) { served.Add(1); qbitROTestLogin(w) })
	for _, name := range []string{"http://localhost", "evil/other", "x:1234", ".bad", "10.0.0.50", "127.0.0.1:80", "*.example.com"} {
		bad := c
		bad.TLSName = name
		if _, e := newQBitRODevice(bad); !errors.Is(e, errQBitROConfig) {
			t.Fatal("accepted malformed identity", name)
		}
	}
	bad := c
	bad.CookieName = "bad cookie"
	if _, e := newQBitRODevice(bad); !errors.Is(e, errQBitROConfig) {
		t.Fatal("accepted bad cookie name")
	}
	for _, mut := range []func(*qbitROConfig){func(c *qbitROConfig) { c.Roots = x509.NewCertPool() }, func(c *qbitROConfig) { c.TLSName = "mismatch.invalid" }} {
		bad := c
		mut(&bad)
		if _, e := qbitROTestDevice(t, bad).Login(t.Context(), "fixture", "password"); !errors.Is(e, errQBitRODial) {
			t.Fatalf("failed open TLS %v", e)
		}
	}
	if served.Load() != 0 {
		t.Fatal("unverified TLS transmitted application data")
	}
	d := qbitROTestDevice(t, c)
	if _, e := d.call(t.Context(), "/api/v2/app/shutdown", nil, &http.Cookie{Name: "SID", Value: "fixture"}); !errors.Is(e, errQBitROConfig) {
		t.Fatal("unexpected operation allowed")
	}
	if _, e := d.call(t.Context(), qbitROTasks, nil, nil); !errors.Is(e, errQBitROAuth) {
		t.Fatal("anonymous GET attempted")
	}
	if served.Load() != 0 {
		t.Fatal("unsanctioned outbound request")
	}
}

func TestQBitRORedirectNeverFollowed(t *testing.T) {
	var other atomic.Int32
	trap := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other.Add(1) }))
	defer trap.Close()
	for _, phase := range []string{"login", "data"} {
		t.Run(phase, func(t *testing.T) {
			c := qbitROTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == qbitROLogin && phase == "data" {
					qbitROTestLogin(w)
					return
				}
				http.Redirect(w, r, trap.URL+"/private", http.StatusTemporaryRedirect)
			})
			s, e := qbitROTestDevice(t, c).Login(t.Context(), "fixture", "not-shared")
			if phase == "data" {
				if e != nil {
					t.Fatal(e)
				}
				_, e = s.Snapshot(t.Context())
			}
			if !errors.Is(e, errQBitROInvalid) || other.Load() != 0 {
				t.Fatalf("redirect followed or not rejected: %v", e)
			}
		})
	}
}

func TestQBitROLoginFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		cookies []string
		want    error
	}{
		{"old failure", 200, "Fails.", []string{"SID=x; Path=/"}, errQBitROAuth},
		{"empty old success", 200, "", []string{"SID=x; Path=/"}, errQBitROAuth},
		{"new failed", 401, "private error text", nil, errQBitROAuth},
		{"upstream ban", 403, "private error text", nil, errQBitRODenied},
		{"redirect", 302, "private", nil, errQBitROInvalid},
		{"missing cookie", 204, "", nil, errQBitROAuth},
		{"ignores tracking only", 204, "", []string{"analytics=sample; Path=/"}, errQBitROAuth},
		{"foreign domain", 204, "", []string{"SID=x; Domain=wrong.example; Path=/"}, errQBitROAuth},
		{"narrow path", 204, "", []string{"SID=x; Path=/api/v2/auth"}, errQBitROAuth},
		{"implicit narrow path", 204, "", []string{"SID=x"}, errQBitROAuth},
		{"duplicate session", 204, "", []string{"SID=x; Path=/", "SID=y; Path=/"}, errQBitROAuth},
		{"expired cookie", 204, "", []string{"SID=x; Path=/; Max-Age=0"}, errQBitROAuth},
		{"oversize auth body", 200, strings.Repeat("x", 140), nil, errQBitROInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var n atomic.Int32
			cfg := qbitROTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				for _, v := range tc.cookies {
					w.Header().Add("Set-Cookie", v)
				}
				w.WriteHeader(tc.status)
				if tc.body != "" {
					fmt.Fprint(w, tc.body)
				}
			})
			s, e := qbitROTestDevice(t, cfg).Login(t.Context(), "fixture", "sample-only")
			if s != nil || !errors.Is(e, tc.want) || n.Load() != 1 {
				t.Fatalf("unexpected outcome: session=%v err=%v calls=%d", s != nil, e, n.Load())
			}
			if strings.Contains(e.Error(), "private") || strings.Contains(e.Error(), "sample-only") {
				t.Fatal("sensitive upstream detail in error")
			}
		})
	}
}

func TestQBitROSchemasAndResponseLimits(t *testing.T) {
	for _, tc := range []struct {
		name, rows, rates, typ, enc string
		expected                    error
	}{
		{"empty valid", "[]", qbitROFixtureRates, "application/json", "", nil},
		{"missing row fields", "[{}]", qbitROFixtureRates, "application/json", "", errQBitROInvalid},
		{"not an array", "{}", qbitROFixtureRates, "application/json", "", errQBitROInvalid},
		{"null array", "null", qbitROFixtureRates, "application/json", "", errQBitROInvalid},
		{"too many rows", "[" + strings.Repeat("{},", 50) + "{}]", qbitROFixtureRates, "application/json", "", errQBitROInvalid},
		{"too large", strings.Repeat(" ", (1<<20)+1), qbitROFixtureRates, "application/json", "", errQBitROInvalid},
		{"html is not data", "<html/>", qbitROFixtureRates, "text/html", "", errQBitROInvalid},
		{"no response compression", "[]", qbitROFixtureRates, "application/json", "gzip", errQBitROInvalid},
		{"negative rate", "[]", `{"dl_info_speed":-1,"up_info_speed":2}`, "application/json", "", errQBitROInvalid},
		{"missing rate", "[]", `{"up_info_speed":0}`, "application/json", "", errQBitROInvalid},
		{"partial result discarded", qbitROFixtureRows, `{}xxx`, "application/json", "", errQBitROInvalid},
		{"out of range progress", strings.Replace(qbitROFixtureRows, "0.25", "2", 1), qbitROFixtureRates, "application/json", "", errQBitROInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := qbitROTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == qbitROLogin {
					qbitROTestLogin(w)
					return
				}
				w.Header().Set("Content-Type", tc.typ)
				if tc.enc != "" {
					w.Header().Set("Content-Encoding", tc.enc)
				}
				if r.URL.RequestURI() == qbitROTasks {
					fmt.Fprint(w, tc.rows)
				} else {
					fmt.Fprint(w, tc.rates)
				}
			})
			s, e := qbitROTestDevice(t, cfg).Login(t.Context(), "a", "b")
			if e != nil {
				t.Fatal(e)
			}
			out, e := s.Snapshot(t.Context())
			if !errors.Is(e, tc.expected) || (out == nil) != (e != nil) {
				t.Fatalf("snapshot/error combination: %v %v", out, e)
			}
		})
	}
}

func TestQBitROExpiryDenialAndLogoutFailure(t *testing.T) {
	for _, deny := range []int{401, 403} {
		t.Run(fmt.Sprint(deny), func(t *testing.T) {
			var attempts atomic.Int32
			cfg := qbitROTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == qbitROLogin {
					qbitROTestLogin(w)
					return
				}
				attempts.Add(1)
				w.WriteHeader(deny)
				fmt.Fprint(w, "private upstream diagnostic")
			})
			s, e := qbitROTestDevice(t, cfg).Login(t.Context(), "a", "b")
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.Snapshot(t.Context()); e != errQBitROAuth && e != errQBitRODenied {
				t.Fatal(e)
			}
			if _, e = s.Snapshot(t.Context()); e != errQBitROAuth || attempts.Load() != 1 {
				t.Fatal("after denial made another request")
			}
		})
	}
	var calls atomic.Int32
	cfg := qbitROTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == qbitROLogin {
			qbitROTestLogin(w)
			return
		}
		calls.Add(1)
		w.WriteHeader(503)
	})
	d := qbitROTestDevice(t, cfg)
	old, e := d.Login(t.Context(), "a", "b")
	if e != nil {
		t.Fatal(e)
	}
	old.until = time.Now().Add(-time.Second)
	if _, e = old.Snapshot(t.Context()); e != errQBitROAuth || calls.Load() != 0 {
		t.Fatal("expired read contacted device")
	}
	s, e := d.Login(t.Context(), "a", "b")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Logout(t.Context()); e != errQBitROInvalid {
		t.Fatal("remote logout failure not reported")
	}
	if _, e = s.Snapshot(t.Context()); e != errQBitROAuth || calls.Load() != 1 {
		t.Fatal("remote logout failure restored local session")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = d.Login(ctx, "fixture", "fixture"); !errors.Is(e, context.Canceled) {
		t.Fatal("context cancellation lost")
	}
}

func TestQBitROSeparateSessionHandles(t *testing.T) {
	cfg := qbitROTestConfig(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == qbitROLogin {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: r.FormValue("username"), Path: "/"})
			fmt.Fprint(w, "Ok.")
			return
		}
		c, e := r.Cookie("SID")
		if e != nil {
			w.WriteHeader(401)
			return
		}
		switch r.URL.RequestURI() {
		case qbitROTasks:
			qbitROTestJSON(w, fmt.Sprintf(`[{"name":%q,"state":"downloading","progress":0,"dlspeed":0,"upspeed":0}]`, c.Value))
		case qbitRORates:
			qbitROTestJSON(w, qbitROFixtureRates)
		case qbitROLogout:
			w.WriteHeader(200)
		default:
			t.Error("unexpected route")
		}
	})
	d := qbitROTestDevice(t, cfg)
	first, e := d.Login(t.Context(), "first", "sample")
	if e != nil {
		t.Fatal(e)
	}
	second, e := d.Login(t.Context(), "second", "sample")
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for _, row := range []struct {
		user string
		s    *qbitROSession
	}{{"first", first}, {"second", second}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 3; i++ {
				snap, e := row.s.Snapshot(t.Context())
				if e != nil || len(snap.Tasks) != 1 || snap.Tasks[0].Name != row.user {
					t.Errorf("session isolation: %s (%v)", row.user, e)
					return
				}
			}
		}()
	}
	wg.Wait()
	if e := first.Logout(t.Context()); e != nil {
		t.Fatal(e)
	}
	if snap, e := second.Snapshot(t.Context()); e != nil || snap.Tasks[0].Name != "second" {
		t.Fatal("other session affected")
	}
}
