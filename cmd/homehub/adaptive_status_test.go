package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdaptiveProxyStatusPreservesSavedModeAndBlocksInsecureUpstream(t *testing.T) {
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()
	for _, c := range []struct {
		name, origin, want string
		secure             bool
		httpStatus         int
	}{
		{"LAN HTTP", "http://hub", "secure_cookie_disabled", false, 403},
		{"HTTPS URL but insecure cookie", "https://hub", "secure_cookie_disabled", false, 403},
		{"secure flag with explicit HTTP origin", "http://hub", "https_origin_required", true, 403},
		{"HTTPS origin and secure cookie", "https://hub", "ready", true, 200},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := requests.Load()
			a := &App{services: []Service{{ID: "nas", Name: "Fixture NAS", URL: upstream.URL, Mode: adaptiveMode}}, key: []byte("fixture-key"), secure: c.secure, origin: c.origin}
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			a.addSession("fixture", until)
			token := until.Format(time.RFC3339) + ".fixture"
			get := func(path string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("GET", c.origin+path, nil)
				r.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				return w
			}
			config := get("/api/config")
			var settings struct {
				Status   string    `json:"adaptive_proxy_status"`
				Services []Service `json:"services"`
			}
			if err := json.Unmarshal(config.Body.Bytes(), &settings); err != nil {
				t.Fatal(err)
			}
			if settings.Status != c.want || len(settings.Services) != 1 || settings.Services[0].Mode != adaptiveMode {
				t.Fatalf("readiness or saved mode incorrect: %+v", settings)
			}
			page := get("/p/nas/")
			if page.Code != c.httpStatus {
				t.Fatal(page.Code, page.Body.String())
			}
			if c.want == "ready" {
				if requests.Load() != before+1 || page.Body.String() != "ok" {
					t.Fatal("ready proxy did not reach configured target")
				}
			} else if requests.Load() != before || page.Header().Get("X-HomeHub-Adapt-Reason") != c.want || !strings.Contains(page.Body.String(), "HOMEHUB_INSECURE_HTTP=0") {
				t.Fatal("blocked proxy should explain HTTPS and never reach upstream")
			}
		})
	}
}
