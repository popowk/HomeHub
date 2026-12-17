package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestLANSetupDetectionBeforePolicyExists(t *testing.T) {
	for _, tc := range []struct {
		host, peer, configured, header, want, relation string
	}{
		{"http://192.168.2.1:8098", "192.168.2.25:3211", "", "", "", "same_24"},
		{"http://192.168.2.1:80", "192.168.2.25:3211", "http://192.168.2.1", "", "", "same_24"},
		{"http://192.168.2.1:8098", "172.17.0.1:3211", "", "", "peer_outside_auto_scope", "outside_24"},
		{"http://192.168.2.1:8098", "192.168.3.1:3211", "", "", "peer_outside_auto_scope", "outside_24"},
		{"http://192.168.2.1:8098", "192.168.2.1:3211", "", "", "peer_is_listener", "same_address"},
		{"http://192.168.2.1:8098", "127.0.0.1:3211", "", "", "peer_is_loopback", "outside_24"},
		{"http://192.168.2.1:8098", "[::1]:3211", "", "", "peer_is_loopback", "unknown"},
		{"http://192.168.2.1:8098", "203.0.113.5:3211", "", "", "peer_not_private_ipv4", "outside_24"},
		{"http://192.168.2.1:8098", "[::ffff:192.168.2.25]:3211", "", "", "peer_not_private_ipv4", "unknown"},
		{"http://192.168.2.1:8098", "client-redacted", "", "", "invalid_socket_peer", "unknown"},
		{"http://192.168.2.1:8098", "192.168.2.25:3211", "", "X_Forwarded_For", "forwarding_headers_present", "same_24"},
		{"http://192.168.2.1:8098", "192.168.2.25:3211", "http://192.168.2.1:8099", "", "configured_origin_mismatch", "same_24"},
		{"http://127.0.0.1:8098", "127.0.0.1:3211", "http://192.168.2.1:8098", "", "loopback_entry", "same_address"},
		{"http://portal.test", "192.168.2.25:3211", "", "", "entry_not_private_ipv4", "unknown"},
		{"http://[fd00::10]:8098", "[fd00::11]:3211", "", "", "entry_not_private_ipv4", "unknown"},
		{"https://192.168.2.1:8098", "192.168.2.25:3211", "", "", "https_entry", "same_24"},
		{"http://192.168.2.1:0", "192.168.2.25:3211", "", "", "invalid_entry_port", "same_24"},
	} {
		t.Run(tc.want+tc.relation+tc.host+tc.peer, func(t *testing.T) {
			a := &App{origin: tc.configured}
			r := httptest.NewRequest(http.MethodGet, tc.host+"/api/lan-http", nil)
			r.RemoteAddr = tc.peer
			if tc.header != "" {
				r.Header.Set(tc.header, "192.168.2.25")
			}
			proposal, reason := a.appLANSetup(r, lanHTTPSettings{})
			d := appLANSetupDiagnostic(r, reason)
			if reason != tc.want || (proposal != nil) != (tc.want == "") || d.Relation != tc.relation || d.HasForwarding != (tc.header != "") {
				t.Fatalf("wrong outcome: proposal=%+v diagnostic=%+v", proposal, d)
			}
			if a.allowLANHTTPAdapt(r) {
				t.Fatal("setup advice granted authorization")
			}
		})
	}
}

