package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestProxyRequestHeadersThroughRegisteredHTTPSIngress(t *testing.T) {
	const hub = "https://hub.example:8443"
	const backend = "http://192.168.50.1:8098"
	const peer = "192.168.50.5:40000"
	const here = hub + "/p/nas/webman/index?private_query=1#private_fragment"

	type observation struct {
		path   string
		header http.Header
	}
	arrived := make(chan observation, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- observation{r.URL.Path, r.Header.Clone()}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	// The loopback target is a fixture, not available through device registration.
	a := &App{
		file:     filepath.Join(t.TempDir(), "services.json"),
		origin:   backend,
		key:      []byte("fixture-key"),
		services: []Service{{ID: "nas", Name: "Fixture NAS", URL: upstream.URL, Mode: adaptiveMode}},
	}
	if err := a.putExternalEntry(externalEntry{hub, "192.168.50.5"}, false); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	a.addSession("fixture", until)
	token := until.Format(time.RFC3339) + ".fixture"
	session := &http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)}

	for _, tc := range []struct {
		name, origin, referer, peer, extraHost string
		wantOrigin, wantReferer, authenticated bool
		status                                 int
	}{
		{"valid Origin and Referer", hub, here, peer, "", true, true, true, 204},
		{"valid Referer alone", "", here, peer, "", false, true, true, 204},
		{"another service Referer is not rewritten", hub, hub + "/p/other/webman/index", peer, "", true, false, true, 204},
		{"private backend Referer is not rewritten", hub, backend + "/p/nas/webman/index", peer, "", true, false, true, 204},
		{"foreign Origin cannot be proxied", "https://other.example", here, peer, "", false, false, true, 403},
		{"foreign Referer alone cannot be proxied", "", "https://other.example/p/nas/webman/index", peer, "", false, false, true, 403},
		{"unregistered peer cannot claim public host", hub, here, "192.168.50.7:40000", "", false, false, true, 403},
		{"duplicate forwarded host cannot be proxied", hub, here, peer, "hub.example:8443", false, false, true, 403},
		{"registered ingress does not bypass login", hub, here, peer, "", false, false, false, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, backend+"/p/nas/webman/login", nil)
			r.RemoteAddr = tc.peer
			r.Header.Set("X-Forwarded-Host", "hub.example:8443")
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("X-Auth-Request-User", "edge-identity")
			r.Header.Set("X-Forwarded-For", "203.0.113.5")
			if tc.extraHost != "" {
				r.Header.Add("X-Forwarded-Host", tc.extraHost)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				r.Header.Set("Referer", tc.referer)
			}
			if tc.authenticated {
				r.AddCookie(session)
			}

			rec := httptest.NewRecorder()
			a.ServeHTTP(rec, r)
			if rec.Code != tc.status {
				t.Errorf("HTTP %d, want %d", rec.Code, tc.status)
			}
			select {
			case got := <-arrived:
				if tc.status != http.StatusNoContent || got.path != "/webman/login" {
					t.Fatalf("unexpected route to selected device: %q", got.path)
				}
				wantOrigin, wantReferer := "", ""
				if tc.wantOrigin {
					wantOrigin = upstream.URL
				}
				if tc.wantReferer {
					wantReferer = upstream.URL + "/webman/index"
				}
				if got.header.Get("Origin") != wantOrigin || got.header.Get("Referer") != wantReferer {
					t.Errorf("upstream Origin/Referer = %q / %q, want %q / %q", got.header.Get("Origin"), got.header.Get("Referer"), wantOrigin, wantReferer)
				}
				if got.header.Get("X-Auth-Request-User") != "" || got.header.Get("X-Forwarded-For") != "192.168.50.5" || got.header.Get("Cookie") != "" {
					t.Error("original edge identity or HomeHub cookie leaked upstream")
				}
			default:
				if tc.status == http.StatusNoContent {
					t.Fatal("configured device did not receive the valid request")
				}
			}
		})
	}
}
