package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func route404Fixture(t *testing.T) (*App, *http.Cookie) {
	t.Helper()
	a, _ := workspaceFixture(t)
	a.file = filepath.Join(t.TempDir(), "services.json")
	a.services = append(a.services, Service{ID: "ikuai", Name: "iKuai", URL: "https://192.168.2.1/", Mode: "direct"})
	expiry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("route-fixture", expiry)
	token := expiry.Format(time.RFC3339) + ".route-fixture"
	return a, &http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)}
}

func TestLocal404RoutesAreObservedOnlyAfterAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, ref, origin   string
		auth                              bool
		wantCode                          int
		wantKind, wantService, wantDetail string
	}{
		{"root miss from known device", "GET", luciPassWallConnectPath + "?private-query=private-value", shellTestOrigin + "/p/openwrt/admin/private-referrer?private-param=private-ref-token", "", true, 404,
			"proxy_path_escape", "openwrt", "request_left_service_prefix;source=homehub_root;class=device_latency;method=GET;attribution=device_referer"},
		{"root unknown but workflow signature", "GET", "/luci-static/vantage/private-page.css", "", "", true, 404,
			"proxy_route_404", "", "source=homehub_root;class=device_theme;method=GET;attribution=route_signature;route_hint=openwrt"},
		{"non-local ref is not attribution", "GET", "/api/private-path?private-query=private-value", "https://elsewhere.invalid/p/nas/private-referer", "", true, 404,
			"proxy_route_404", "", "source=homehub_root;class=api_route;method=GET;attribution=unattributed"},
		{"unregistered ref is not attribution", "GET", "/assets/private-path?private-query=private-value", shellTestOrigin + "/p/private-service/private-referer", "", true, 404,
			"proxy_route_404", "", "source=homehub_root;class=static_asset;method=GET;attribution=unattributed"},
		{"custom method masked", "private-method", "/private-path", "", shellTestOrigin, true, 404,
			"proxy_route_404", "", "source=homehub_root;class=other;method=other;attribution=unattributed"},
		{"unknown proxy", "GET", "/p/private-service/private-path?private-query=private-value", "", "", true, 404,
			"proxy_route_404", "", "source=homehub_mount;class=unregistered_device;method=GET"},
		{"invalid mount", "GET", "/p/private-path", "", "", true, 404,
			"proxy_route_404", "", "source=homehub_mount;class=invalid_mount;method=GET"},
		{"direct-only service", "GET", "/p/ikuai/private-path", "", "", true, 404,
			"proxy_route_404", "ikuai", "source=homehub_mount;class=direct_device;method=GET"},
		{"ineligible workspace", "GET", deviceWorkspacePrefix + "other", "", "", true, 404,
			"proxy_route_404", "other", "source=homehub_workspace;class=workspace_not_configured;method=GET"},
		{"successful portal API stays unclassified", "GET", "/api/config", shellTestOrigin + "/p/openwrt/private-referer", "", true, 200, "", "", ""},
		{"anonymous", "GET", "/cgi-bin/luci/admin/private-path", shellTestOrigin + "/p/openwrt/private-referer", "", false, 401, "", "", ""},
		{"cross origin", "GET", "/cgi-bin/luci/admin/private-path", "", "https://elsewhere.invalid", true, 403, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, cookie := route404Fixture(t)
			r := httptest.NewRequest(tc.method, shellTestOrigin+tc.path, nil)
			if tc.auth {
				r.AddCookie(cookie)
			}
			if tc.ref != "" {
				r.Header.Set("Referer", tc.ref)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			r.Header.Set("Authorization", "private-auth")
			r.AddCookie(&http.Cookie{Name: "client-token", Value: "private-cookie"})
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != tc.wantCode {
				t.Fatalf("status %d, want %d", w.Code, tc.wantCode)
			}
			var got []Event
			for _, e := range a.recentEvents() {
				if strings.HasPrefix(e.Kind, "proxy_") {
					got = append(got, e)
				}
			}
			if tc.wantKind == "" {
				if len(got) != 0 {
					t.Fatal("non-404 recorded as proxy route miss", got)
				}
				return
			}
			if len(got) != 1 || got[0].Kind != tc.wantKind || got[0].Service != tc.wantService || got[0].Status != 404 || got[0].Detail != tc.wantDetail {
				t.Fatalf("incorrect route event: %#v", got)
			}
			payload, err := os.ReadFile(filepath.Join(filepath.Dir(a.file), "diagnostics.jsonl"))
			if err != nil || strings.Contains(string(payload), "private-") || strings.Contains(string(payload), cookie.Value) {
				t.Fatal("private data appeared in the route log", err)
			}
		})
	}
}

