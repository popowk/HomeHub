package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNativeTrustRejectsLegacyOptOut(t *testing.T) {
	for _, dev := range []string{"qbittorrent", "jellyfin"} {
		for _, flag := range []string{"true", "false", "null"} {
			_, err := decodeNativeLane(strings.NewReader(fmt.Sprintf("{\"listen\":\"127.0.0.1:18443\",%q:{\"address\":\"127.0.0.1:8443\",\"insecure_skip_verify\":%s}}", dev, flag)))
			if err == nil || !strings.Contains(err.Error(), "--trust-device") {
				t.Fatalf("%s %s: %v", dev, flag, err)
			}
		}
	}
}

func TestNativeDeviceTrustEnrollment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("private Unix directory required")
	}
	fixture := laneFixturePEM(t, "q.fixture.test")
	other := laneFixturePEM(t, "other.fixture.test")
	dir := laneTestDirectory(t, "127.0.0.1:18443", nil)
	root, err := laneRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	source := filepath.Join(t.TempDir(), "public.pem")
	fingerprint := func(content []byte) string {
		cert, _ := pem.Decode(content)
		return fmt.Sprintf("%x", sha256.Sum256(cert.Bytes))
	}
	digest := fingerprint(fixture.cert)
	colon := func(s string) string {
		p := make([]string, 0, len(s)/2)
		for i := 0; i < len(s); i += 2 {
			p = append(p, s[i:i+2])
		}
		return strings.Join(p, ":")
	}
	write := func(content []byte) {
		t.Helper()
		if err := os.WriteFile(source, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(fixture.cert)
	if err := trustDeviceMain([]string{dir, "qbittorrent", source, colon(strings.ToUpper(digest))}); err != nil {
		t.Fatal(err)
	}
	if got, e := os.ReadFile(filepath.Join(dir, "qbittorrent-ca.pem")); e != nil || !bytes.Equal(got, fixture.cert) {
		t.Fatal("wrong enrolled certificate", e)
	}
	if _, e := os.Stat(filepath.Join(dir, "jellyfin-ca.pem")); !os.IsNotExist(e) {
		t.Fatal("other device was changed")
	}
	checkRejected := func(input []byte, expected, dev string, now time.Time) {
		t.Helper()
		write(input)
		if _, e := enrollNativeDevice(root, dev, source, expected, now); e == nil {
			t.Fatal("unexpected enrollment")
		}
		if got, e := os.ReadFile(filepath.Join(dir, "qbittorrent-ca.pem")); e != nil || !bytes.Equal(got, fixture.cert) {
			t.Fatal("failed import changed previous trust")
		}
	}
	now := time.Now()
	checkRejected(fixture.ca, digest, "qbittorrent", now)
	checkRejected(fixture.cert, "abc", "qbittorrent", now)
	checkRejected(other.cert, fingerprint(other.cert), "qbittorrent", now)
	checkRejected(fixture.key, digest, "qbittorrent", now)
	checkRejected(append(append([]byte{}, fixture.cert...), fixture.ca...), digest, "qbittorrent", now)
	checkRejected(fixture.cert, digest, "jellyfin", now)
	checkRejected(fixture.cert, digest, "../device", now)
	checkRejected(fixture.cert, digest, "qbittorrent", now.Add(24*time.Hour))
	write(fixture.ca)
	if kind, e := enrollNativeDevice(root, "qbittorrent", source, fingerprint(fixture.ca), now); e != nil || kind != "certificate authority" {
		t.Fatalf("CA enrollment: %s %v", kind, e)
	}
	if got, e := os.ReadFile(filepath.Join(dir, "qbittorrent-ca.pem")); e != nil || !bytes.Equal(got, fixture.ca) {
		t.Fatal("rotation did not replace the prior certificate")
	}
	laneTestWrite(t, dir, "native-lane.json", []byte("{\"listen\":\"127.0.0.1:18443\",\"qbittorrent\":{\"existing_http_address\":\"192.168.20.14:8090\"}}"), 0600)
	if _, e := enrollNativeDevice(root, "qbittorrent", source, fingerprint(fixture.ca), now); e == nil {
		t.Fatal("enrolled a plain HTTP target")
	}
}
