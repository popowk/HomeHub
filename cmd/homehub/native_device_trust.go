package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Offline enrollment. We never ask the network for the material or fingerprint
// being approved, and do not add this trust to any other target or the OS.
const trustDeviceCommand = "--trust-device"

func parseTrustDigest(text string) ([]byte, error) {
	if strings.Contains(text, ":") {
		parts := strings.Split(text, ":")
		if len(parts) != sha256.Size {
			return nil, errors.New("expected a SHA-256 certificate fingerprint")
		}
		for _, part := range parts {
			if len(part) != 2 {
				return nil, errors.New("invalid SHA-256 certificate fingerprint")
			}
		}
		text = strings.Join(parts, "")
	}
	d, err := hex.DecodeString(text)
	if err != nil || len(d) != sha256.Size {
		return nil, errors.New("expected a SHA-256 certificate fingerprint")
	}
	return d, nil
}

func trustDeviceMain(args []string) error {
	if len(args) != 4 {
		return errors.New("usage: homehub --trust-device CONFIG_DIR qbittorrent|jellyfin CERTIFICATE.pem EXPECTED_SHA256")
	}
	root, err := laneRoot(args[0])
	if err != nil {
		return err
	}
	defer root.Close()
	kind, err := enrollNativeDevice(root, args[1], args[2], args[3], time.Now())
	if err == nil {
		fmt.Printf("%s: registered %s; restart the native lane to apply.\n", args[1], kind)
	}
	return err
}

func enrollNativeDevice(root *os.Root, device, source, digest string, now time.Time) (string, error) {
	expected, err := parseTrustDigest(digest)
	if err != nil {
		return "", err
	}
	b, err := nativeFile(root, "native-lane.json", 4096, false)
	if err != nil {
		return "", errors.New("native lane: configuration unavailable")
	}
	cfg, err := decodeNativeLane(bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	var t *nativeLaneTarget
	switch device {
	case "qbittorrent":
		t = cfg.q
	case "jellyfin":
		t = cfg.j
	default:
		return "", errors.New("unknown native device")
	}
	if t == nil || t.existingHTTPAddress != "" {
		return "", errors.New("register a fixed HTTPS device before importing its certificate")
	}
	front, err := laneFront(cfg.listen)
	if err != nil {
		return "", err
	}
	_, hostname, err := laneTarget(t, front)
	if err != nil {
		return "", err
	}

	// Accept exactly one public certificate (no keys, bundles, or trailing data).
	path, err := filepath.Abs(source)
	if err != nil {
		return "", err
	}
	input, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", errors.New("cannot read certificate file")
	}
	defer input.Close()
	raw, err := nativeFile(input, filepath.Base(path), 128<<10, false)
	if err != nil {
		return "", errors.New("cannot read certificate file")
	}
	raw = bytes.TrimSpace(raw)
	if !bytes.HasPrefix(raw, []byte("-----BEGIN CERTIFICATE-----")) || bytes.Count(raw, []byte("-----BEGIN ")) != 1 {
		return "", errors.New("provide one public PEM certificate, not a key or bundle")
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return "", errors.New("invalid public certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", errors.New("invalid certificate")
	}
	actual := sha256.Sum256(cert.Raw)
	if !bytes.Equal(actual[:], expected) {
		return "", errors.New("fingerprint mismatch: device trust unchanged")
	}
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return "", errors.New("certificate is not currently valid")
	}
	kind := "device certificate"
	if cert.IsCA {
		if !cert.BasicConstraintsValid || cert.KeyUsage != 0 && cert.KeyUsage&x509.KeyUsageCertSign == 0 {
			return "", errors.New("certificate cannot sign device certificates")
		}
		kind = "certificate authority"
	} else {
		roots := x509.NewCertPool()
		roots.AddCert(cert)
		if _, err := cert.Verify(x509.VerifyOptions{DNSName: hostname, Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			return "", errors.New("certificate does not validate for this device name and server usage")
		}
	}
	dest := device + "-ca.pem"
	if current, e := root.Lstat(dest); e == nil && !current.Mode().IsRegular() {
		return "", errors.New("refusing non-regular device trust file")
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	tmp := ".trust-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tmp)
	err = pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = root.Rename(tmp, dest); err != nil {
		return "", err
	}
	return kind, nil
}