func TestRegisteredUpstream404KeepsResponseAndFixedClassification(t *testing.T) {
	a, cookie := route404Fixture(t)
	const body = "upstream-private-body"
	var count atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path != "/cgi-bin/luci/admin/services/passwall/private-path" {
			t.Errorf("upstream path changed: %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, body)
	}))
	defer upstream.Close()
	tr := a.upstreamTransport()
	defer tr.CloseIdleConnections()
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "192.168.2.2:80" {
			t.Errorf("unexpected proxy target %s", address)
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}
	r := httptest.NewRequest(http.MethodGet, shellTestOrigin+"/p/openwrt/cgi-bin/luci/admin/services/passwall/private-path?private-query=private-value", nil)
	r.AddCookie(cookie)
	r.Header.Set("Referer", shellTestOrigin+"/p/openwrt/private-referer?private-ref-token=secret")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != 404 || w.Body.String() != body || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" || count.Load() != 1 {
		t.Fatal("proxy changed the upstream response")
	}
	got := a.recentEvents()
	if len(got) != 1 || got[0].Kind != "proxy_response" || got[0].Service != "openwrt" || got[0].Status != 404 ||
		got[0].Detail != "frame=sameorigin;source=upstream;class=device_passwall;method=GET;attribution=registered_upstream" {
		t.Fatalf("incorrect upstream classification: %#v", got)
	}
	payload, err := os.ReadFile(filepath.Join(filepath.Dir(a.file), "diagnostics.jsonl"))
	if err != nil || strings.Contains(string(payload), "private-") || strings.Contains(string(payload), cookie.Value) {
		t.Fatal("upstream private data appeared in log", err)
	}
}

func TestLocal404BudgetIsBoundedAndResets(t *testing.T) {
	var budget route404Budget
	now := time.Unix(1_800_000_000, 0)
	if !budget.admit("same", now) || budget.admit("same", now.Add(3*time.Second)) || !budget.admit("same", now.Add(5*time.Second)) {
		t.Fatal("route deduplication changed")
	}
	for i := 2; i < route404MaxPerMinute; i++ {
		if !budget.admit(strconv.Itoa(i), now.Add(6*time.Second)) {
			t.Fatal("rate limit too early", i)
		}
	}
	if budget.admit("over-cap", now.Add(10*time.Second)) || !budget.admit("over-cap", now.Add(time.Minute)) || len(budget.last) != 1 {
		t.Fatal("404 budget was not bounded or did not reset")
	}
}

func TestRoute404ClassCoversOnlyFixedFamilies(t *testing.T) {
	for _, tc := range []struct{ id, path, want string }{
		{"openwrt", luciQuickstartRoot + "/personal_path", "device_wizard"},
		{"openwrt", "/api/private-path", "api_route"},
		{"nas", "/webapi/private-path", "device_api"},
		{"dpanel", "/dpanel/ws/common", "device_live_status"},
		{"dpanel", "/dpanel/ui/user/login", "device_login"},
		{"peerbanhelper", "/dashboard/private-path", "device_web_ui"},
		{"jellyfin", "/Users/private-path", "device_api"},
		{"jellyfin", "/socket", "device_live_status"},
		{"qbit", "/api/v2/torrents/private-path", "device_api"},
		{"ikuai", "/Action/call", "device_api"},
		{"unknown", "/private-other", "other"},
	} {
		if got := device404RouteClass(tc.id, tc.path); got != tc.want {
			t.Errorf("%s family %s, want %s", tc.id, got, tc.want)
		}
	}
	if got, hint := root404RouteClass("/api/v2/private-path"); got != "api_route" || hint != "" {
		t.Fatal("shared API namespace falsely attributed", got, hint)
	}
}
