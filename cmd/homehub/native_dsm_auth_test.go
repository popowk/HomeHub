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
	"sync/atomic"
	"testing"
)

func TestNativeDSMAuthOfficialFixture(t *testing.T) {
	const sid = "synthetic-session-secret"
	const token = "synthetic-syno-token"
	const pass = "synthetic password with & special"
	const otp = "346912"
	var hits, logins, ends atomic.Int32
	var badPath atomic.Bool
	handler := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "POST" || r.URL.RequestURI() != dsmListCGI || r.Header.Get("Cookie") != "" ||
			r.Header.Get("Authorization") != "" || r.TLS == nil || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
			t.Error("unexpected fixture transport")
			http.Error(w, "invalid", http.StatusBadRequest)
			return
		}
		f := r.PostForm
		out := func(data any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
		}
		if f.Get("api") == "SYNO.API.Info" && f.Get("method") == "query" {
			if len(f) != 4 || f.Get("query") != "SYNO.API.Auth,SYNO.FileStation.List" || f.Get("version") != "1" {
				t.Error("bad discovery shape")
				w.WriteHeader(403)
				return
			}
			path := "entry.cgi"
			if badPath.Load() {
				path = "unexpected.cgi"
			}
			out(map[string]any{dsmAuthAPI: map[string]any{"path": path, "minVersion": 1, "maxVersion": 7},
				dsmListAPI: map[string]any{"path": "entry.cgi", "minVersion": 1, "maxVersion": 2, "requestFormat": "JSON"}})
			return
		}
		switch f.Get("api") + "." + f.Get("method") {
		case "SYNO.API.Auth.login":
			logins.Add(1)
			if f.Get("version") != "6" || f.Get("account") != "fixture-only" || f.Get("passwd") != pass ||
				f.Get("session") != "FileStation" || f.Get("format") != "sid" || f.Get("enable_syno_token") != "yes" ||
				f.Has("device_id") || f.Has("enable_device_token") || f.Has("device_name") {
				t.Error("login fields are not narrowly scoped")
				w.WriteHeader(403)
				return
			}
			if f.Get("otp_code") != otp {
				code := 403
				if f.Has("otp_code") {
					code = 404
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "error": map[string]int{"code": code}})
				return
			}
			w.Header().Set("Set-Cookie", "never-forward=1; Secure; HttpOnly")
			out(map[string]string{"sid": sid, "synotoken": token, "did": "ignore-optional-device-ID"})
		case "SYNO.FileStation.List.list_share":
			if f.Get("version") != "2" || f.Get("_sid") != sid || f.Get("SynoToken") != token || f.Get("offset") != "0" || f.Get("limit") != "10" {
				t.Error("unexpected File Station scope")
				w.WriteHeader(403)
				return
			}
			out(map[string]any{"offset": 0, "total": 1, "shares": []any{map[string]any{"name": "Fixture folder", "path": "/Fixture folder", "isdir": true}}})
		case "SYNO.API.Auth.logout":
			ends.Add(1)
			if f.Get("version") != "6" || f.Get("session") != "FileStation" || f.Get("_sid") != sid || f.Get("SynoToken") != token {
				t.Error("unexpected logout scope")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "{\"success\":true}")
		default:
			t.Error("unapproved endpoint")
			w.WriteHeader(404)
		}
	}))
	defer handler.Close()
	reg := nativeStatusRegistration{Addr: netip.MustParseAddrPort(handler.Listener.Addr().String()), TLSName: "127.0.0.1", Roots: x509.NewCertPool()}
	reg.Roots.AddCert(handler.Certificate())
	a, e := newNativeDSMAuth(reg)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, e = a.Login(ctx, "fixture-only", pass, "abc123"); !errors.Is(e, errDSMOTPRejected) || hits.Load() != 0 {
		t.Fatal("invalid OTP should not hit upstream", e)
	}
	badPath.Store(true)
	if _, e = a.Login(ctx, "fixture-only", pass, otp); !errors.Is(e, errNativeStatusMissing) || logins.Load() != 0 {
		t.Fatal("unfamiliar discovery received a credential", e)
	}
	badPath.Store(false)
	if _, e = a.Login(ctx, "fixture-only", pass, ""); !errors.Is(e, errDSMOTPRequired) || logins.Load() != 1 {
		t.Fatal("OTP challenge was not surfaced once", e)
	}
	if _, e = a.Login(ctx, "fixture-only", pass, "123456"); !errors.Is(e, errDSMOTPRejected) || logins.Load() != 2 {
		t.Fatal("bad OTP not rejected", e)
	}
	s, e := a.Login(ctx, "fixture-only", pass, otp)
	if e != nil || logins.Load() != 3 {
		t.Fatal("expected one authorized attempt", e)
	}
	defer s.Close(ctx)
	page, e := s.Folders(ctx, "", 0, 10)
	if e != nil || len(page.Folders) != 1 || page.Folders[0].Name != "Fixture folder" || page.Folders[0].Handle == "" {
		t.Fatal("typed folders missing", e)
	}
	body, _ := json.Marshal(page)
	for _, secret := range []string{sid, token, pass, "/Fixture folder", "ignore-optional-device-ID"} {
		if strings.Contains(string(body), secret) || strings.Contains(fmt.Sprintf("%#v", s), secret) {
			t.Fatal("private upstream material leaked")
		}
	}
	if e = s.Close(ctx); e != nil || ends.Load() != 1 {
		t.Fatal("native logout failed", e)
	}
	if e = s.Close(ctx); e != nil || ends.Load() != 1 {
		t.Fatal("logout was not idempotent", e)
	}
	if _, e = s.Folders(ctx, "", 0, 10); !errors.Is(e, errNativeStatusAuth) {
		t.Fatal("revoked reader still usable", e)
	}
	before := hits.Load()
	reg.Roots = x509.NewCertPool()
	denied, e := newNativeDSMAuth(reg)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = denied.Login(ctx, "fixture-only", pass, otp); !errors.Is(e, errNativeStatusUpstream) || hits.Load() != before {
		t.Fatal("untrusted CA reached the real fixture route", e)
	}
}
