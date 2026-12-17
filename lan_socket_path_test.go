package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestLANSocketPathClassifiesOnlyLocalEvidence(t *testing.T) {
	ip := netip.MustParseAddr
	local, entry := ip("172.17.0.2"), ip("192.168.2.1")
	ifaces := []lanInterfaceAddress{
		{name: "accepting-interface-fixture", flags: net.FlagUp, ip: local, prefix: netip.MustParsePrefix("172.17.0.0/16")},
		{name: "other-interface-fixture", flags: net.FlagUp | net.FlagPointToPoint, ip: ip("10.10.0.20"), prefix: netip.MustParsePrefix("10.10.0.0/24")},
	}
	routes := []lanDefaultRoute{
		{iface: "other-interface-fixture", ip: ip("10.10.0.1")},
		{iface: "accepting-interface-fixture", ip: ip("172.17.0.1")},
	}
	for _, c := range []struct {
		peer, relation, gateway string
	}{
		{"172.17.0.1", "same_socket_prefix", "matches_socket_interface_gateway"},
		{"10.10.0.1", "other_known_prefix", "matches_other_interface_gateway"},
		{"172.17.0.2", "local_socket_address", "not_a_reported_default_gateway"},
		{"10.10.0.20", "namespace_local_address", "not_a_reported_default_gateway"},
		{"172.17.3.19", "same_socket_prefix", "not_a_reported_default_gateway"},
		{"172.18.0.1", "outside_known_prefixes", "not_a_reported_default_gateway"},
		{"192.168.3.25", "outside_known_prefixes", "not_a_reported_default_gateway"},
	} {
		t.Run(c.relation+"_"+c.gateway, func(t *testing.T) {
			d := classifyLANSocketPath(entry, ip(c.peer), local, ifaces, routes, true)
			if d.LocalAddr != "private_ipv4" || d.EntryRelation != "different_address" || d.InterfaceKind != "network_interface" ||
				d.PeerRelation != c.relation || d.GatewayRelation != c.gateway {
				t.Fatalf("unexpected categories: %+v", d)
			}
			raw, _ := json.Marshal(d)
			for _, private := range []string{"fixture", "172.17.", "192.168.", "10.10."} {
				if bytes.Contains(raw, []byte(private)) {
					t.Fatal("private topology was serialized")
				}
			}
		})
	}
	d := classifyLANSocketPath(entry, ip("172.17.0.1"), entry, ifaces, routes, true)
	if d.EntryRelation != "same_address" || d.InterfaceKind != "unknown" || d.PeerRelation != "unknown" || d.GatewayRelation != "matches_gateway_interface_unknown" {
		t.Fatalf("invented an interface match: %+v", d)
	}
	d = classifyLANSocketPath(entry, ip("172.17.0.1"), local, ifaces, nil, false)
	if d.PeerRelation != "same_socket_prefix" || d.GatewayRelation != "unknown" {
		t.Fatalf("inaccessible routes were interpreted as facts: %+v", d)
	}
	d = classifyLANSocketPath(entry, ip("172.17.0.1"), local, ifaces, nil, true)
	if d.GatewayRelation != "no_default_gateway_reported" {
		t.Fatalf("empty route table: %+v", d)
	}
	d = classifyLANSocketPath(entry, ip("172.17.0.1"), netip.Addr{}, ifaces, routes, true)
	if d.LocalAddr != "unknown" || d.PeerRelation != "unknown" || d.GatewayRelation != "unknown" {
		t.Fatalf("guessed without the accepted socket address: %+v", d)
	}
}

func TestLANSocketEvidenceFromRealLocalHTTP(t *testing.T) {
	// Use an actual net/http accepted socket. No traffic leaves loopback;
	// the private Host value is only a fixture for the browser's entry.
	const entry = "http://192.168.2.1:8098"
	a := &App{origin: entry, file: filepath.Join(t.TempDir(), "services.json"), key: []byte("fixture-key")}
	server := httptest.NewServer(a)
	defer server.Close()
	entryURL, _ := url.Parse(entry)
	cookie := pinTestSession(t, a)
	fetch := func(method, path, body string) (int, http.Header, []byte) {
		t.Helper()
		r, e := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		r.Host = entryURL.Host
		r.AddCookie(cookie)
		if method == "POST" {
			r.Header.Set("Origin", entry)
		}
		resp, e := server.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		data, e := io.ReadAll(resp.Body)
		if e != nil {
			t.Fatal(e)
		}
		return resp.StatusCode, resp.Header, data
	}
	checkPath := func(raw []byte) {
		t.Helper()
		var msg struct {
			Setup lanSetupDiagnostic `json:"setup"`
		}
		if e := json.Unmarshal(raw, &msg); e != nil {
			t.Fatal(e)
		}
		p := msg.Setup.SocketPath
		if msg.Setup.Reason != "peer_is_loopback" || p == nil || p.LocalAddr != "loopback" || p.EntryRelation != "different_address" || (p.InterfaceKind != "loopback" && p.InterfaceKind != "unknown") || p.PeerRelation != "local_socket_address" {
			t.Fatalf("missing accepted socket evidence: %s", raw)
		}
	}
	code, _, raw := fetch("GET", "/api/lan-http", "")
	if code != 200 {
		t.Fatal(code)
	}
	checkPath(raw)
	code, head, raw := fetch("POST", "/api/lan-http", `{"settings":{"origin":"http://192.168.2.1:8098","subnet":"192.168.2.0/24"},"password":"private-marker","lan_only":true}`)
	if code != 400 || head.Get("X-HomeHub-LAN-Reason") != "peer_is_loopback" || a.appLANSettings() != (lanHTTPSettings{}) {
		t.Fatal("loopback changed persistent policy", code, head)
	}
	checkPath(raw)
	code, _, raw = fetch("GET", "/api/diagnostics", "")
	if code != 200 || bytes.Contains(raw, []byte(`"socket_path":`)) {
		t.Fatal("ordinary polling should not collect socket topology")
	}
	code, _, raw = fetch("GET", "/api/diagnostics.zip", "")
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if code != 200 || e != nil {
		t.Fatal(code, e)
	}
	docs := map[string]string{}
	for _, f := range z.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
		docs[f.Name] = string(b)
		for _, secret := range []string{"private-marker", "192.168.2.", "127.0.0.1", cookie.Value} {
			if strings.Contains(string(b), secret) {
				t.Fatal("private data leaked from diagnostic ZIP", f.Name)
			}
		}
	}
	if !strings.Contains(docs["report.json"], `"socket_path"`) || !strings.Contains(docs["report.json"], `"local_socket_address"`) {
		t.Fatal("missing export-time socket facts")
	}
	if !strings.Contains(docs["events.json"], "lan_http_setup_blocked") || !strings.Contains(docs["events.json"], "lan_http_save_rejected") || !strings.Contains(docs["events.json"], "peer_vs_interface=local_socket_address") {
		t.Fatal("missing failure-time socket facts")
	}
}
