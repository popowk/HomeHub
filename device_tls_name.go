package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

const deviceTLSNamesEnv = "HOMEHUB_DEVICE_TLS_NAMES"

type deviceTLSNameBinding struct {
	Endpoint   string `json:"endpoint"`
	ServerName string `json:"server_name"`
}

func deviceHTTPSAuthority(raw string) (string, bool) {
	if strings.ContainsAny(raw, "#\r\n\t\\") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") {
		return "", false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || ip.Zone() != "" {
		return "", false
	}
	port := u.Port()
	if port == "" {
		if strings.HasSuffix(u.Host, ":") {
			return "", false
		}
		port = "443"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", false
	}
	return net.JoinHostPort(ip.String(), port), ip.IsPrivate()
}

func fixedDeviceHTTPSAuthority(raw string) string {
	authority, _ := deviceHTTPSAuthority(raw)
	return authority
}

func validatedTLSName(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if len(raw) == 0 || len(raw) > 253 {
		return ""
	}
	if _, err := netip.ParseAddr(raw); err == nil {
		return ""
	}
	hasLetter := false
	for _, part := range strings.Split(raw, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return ""
		}
		for _, ch := range []byte(part) {
			switch {
			case ch >= 'a' && ch <= 'z':
				hasLetter = true
			case ch >= '0' && ch <= '9', ch == '-':
			default:
				return ""
			}
		}
	}
	if !hasLetter {
		return ""
	}
	return raw
}

func parseDeviceTLSNames(raw string) (map[string]deviceTLSNameBinding, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	invalid := errors.New("invalid TLS device name bindings")
	if len(raw) > 16384 {
		return nil, invalid
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return nil, invalid
	}
	names := make(map[string]deviceTLSNameBinding)
	for decoder.More() {
		key, err := decoder.Token()
		id, isString := key.(string)
		if err != nil || !isString || !idRE.MatchString(id) || len(names) >= 16 {
			return nil, invalid
		}
		if _, duplicate := names[id]; duplicate {
			return nil, invalid
		}
		var binding deviceTLSNameBinding
		if decoder.Decode(&binding) != nil {
			return nil, invalid
		}
		authority, private := deviceHTTPSAuthority(binding.Endpoint)
		binding.Endpoint = authority
		binding.ServerName = validatedTLSName(binding.ServerName)
		if !private || binding.Endpoint == "" || binding.ServerName == "" {
			return nil, invalid
		}
		names[id] = binding
	}
	if close, err := decoder.Token(); err != nil || close != json.Delim('}') {
		return nil, invalid
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, invalid
	}
	return names, nil
}
