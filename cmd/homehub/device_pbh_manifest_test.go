package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPBHPublicManifestBootstrapIsExactAndBound(t *testing.T) {
	app := &App{origin: "https://hub.local", secure: true, services: []Service{{ID: "peerbanhelper", Mode: "auto", URL: "http://192.168.2.5:9898/dashboard"}}, appAuthOrigins: map[string]string{"peerbanhelper": "http://192.168.2.5:9898"}}
	for _, tt := range []struct {
		method, path, referer, fetch string
		want                         bool
	}{
		{"GET", pbhManifestBootstrap, "https://hub.local/p/peerbanhelper/dashboard", "same-origin", true},
		{"GET", pbhManifestBootstrap + "?any=value", "https://hub.local/p/peerbanhelper/dashboard", "same-origin", false},
		{"POST", pbhManifestBootstrap, "https://hub.local/p/peerbanhelper/dashboard", "same-origin", false},
		{"GET", "/api/auth/login", "https://hub.local/p/peerbanhelper/dashboard", "same-origin", false},
		{"GET", pbhManifestBootstrap, "https://hub.local/p/nas/", "same-origin", false},
		{"GET", pbhManifestBootstrap, "https://outside.invalid/p/peerbanhelper/dashboard", "same-origin", false},
		{"GET", pbhManifestBootstrap, "https://hub.local/p/peerbanhelper/dashboard", "cross-site", false},
	} {
		r := httptest.NewRequest(tt.method, "https://hub.local"+tt.path, nil)
		r.Header.Set("Referer", tt.referer)
		r.Header.Set("Sec-Fetch-Site", tt.fetch)
		w := httptest.NewRecorder()
		if ok := app.pbhBootstrapRedirect(w, r); ok != tt.want {
			t.Errorf("%s %s %s: got %t want %t", tt.method, tt.path, tt.referer, ok, tt.want)
		} else if ok && (w.Code != 307 || w.Header().Get("Location") != "/p/peerbanhelper"+pbhManifestBootstrap) {
			t.Fatal("incorrect manifest redirection")
		}
	}
	r := httptest.NewRequest(http.MethodGet, "https://hub.local"+pbhManifestBootstrap, nil)
	r.Header.Set("Referer", "https://hub.local/p/peerbanhelper/dashboard")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("manifest alias served to unauthenticated browser: %d", w.Code)
	}
	app.services[0].URL = "http://192.168.2.6:9898/dashboard"
	if app.pbhBootstrapRedirect(httptest.NewRecorder(), r) {
		t.Fatal("manifest alias followed changed target")
	}
}
