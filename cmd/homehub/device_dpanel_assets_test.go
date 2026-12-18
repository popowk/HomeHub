package main

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const dpanelFixtureOrigin = "http://192.168.2.5:8807"

func TestDPanelProfileIsLimitedToRegisteredIdentity(t *testing.T) {
	target, _ := url.Parse(dpanelFixtureOrigin)
	s := Service{ID: "dpanel", Mode: "adapt"}
	if !verifiedDPanelTarget(s, target, "/p/dpanel") {
		t.Fatal("recognized private DPanel not selected")
	}
	for _, raw := range []string{"http://203.0.113.9:8807", "http://localhost:8807", "http://127.0.0.1:8807", "http://192.168.2.5:8080", "https://192.168.2.5:8807", "http://user@192.168.2.5:8807"} {
		u, _ := url.Parse(raw)
		if verifiedDPanelTarget(s, u, "/p/dpanel") {
			t.Fatalf("wrong target selected: %s", raw)
		}
	}
	otherPrivate, _ := url.Parse("http://10.20.30.40:8807")
	if !verifiedDPanelTarget(s, otherPrivate, "/p/dpanel") {
		t.Fatal("another private DPanel was ignored")
	}
	if verifiedDPanelTarget(s, target, "/p/other") ||
		verifiedDPanelTarget(Service{ID: "other", Mode: "adapt"}, target, "/p/other") ||
		verifiedDPanelTarget(Service{ID: "dpanel", Mode: "direct"}, target, "/p/dpanel") {
		t.Fatal("unregistered device or access mode selected")
	}
	r := workspaceResponse(dpanelUmiPath, "application/javascript", []byte(`Da=Aa.basename||"/dpanel/ui"`))
	if err := adaptVerifiedDPanelAsset(r, s, target, "/p/dpanel"); err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !bytes.Equal(b, []byte(`Da=Aa.basename||"/dpanel/ui"`)) || r.Header.Get("ETag") != "fixture" {
		t.Fatal("unknown revision changed")
	}
}

func TestObservedDPanelFrontendPaths(t *testing.T) {
	dir := os.Getenv("HOMEHUB_TEST_DPANEL_ASSETS")
	if dir == "" {
		t.Skip("set HOMEHUB_TEST_DPANEL_ASSETS to locally inspected public DPanel release files")
	}
	s := Service{ID: "dpanel", Mode: "auto"}
	target, _ := url.Parse(dpanelFixtureOrigin)
	for _, tc := range []struct {
		name, path, mt string
		contains       []string
	}{
		{"dpanel.html", "/", "text/html", []string{"window.location.href = '/p/dpanel/dpanel/ui';", "window.BASE_URL = '/p/dpanel';"}},
		{"dpanel-ui.html", "/dpanel/ui", "text/html", []string{"window.BASE_URL = '/p/dpanel';"}},
		{"dpanel-login.html", "/dpanel/ui/user/login", "text/html", []string{"window.BASE_URL = '/p/dpanel';"}},
		{"p__user__login__index.237ea19e.async.js", dpanelLoginChunkPath, "application/javascript", []string{
			"/p/dpanel/dpanel/static/asset/img/logo.png", "/p/dpanel/dpanel/static/asset/img/logo-dark.png",
			`window.location.href="/p/dpanel/dpanel/ui"+a:window.location.href="/p/dpanel/dpanel/ui"`,
			`window.location.href="/dpanel/ui/user/oauth/callback/passkey?"`,
		}},
		{"dpanel-umi.js", dpanelUmiPath, "application/javascript", []string{
			`Da=Aa.basename||"/p/dpanel/dpanel/ui"`, `window.location.href="/p/dpanel/dpanel/ui/user/login"`,
			`fetch("/p/dpanel/dpanel/static/asset/i18n/"`, `"/p/dpanel/dpanel/ws/common"`,
			`baseURL:window.BASE_URL`, `gn.headers["X-DPanel-Authorization"]`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(dir, tc.name))
			if err != nil {
				t.Fatal(err)
			}
			r := workspaceResponse(tc.path, tc.mt, data)
			if err := adaptVerifiedDPanelAsset(r, s, target, "/p/dpanel"); err != nil {
				t.Fatal(err)
			}
			next, err := io.ReadAll(r.Body)
			r.Body.Close()
			if err != nil || bytes.Equal(next, data) || r.Header.Get("Content-Security-Policy") != workspaceAssetCSP ||
				r.Header.Get("X-Frame-Options") != "SAMEORIGIN" || r.StatusCode != http.StatusOK {
				t.Fatal("wrong DPanel transformation or security metadata", err)
			}
			for _, want := range tc.contains {
				if !strings.Contains(string(next), want) {
					t.Fatalf("missing reviewed literal %q", want)
				}
			}
		})
	}
}
