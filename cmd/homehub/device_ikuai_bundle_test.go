package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIKuaiKnownLoginBundleScoped(t *testing.T) {
	body := `transport.post("/Action/login", request);post("/Action/call");use("/Action/upload");go("/login");use("/Action/callback")`
	sum := sha256.Sum256([]byte(body))
	for _, tc := range []struct {
		path, mime, cache, expected string
		status                      int
		rewrite                     bool
	}{
		{ikuaiKnownLoginAsset, "application/javascript", "", hex.EncodeToString(sum[:]), 200, true},
		{ikuaiKnownLoginAsset, "application/javascript", "", ikuaiKnownLoginSHA, 200, false},
		{"/static/js/other.js", "application/javascript", "", hex.EncodeToString(sum[:]), 200, false},
		{ikuaiKnownLoginAsset, "text/html", "", hex.EncodeToString(sum[:]), 200, false},
		{ikuaiKnownLoginAsset, "application/javascript", "no-transform", hex.EncodeToString(sum[:]), 200, false},
		{ikuaiKnownLoginAsset, "application/javascript", "", hex.EncodeToString(sum[:]), 403, false},
	} {
		req := httptest.NewRequest("GET", "https://192.168.2.1"+tc.path, nil)
		h := http.Header{"Content-Type": {tc.mime}, "Cache-Control": {tc.cache}, "Etag": {`"orig"`}, "Content-Security-Policy": {"default-src 'self'"}}
		resp := &http.Response{StatusCode: tc.status, Request: req, Header: h, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
		if err := adaptIKuaiLoginBundle(resp, tc.expected, encodeServiceCookie("ikuai", "sess_key"), false); err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		if tc.rewrite {
			for _, p := range []string{"login", "call", "upload"} {
				if !strings.Contains(string(got), `"/p/ikuai/Action/`+p+`"`) {
					t.Errorf("missing %s", p)
				}
			}
			if !strings.Contains(string(got), `go("/login");use("/Action/callback")`) || h.Get("Etag") != "" {
				t.Fatal("wrong scope or stale validator")
			}
		} else if string(got) != body || h.Get("Etag") == "" {
			t.Fatal("modified unmatched response")
		}
		if h.Get("Content-Security-Policy") != "default-src 'self'" || resp.StatusCode != tc.status {
			t.Fatal("changed response security policy or status")
		}
	}
}

func TestIKuaiBundleReadsOnlyItsEncodedSessionCookie(t *testing.T) {
	body := `f.get("sess_key");f.remove("sess_key");f.remove("sess_key",{path:"/"});f.set("sess_key",Z);f.set("username","other");window.location.href="/";window.location.href="/support"`
	sum := sha256.Sum256([]byte(body))
	for _, native := range []bool{false, true} {
		name := encodeServiceCookie("ikuai", "sess_key")
		if native {
			name = nativeDeviceCookiePrefix + name
		}
		req := httptest.NewRequest("GET", "https://192.168.2.1"+ikuaiKnownLoginAsset, nil)
		resp := &http.Response{StatusCode: 200, Request: req, Header: http.Header{"Content-Type": {"application/javascript"}}, Body: io.NopCloser(strings.NewReader(body))}
		if err := adaptIKuaiLoginBundle(resp, hex.EncodeToString(sum[:]), name, native); err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		got := string(b)
		if !strings.Contains(got, `f.get("`+name+`")`) || strings.Contains(got, `"sess_key"`) || strings.Contains(got, `path:"/"`) ||
			strings.Contains(got, `secure:true`) != native || !strings.Contains(got, `f.set("username","other");window.location.href="/p/ikuai/";window.location.href="/support"`) {
			t.Fatalf("unexpected session alias adaptation: %s", got)
		}
	}
}

func TestIKuaiDashboardPreloadsAndCallsStayMounted(t *testing.T) {
	body := "const u=(" + ikuaiViteRoot + ")(e);import(\"./overview-BCWshGDa.js\"); oe.get(\"/static/js/first.json\",{withCredentials:!0}); oe.get(\"/static/js/another.json\",{withCredentials:!0});"
	sum := sha256.Sum256([]byte(body))
	r := httptest.NewRequest("GET", "https://192.168.2.1"+ikuaiKnownLoginAsset, nil)
	h := http.Header{"Content-Type": {"application/javascript"}}
	resp := &http.Response{StatusCode: 200, Request: r, Header: h, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
	if err := adaptIKuaiLoginBundle(resp, hex.EncodeToString(sum[:]), "", false); err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	if string(got) != "const u=("+ikuaiViteMounted+")(e);import(\"./overview-BCWshGDa.js\"); oe.get(\"/p/ikuai/static/js/first.json\",{withCredentials:!0}); oe.get(\"/static/js/another.json\",{withCredentials:!0});" {
		t.Fatalf("unscoped Vite dependencies: %s", got)
	}
	for _, path := range []string{ikuaiWorkspacePath, ikuaiOverviewPath} {
		asset, ok := ikuaiDashboardAsset(path)
		if !ok {
			t.Fatal(path)
		}
		src := `other("/Action/callback");other("/Action/messages");other("/static/images/other.png");`
		for _, edit := range asset.edits {
			src += strings.Repeat(edit.before+";", edit.count)
		}
		src += strings.Repeat("x", maxWorkspaceAsset)
		d := sha256.Sum256([]byte(src))
		for _, verified := range []bool{false, true} {
			a := asset
			if verified {
				a.digest = hex.EncodeToString(d[:])
			}
			req := httptest.NewRequest("GET", "https://192.168.2.1"+path, nil)
			resp := &http.Response{StatusCode: 200, Request: req, Header: http.Header{"Content-Type": {"text/javascript"}}, ContentLength: int64(len(src)), Body: io.NopCloser(strings.NewReader(src))}
			if err := adaptWorkspaceAssetWithLimit(resp, a, maxIKuaiLoginJS); err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			out := string(b)
			if verified {
				for _, edit := range asset.edits {
					if strings.Count(out, edit.after) != edit.count || strings.Contains(out, edit.before) {
						t.Fatalf("wrong rewrite for %s: %s", path, edit.before)
					}
				}
				if !strings.Contains(out, `other("/Action/callback");other("/Action/messages");other("/static/images/other.png");`) {
					t.Fatalf("rewrote unrelated request for %s", path)
				}
			} else if out != src {
				t.Fatalf("rewrote unverified asset %s", path)
			}
		}
	}
	if _, ok := ikuaiDashboardAsset("/static/js/unknown.js"); ok {
		t.Fatal("accepted unknown asset")
	}
}

func TestIKuaiMenuLookupUsesDeviceMount(t *testing.T) {
	const fetch = `oe.get("/json/menu.json",{withCredentials:!0})`
	const mounted = `oe.get("/p/ikuai/json/menu.json",{withCredentials:!0})`
	const other = `oe.get("/json/menu-old.json",{withCredentials:!0})`
	for _, tc := range []struct {
		name, body, want string
		verified         bool
	}{
		{"verified", fetch + ";" + other, mounted + ";" + other, true},
		{"unknown_digest", fetch, fetch, false},
		{"unexpected_occurrence_count", fetch + ";" + fetch, fetch + ";" + fetch, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			digest := ikuaiKnownLoginSHA
			if tc.verified {
				sum := sha256.Sum256([]byte(tc.body))
				digest = hex.EncodeToString(sum[:])
			}
			req := httptest.NewRequest(http.MethodGet, "https://192.168.2.1"+ikuaiKnownLoginAsset, nil)
			resp := &http.Response{StatusCode: http.StatusOK, Request: req, Header: http.Header{"Content-Type": {"application/javascript"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			if err := adaptIKuaiLoginBundle(resp, digest, "", false); err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil || string(body) != tc.want {
				t.Fatalf("got %q (%v), want %q", body, err, tc.want)
			}
		})
	}
}

func TestIKuaiIPv4PageRetainsNativeBrandPlaceholder(t *testing.T) {
	const body = "l.device_icon?`${O}/images/brand/${l.device_icon}.png`:\"\";t.vendor_icon?`${O}/images/brand/${t.vendor_icon}.png`:\"\";e.device_icon?`${O}/images/brand/${e.device_icon}.png`:\"\";const img={defaultSrc:te};other.device_icon"
	const want = "l.device_icon&&l.device_icon!==\"1_\"?`${O}/images/brand/${l.device_icon}.png`:\"\";t.vendor_icon&&t.vendor_icon!==\"1_\"?`${O}/images/brand/${t.vendor_icon}.png`:\"\";e.device_icon&&e.device_icon!==\"1_\"?`${O}/images/brand/${e.device_icon}.png`:\"\";const img={defaultSrc:te};other.device_icon"
	for _, tc := range []struct {
		source, expected string
		verified         bool
	}{
		{body, want, true},
		{body, body, false},
		{body + body, body + body, true},
	} {
		asset, ok := ikuaiDashboardAsset(ikuaiIPv4PagePath)
		if !ok {
			t.Fatal("missing pinned IPv4Page compatibility recipe")
		}
		if tc.verified {
			sum := sha256.Sum256([]byte(tc.source))
			asset.digest = hex.EncodeToString(sum[:])
		}
		req := httptest.NewRequest(http.MethodGet, "https://192.168.2.1"+ikuaiIPv4PagePath, nil)
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/javascript"}}, Request: req, Body: io.NopCloser(strings.NewReader(tc.source))}
		if err := adaptWorkspaceAsset(resp, asset); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		if err != nil || string(got) != tc.expected {
			t.Fatalf("got %q (%v), want %q", got, err, tc.expected)
		}
	}
}
