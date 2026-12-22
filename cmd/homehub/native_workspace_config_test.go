package main

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeWorkspaceExactHTTPRegistration(t *testing.T) {
	for _, row := range []struct{ url, addr string }{{"http://192.168.2.5:8095", "192.168.2.5:8095"}, {"http://192.168.2.5:8096/", "192.168.2.5:8096"}} {
		up, err := nativeWorkspaceTarget("", Service{URL: row.url})
		if err != nil || up.existingHTTPAddress != row.addr || up.address != "" {
			t.Fatalf("explicit HTTP target: %#v %v", up, err)
		}
		client, err := newExistingLANClient(netip.MustParseAddrPort(row.addr))
		if err != nil || client.CheckRedirect == nil {
			t.Fatal("fixed transport or redirect policy unavailable")
		}
	}
	for _, addr := range []string{"http://localhost:8080", "http://127.0.0.1:8080", "http://203.0.113.2/app", "http://192.168.2.5:8095/other", "http://192.168.2.5:8095?", "http://user@192.168.2.5", "http://192.168.2.5:", "ftp://192.168.2.5", "https://192.168.2.5:08096"} {
		if _, e := nativeWorkspaceTarget("", Service{URL: addr}); e == nil {
			t.Errorf("accepted unsupported registration: %s", addr)
		}
	}
	up, err := nativeWorkspaceTarget("", Service{URL: "https://192.168.2.5:8096/"})
	if err != nil || up.address != "192.168.2.5:8096" || up.existingHTTPAddress != "" {
		t.Fatalf("HTTPS changed protocol: %#v %v", up, err)
	}
}
func TestNativeWorkspaceConfigBindOriginAndDevice(t *testing.T) {
	origin, picked, e := decodeNativeWorkspaceAll(strings.NewReader(`{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","url":"https://127.0.0.1:2342"}}`))
	q := picked["q"]
	if e != nil || origin != "https://portal.test:19098" || q.id != "qbit" || q.url != "https://127.0.0.1:2342" {
		t.Fatal("strict workspace input", e)
	}
	for _, raw := range []string{`{"qbittorrent":{"id":"qbit","url":"http://192.168.2.5:8095"}}`, `{"origin":"https://portal.test:19098","qbittorrent":"qbit"}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit"}}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","url":"x","skip_verify":true}}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","id":"qbit","url":"x"}}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","url":"x"},"jellyfin":{"id":"qbit","url":"x"}}`} {
		if _, _, e := decodeNativeWorkspaceAll(strings.NewReader(raw)); e == nil {
			t.Errorf("invalid config accepted: %s", raw)
		}
	}
}

func TestNativeWorkspaceManagedStateLink(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "state")
	if e := os.Mkdir(private, 0700); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(dir, "link")
	if e := os.Symlink(private, link); e != nil {
		t.Skip("symlink unsupported in fixture")
	}
	root, e := nativeWorkspaceRoot(link)
	if e != nil {
		t.Fatal("systemd managed data alias:", e)
	}
	root.Close()
	if e = os.Chmod(private, 0755); e != nil {
		t.Fatal(e)
	}
	if root, e = nativeWorkspaceRoot(link); e == nil {
		root.Close()
		t.Fatal("enabled from public state directory")
	}
}

func TestNativeWorkspaceAdditionalStatusRegistration(t *testing.T) {
	all := `{"origin":"https://portal.test:19098","openwrt":{"id":"openwrt","url":"https://192.168.10.2"},"peerbanhelper":{"id":"pbh","url":"https://192.168.10.5:9898/dashboard"},"dsm":{"id":"nas","url":"https://192.168.10.5:5001/"}}`
	_, config, err := decodeNativeWorkspaceAll(strings.NewReader(all))
	if err != nil || len(config) != 3 || config["pbh"].id != "pbh" {
		t.Fatal(config, err)
	}
	target, err := nativeWorkspaceTarget("pbh", Service{URL: config["pbh"].url})
	if err != nil || target.address != "192.168.10.5:9898" {
		t.Fatalf("fixed API origin for explicit /dashboard registration: %#v %v", target, err)
	}
	if _, err = nativeWorkspaceTarget("pbh", Service{URL: "https://192.168.10.5:9898/dashboard/other"}); err == nil {
		t.Fatal("accepted unrecognized dashboard path")
	}
	if _, err = nativeWorkspaceTarget("openwrt", Service{URL: config["pbh"].url}); err == nil {
		t.Fatal("PeerBanHelper landing rule leaked into other device types")
	}
	for _, spec := range nativeWorkspaceSpecs {
		switch spec.kind {
		case "openwrt", "pbh", "dsm":
			if !spec.tlsOnly {
				t.Fatalf("%s must keep TLS", spec.kind)
			}
		}
	}
}
