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
		up, err := nativeWorkspaceBackend(Service{URL: row.url})
		if err != nil || up.existingHTTPAddress != row.addr || up.address != "" {
			t.Fatalf("explicit HTTP target: %#v %v", up, err)
		}
		client, err := newExistingLANClient(netip.MustParseAddrPort(row.addr))
		if err != nil || client.CheckRedirect == nil {
			t.Fatal("fixed transport or redirect policy unavailable")
		}
	}
	for _, addr := range []string{"http://localhost:8080", "http://127.0.0.1:8080", "http://203.0.113.2/app", "http://192.168.2.5:8095/other", "http://192.168.2.5:8095?", "http://user@192.168.2.5", "http://192.168.2.5:", "ftp://192.168.2.5", "https://192.168.2.5:08096"} {
		if _, e := nativeWorkspaceBackend(Service{URL: addr}); e == nil {
			t.Errorf("accepted unsupported registration: %s", addr)
		}
	}
	up, err := nativeWorkspaceBackend(Service{URL: "https://192.168.2.5:8096/"})
	if err != nil || up.address != "192.168.2.5:8096" || up.existingHTTPAddress != "" {
		t.Fatalf("HTTPS changed protocol: %#v %v", up, err)
	}
}
func TestNativeWorkspaceConfigBindOriginAndDevice(t *testing.T) {
	origin, q, _, e := decodeNativeWorkspace(strings.NewReader(`{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","url":"https://127.0.0.1:2342"}}`))
	if e != nil || origin != "https://portal.test:19098" || q.id != "qbit" || q.url != "https://127.0.0.1:2342" {
		t.Fatal("strict workspace input", e)
	}
	for _, raw := range []string{`{"qbittorrent":{"id":"qbit","url":"http://192.168.2.5:8095"}}`, `{"origin":"https://portal.test:19098","qbittorrent":"qbit"}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit"}}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","url":"x","skip_verify":true}}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","id":"qbit","url":"x"}}`, `{"origin":"https://portal.test:19098","qbittorrent":{"id":"qbit","url":"x"},"jellyfin":{"id":"qbit","url":"x"}}`} {
		if _, _, _, e := decodeNativeWorkspace(strings.NewReader(raw)); e == nil {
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