func TestLANSetupDiagnosisAndSettingsEndToEnd(t *testing.T) {
	const entry = "http://192.168.2.1:8098"
	const laptop = "192.168.2.25:34567"
	const bridge = "172.17.0.1:45678"
	const moved = "192.168.2.45:34567"
	const local = "http://127.0.0.1:8098"
	const password = "fixture-lan-password"
	const marker = "private-forwarded-value"
	a := &App{origin: entry, key: []byte("fixture"), password: sha256.Sum256([]byte(password)), file: filepath.Join(t.TempDir(), "services.json")}
	cookie := pinTestSession(t, a)
	send := func(host, path, peer, hdr string, body []byte, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		method := http.MethodGet
		if body != nil {
			method = http.MethodPost
		}
		r := httptest.NewRequest(method, host+path, bytes.NewReader(body))
		r.RemoteAddr = peer
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if method == http.MethodPost {
			r.Header.Set("Origin", host)
		}
		if hdr != "" {
			r.Header.Set("X-Forwarded-For", hdr)
		}
		if authenticated {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w
	}
	type dialogResponse struct {
		Diagnostic lanSetupDiagnostic `json:"setup"`
		Suggestion *lanHTTPSettings   `json:"suggestion"`
		Link       string             `json:"lan_entry_url"`
	}
	dialog := func(host, peer, header, expected string) dialogResponse {
		t.Helper()
		w := send(host, "/api/lan-http", peer, header, nil, true)
		var out dialogResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Diagnostic.Reason != expected {
			t.Fatalf("unexpected dialog: %d %s", w.Code, w.Body.String())
		}
		return out
	}
	if w := send(entry, "/api/lan-http", bridge, "", nil, false); w.Code != 401 || strings.Contains(w.Body.String(), "socket_peer") {
		t.Fatal("unauthenticated disclosure")
	}
	if w := dialog(local, bridge, "", "loopback_entry"); w.Link != entry || w.Suggestion != nil {
		t.Fatal("missing trusted entry action or loopback suggestion bypass", w)
	}
	if w := dialog(entry, laptop, marker, "forwarding_headers_present"); w.Link != "" || w.Suggestion != nil || !w.Diagnostic.HasForwarding {
		t.Fatal("forwarded request unexpectedly eligible", w)
	}
	for i := 0; i < 2; i++ {
		if w := dialog(entry, bridge, "", "peer_outside_auto_scope"); w.Suggestion != nil {
			t.Fatal("unsafe container subnet suggested")
		}
	}
	guess := dialog(entry, laptop, "", "ready").Suggestion
	if guess == nil || guess.Subnet != "192.168.2.0/27" {
		t.Fatal("missing valid suggestion", guess)
	}
	cfg, _ := json.Marshal(map[string]any{"settings": guess, "password": password, "lan_only": true})
	w := send(entry, "/api/lan-http", bridge, "", cfg, true)
	if w.Code != 400 || w.Header().Get("X-HomeHub-LAN-Reason") != "peer_outside_configured_subnet" || a.appLANSettings().Origin != "" {
		t.Fatal("wrong scope saved or reason missing", w.Code, w.Header())
	}
	if w := send(entry, "/api/lan-http", laptop, "", cfg, true); w.Code != 200 {
		t.Fatal("valid setup did not save", w.Code, w.Body.String())
	}
	if w := dialog(entry, bridge, "", "peer_outside_configured_subnet"); w.Suggestion != nil {
		t.Fatal("bridge could override a saved subnet")
	}
	w = send(entry, "/api/diagnostics.zip", laptop, "", nil, true)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range z.File {
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[f.Name] = string(raw)
		for _, secret := range []string{entry, "127.0.0.1", "192.168.", "172.17.", ":34567", ":45678", password, marker, cookie.Value} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("%s leaked %s", f.Name, secret)
			}
		}
	}
	var report struct {
		Adaptive struct {
			Setup lanSetupDiagnostic `json:"lan_http_setup"`
		} `json:"adaptive_proxy"`
	}
	if err := json.Unmarshal([]byte(got["report.json"]), &report); err != nil || report.Adaptive.Setup.Reason != "ready" || report.Adaptive.Setup.Relation != "same_24" {
		t.Fatal("export did not describe the current request", err, got["report.json"])
	}
	hist := got["events.json"]
	for _, token := range []string{"lan_http_setup_blocked", "lan_http_save_rejected", "peer_outside_auto_scope", "forwarding=true", "peer_vs_entry=outside_24", "loopback_entry"} {
		if !strings.Contains(hist, token) {
			t.Fatalf("missing historical setup detail %q", token)
		}
	}
	if strings.Count(hist, "peer_outside_auto_scope;") != 1 {
		t.Fatal("repeated opening flooded diagnostic history")
	}
	update := dialog(entry, moved, "", "peer_outside_configured_subnet").Suggestion
	if update == nil || update.Subnet != "192.168.2.0/26" || a.appLANSettings().Subnet != guess.Subnet {
		t.Fatal("cannot safely update saved scope for another direct same-/24 client", update)
	}
	w = send(entry, "/api/config", moved, "", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "lan_http_unavailable") {
		t.Fatal("old scope widened silently", w.Code, w.Body.String())
	}
	cfg, _ = json.Marshal(map[string]any{"settings": update, "password": password, "lan_only": true})
	if w := send(entry, "/api/lan-http", moved, "", cfg, true); w.Code != 200 || a.appLANSettings().Subnet != update.Subnet {
		t.Fatal("confirmed replacement was not saved", w.Code, w.Body.String())
	}
}
