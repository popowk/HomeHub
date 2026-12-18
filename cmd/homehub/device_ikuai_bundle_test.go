package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
	const body = "l.device_icon?`${O}/images/brand/${l.device_icon}.png`:\"\";t.vendor_icon?`${O}/images/brand/${t.vendor_icon}.png`:\"\";e.device_icon?`${O}/images/brand/${e.device_icon}.png`:\"\";const img={defaultSrc:te};other.device_icon;C(\"/Action/call/associationalWord\",{keyword:e})"
	const want = "l.device_icon&&l.device_icon!==\"1_\"?`${O}/images/brand/${l.device_icon}.png`:\"\";t.vendor_icon&&t.vendor_icon!==\"1_\"?`${O}/images/brand/${t.vendor_icon}.png`:\"\";e.device_icon&&e.device_icon!==\"1_\"?`${O}/images/brand/${e.device_icon}.png`:\"\";const img={defaultSrc:te};other.device_icon;C(\"/p/ikuai/Action/call/associationalWord\",{keyword:e})"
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

func TestIKuaiLineMonitoringReadActionsStayMounted(t *testing.T) {
	const iface = `M("/Action/call",{func_name:"monitor_iface",action:"show",param:p});`
	const ipv6 = `M("/Action/call",{func_name:"ipv6_stream",action:"show",param:p});`
	const untouched = `M("/Action/call",{func_name:"monitor_iface",action:"clean_statis",param:p});M("/Action/call",{func_name:"other",action:"show"});`
	body := strings.Repeat(iface, 4) + ipv6 + untouched
	want := strings.ReplaceAll(strings.Repeat(iface, 4)+ipv6, `"/Action/call"`, `"/p/ikuai/Action/call"`) + untouched
	for _, tc := range []struct {
		name, input, expected string
		verified              bool
	}{
		{"verified", body, want, true},
		{"wrong_digest", body, body, false},
		{"unexpected_script_shape", body + iface, body + iface, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asset, ok := ikuaiDashboardAsset(ikuaiLineMonitoringPath)
			if !ok {
				t.Fatal("missing pinned line monitoring recipe")
			}
			if tc.verified {
				sum := sha256.Sum256([]byte(tc.input))
				asset.digest = hex.EncodeToString(sum[:])
			}
			if got := rewriteIKuaiLineFixture(t, asset, tc.input); got != tc.expected {
				t.Fatalf("got %q, want %q", got, tc.expected)
			}
		})
	}
}

