package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const workspaceAssetCSP = "default-src 'self'; frame-ancestors 'self'"

func workspaceResponse(path, mt string, b []byte) *http.Response {
	r := httptest.NewRequest(http.MethodGet, "http://device.test"+path, nil)
	h := http.Header{}
	h.Set("Content-Type", mt)
	h.Set("Content-Security-Policy", workspaceAssetCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("ETag", "fixture")
	return &http.Response{StatusCode: http.StatusOK, Request: r, Header: h,
		ContentLength: int64(len(b)), Body: io.NopCloser(bytes.NewReader(b))}
}

func applyWorkspaceAsset(t *testing.T, a workspaceAsset, r *http.Response) []byte {
	t.Helper()
	if err := adaptWorkspaceAsset(r, a); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if r.Header.Get("Content-Security-Policy") != workspaceAssetCSP || r.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatal("device security policy was changed")
	}
	return b
}

func TestWorkspaceAssetUsesExactScopeAndDigest(t *testing.T) {
	for _, a := range []workspaceAsset{luciWorkspaceAsset(), luciQuickstartAsset("/p/openwrt"), luciStoreAsset("/p/openwrt"), dsmWidgetAsset(), dsmEngineAsset(), rootDSMEngineAsset()} {
		t.Run(a.path, func(t *testing.T) {
			// A deliberately tiny stand-in for the vendor's publicly accessible
			// release; do not vendor their firmware or read real sessions.
			var b []byte
			for _, e := range a.edits {
				b = append(b, []byte(strings.Repeat(e.before+"\n", e.count))...)
			}
			digest := sha256.Sum256(b)
			exact := a
			exact.digest = hex.EncodeToString(digest[:])
			mt := a.mime
			if mt == "js" {
				mt = "application/javascript"
			}
			fresh := func() *http.Response { return workspaceResponse(a.path, mt, b) }
			r := fresh()
			if got := applyWorkspaceAsset(t, exact, r); bytes.Equal(got, b) || r.ContentLength != int64(len(got)) || r.Header.Get("ETag") != "" {
				t.Fatal("known release body not correctly adapted")
			}
			for name, change := range map[string]func(*http.Response){
				"other asset":         func(r *http.Response) { r.Request.URL.Path = "/unknown" },
				"upstream refusal":    func(r *http.Response) { r.StatusCode = 403 },
				"no-transform":        func(r *http.Response) { r.Header.Set("Cache-Control", "no-transform") },
				"compressed":          func(r *http.Response) { r.Header.Set("Content-Encoding", "br") },
				"download":            func(r *http.Response) { r.Header.Set("Content-Disposition", "attachment") },
				"wrong MIME":          func(r *http.Response) { r.Header.Set("Content-Type", "text/plain") },
				"non-read request":    func(r *http.Response) { r.Request.Method = http.MethodPost },
				"unsafe escaped path": func(r *http.Response) { r.Request.URL.RawPath = "/unexpected" },
			} {
				r := fresh()
				change(r)
				if got := applyWorkspaceAsset(t, exact, r); !bytes.Equal(got, b) || r.Header.Get("ETag") != "fixture" {
					t.Errorf("changed %s", name)
				}
			}
			if got := applyWorkspaceAsset(t, a, fresh()); !bytes.Equal(got, b) {
				t.Fatal("changed unknown bundle/version")
			}
			huge := bytes.Repeat([]byte("a"), maxWorkspaceAsset+123)
			r = workspaceResponse(a.path, mt, huge)
			r.ContentLength = -1
			if got := applyWorkspaceAsset(t, exact, r); !bytes.Equal(got, huge) {
				t.Fatal("oversize streaming asset changed")
			}
		})
	}
}

// Optional when an operator has the exact, already downloaded public assets.
// Verifies all pinned revisions and counts without contacting the real devices.
func TestObservedWorkspaceAssetRevisions(t *testing.T) {
	dir := os.Getenv("HOMEHUB_TEST_PUBLIC_VENDOR_ASSETS")
	if dir == "" {
		t.Skip("set HOMEHUB_TEST_PUBLIC_VENDOR_ASSETS to a local copy of public release assets")
	}
	for _, c := range []struct {
		a            workspaceAsset
		name, mt, id string
		expected     []string
	}{
		{luciWorkspaceAsset(), "luci.js", "application/javascript", "openwrt", []string{`setenv[k]="/p/openwrt"`, "homehub-openwrt-rpc:v1"}},
		{dsmWidgetAsset(), "dsm-widgets.css", "text/css", "nas", []string{"url(assets/3c897e31395646e7a99f.png)", "url(assets/7adb794f0fe9d4a77719.png)", "url(assets/07d87cfdf16ea8886709.png)"}},
		{dsmEngineAsset(), "dsm-engine.js", "application/javascript", "nas", []string{`)(g(t))+"/synoscgi.sock/socket.io"`, `SynoToken:SYNO.SDS.Session.SynoToken`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join(dir, c.name))
			if err != nil {
				t.Fatal(err)
			}
			raw := workspaceResponse(c.a.path, c.mt, b)
			app, _ := workspaceFixture(t)
			var s Service
			for _, item := range app.services {
				if item.ID == c.id {
					s = item
				}
			}
			if err := app.adaptVerifiedWorkspaceAsset(raw, s, "/p/"+c.id); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(raw.Body)
			raw.Body.Close()
			if err != nil || bytes.Equal(got, b) {
				t.Fatal("verified asset version did not match", err)
			}
			for _, marker := range c.expected {
				if !bytes.Contains(got, []byte(marker)) {
					t.Fatal("expected narrow edit not present")
				}
			}
			if c.mt == "application/javascript" {
				node := os.Getenv("HOMEHUB_TEST_NODE")
				if node == "" {
					return
				}
				cmd := exec.Command(node, "--check")
				cmd.Stdin = bytes.NewReader(got)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("adapted script syntax: %v %s", err, out)
				}
			}
		})
	}
}

func TestQuickstartRecipeDoesNotBorrowAnotherDeviceMount(t *testing.T) {
	source := []byte(`const w={url:window.vue_lang_data};const router=()=>window.vue_base||"/cgi-bin/luci/admin/quickstart";const Oo="/cgi-bin/luci/istore",No="/cgi-bin/luci/admin";fetch(Oo+"/system/status/");fetch("/cgi-bin/luci/istore-not-this");fetch("https://outside.invalid/cgi-bin/luci/istore");`)
	d := sha256.Sum256(source)
	for _, mount := range []string{"/p/openwrt", "/p/another"} {
		asset := luciQuickstartAsset(mount)
		asset.digest = hex.EncodeToString(d[:])
		r := workspaceResponse(asset.path+"?v=fixture", "application/javascript", source)
		rewritten := string(applyWorkspaceAsset(t, asset, r))
		if !strings.Contains(rewritten, `Oo="`+mount+`/cgi-bin/luci/istore",No="`+mount+`/cgi-bin/luci/admin"`) ||
			!strings.Contains(rewritten, `fetch("/cgi-bin/luci/istore-not-this")`) ||
			!strings.Contains(rewritten, `fetch("https://outside.invalid/cgi-bin/luci/istore")`) {
			t.Fatalf("unexpected scoped rewrite for %s: %s", mount, rewritten)
		}
	}
}