func TestIKuaiObservedLineMonitoringArtifact(t *testing.T) {
	fixture := os.Getenv("HOMEHUB_TEST_IKUAI_LINE_JS")
	if fixture == "" {
		t.Skip("set HOMEHUB_TEST_IKUAI_LINE_JS to the verified vendor script")
	}
	b, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	asset, ok := ikuaiDashboardAsset(ikuaiLineMonitoringPath)
	if !ok || asset.digest == "" {
		t.Fatal("missing digest-pinned line asset")
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != asset.digest {
		t.Fatal("unexpected vendor asset digest")
	}
	got := rewriteIKuaiLineFixture(t, asset, string(b))
	if strings.Count(got, `M("/p/ikuai/Action/call"`) != 5 ||
		strings.Count(got, `M("/Action/call"`) != 1 ||
		!strings.Contains(got, `M("/Action/call",{func_name:"monitor_iface",action:"clean_statis"`) ||
		strings.ReplaceAll(got, `M("/p/ikuai/Action/call"`, `M("/Action/call"`) != string(b) {
		t.Fatal("expected five mounted reads and otherwise byte-identical script")
	}
}

func rewriteIKuaiLineFixture(t *testing.T, asset workspaceAsset, source string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://appliance.example.test"+asset.path, nil)
	resp := &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/javascript"}},
		Request: req, ContentLength: int64(len(source)), Body: io.NopCloser(strings.NewReader(source)),
	}
	if err := adaptWorkspaceAssetWithLimit(resp, asset, maxIKuaiLoginJS); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestIKuaiTerminalMonitoringReadsStayMounted(t *testing.T) {
	asset, ok := ikuaiDashboardAsset(ikuaiTerminalReadPath)
	if !ok {
		t.Fatal("missing terminal helper recipe")
	}
	const list = `r=(a,n,o)=>l("/Action/call",{func_name:a,action:"show",param:i({TYPE:""+(1===n?"data,total":"offline,offline_total")},o)})`
	const summary = `u=()=>l("/Action/call",{func_name:"monitor_lanip",action:"show",param:{TYPE:"remote_addr"}})`
	const vendor = `let o="/json/vendor.json";(o="/json/vendor.json");return e.get(o,{withCredentials:!0})`
	const writes = `;l("/Action/call",{func_name:"monitor_lanip",action:"add"});l("/Action/call",{func_name:"monitor_lanip",action:"del"});l("/Action/call",{func_name:"monitor_lanip",action:"EXPORT_online"});l("/Action/call",{func_name:"route_object",action:"show"});`
	const wantList = `r=(a,n,o)=>l(a==="monitor_lanip"?"/p/ikuai/Action/call":"/Action/call",{func_name:a,action:"show",param:i({TYPE:""+(1===n?"data,total":"offline,offline_total")},o)})`
	const wantSummary = `u=()=>l("/p/ikuai/Action/call",{func_name:"monitor_lanip",action:"show",param:{TYPE:"remote_addr"}})`
	const wantVendor = `let o="/p/ikuai/json/vendor.json";(o="/p/ikuai/json/vendor.json");return e.get(o,{withCredentials:!0})`
	body := list + ";" + summary + ";" + vendor + writes
	for _, tc := range []struct {
		name, body, want string
		verified         bool
	}{
		{"verified", body, wantList + ";" + wantSummary + ";" + wantVendor + writes, true},
		{"changed_signature", body + list, body + list, true},
		{"wrong_digest", body, body, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := asset
			if tc.verified {
				sum := sha256.Sum256([]byte(tc.body))
				v.digest = hex.EncodeToString(sum[:])
			}
			if got := rewriteIKuaiLineFixture(t, v, tc.body); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIKuaiObservedTerminalAssets(t *testing.T) {
	for _, tc := range []struct {
		name, env, path, literal string
		count                    int
	}{
		{"read_helper", "HOMEHUB_TEST_IKUAI_TERMINAL_JS", ikuaiTerminalReadPath, `"/p/ikuai/Action/call"`, 2},
		{"ipv4_app", "HOMEHUB_TEST_IKUAI_IPV4_JS", ikuaiIPv4PagePath, `C("/p/ikuai/Action/call/associationalWord",{keyword:e})`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := os.Getenv(tc.env)
			if f == "" {
				t.Skip("set " + tc.env + " to captured vendor asset")
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			asset, ok := ikuaiDashboardAsset(tc.path)
			sum := sha256.Sum256(b)
			if !ok || hex.EncodeToString(sum[:]) != asset.digest {
				t.Fatal("wrong asset or digest")
			}
			req := httptest.NewRequest(http.MethodGet, "https://appliance.example.test"+tc.path, nil)
			resp := &http.Response{
				StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/javascript"}},
				Request: req, ContentLength: int64(len(b)), Body: io.NopCloser(strings.NewReader(string(b))),
			}
			if err := adaptWorkspaceAssetWithLimit(resp, asset, maxIKuaiLoginJS); err != nil {
				t.Fatal(err)
			}
			result, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			got := string(result)
			if strings.Count(got, tc.literal) != tc.count {
				t.Fatalf("wrong number of mounted read calls")
			}
			for _, e := range asset.edits {
				if strings.Count(got, e.after) != e.count {
					t.Fatalf("missing expected edit: %s", e.after)
				}
			}
			for i := len(asset.edits) - 1; i >= 0; i-- {
				e := asset.edits[i]
				got = strings.ReplaceAll(got, e.after, e.before)
			}
			if got != string(b) {
				t.Fatal("unrelated vendor bytes changed")
			}
		})
	}
}
