package main

import (
	"bytes"
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

// HTTPS :443 and HTTP :80 are spelling differences, not different devices.
// Do not resolve names, allow alternate schemes/nondefault ports, or select
// upstreams here. The HTTP transport still uses the saved device address.
func sameAdaptiveDeviceOrigin(candidate, device *url.URL) bool {
	if candidate == nil || device == nil || candidate.User != nil || candidate.Host == "" || device.Host == "" {
		return false
	}
	if scheme := candidate.Scheme; scheme != "" && !strings.EqualFold(scheme, device.Scheme) {
		return false
	}
	var suffix string
	switch strings.ToLower(device.Scheme) {
	case "http":
		suffix = ":80"
	case "https":
		suffix = ":443"
	default:
		return false
	}
	return strings.EqualFold(strings.TrimSuffix(candidate.Host, suffix), strings.TrimSuffix(device.Host, suffix))
}

func decimalDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Only the conventional "delay; url=..." form is adapted. This is not a
// browser Refresh parser: unfamiliar forms and ordinary relative navigations
// stay byte-for-byte as supplied, not reinterpreted as a device target.
func scopeDeviceRefresh(raw string, target *url.URL, base string) (string, bool) {
	if strings.ContainsAny(raw, "\r\n\f\x00") {
		return raw, false
	}
	delay, rest, ok := strings.Cut(raw, ";")
	if !ok {
		return raw, false
	}
	secs, frac, decimal := strings.Cut(strings.Trim(delay, " \t"), ".")
	if !decimalDigits(secs) || (decimal && !decimalDigits(frac)) {
		return raw, false
	}
	name, value, ok := strings.Cut(rest, "=")
	if !ok || !strings.EqualFold(strings.Trim(name, " \t"), "url") {
		return raw, false
	}
	value = strings.Trim(value, " \t")
	if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	if value == "" || strings.ContainsAny(value, "'\" \t") {
		return raw, false
	}
	next, changed := scopeAdaptiveURL(value, target, base)
	if !changed {
		return raw, false
	}
	return strings.Trim(delay, " \t") + "; url=" + next, true
}

// x/net/html uses the HTML tokenizer rule that the first instance of an
// attribute wins. Search parsed attributes, never look for refresh in raw text.
func metaRefreshContent(t html.Token) int {
	content := -1
	var pragma string
	for i, a := range t.Attr {
		if a.Namespace != "" {
			continue
		}
		switch a.Key {
		case "http-equiv":
			pragma = a.Val
		case "content":
			content = i
		}
	}
	if !strings.EqualFold(pragma, "refresh") {
		return -1
	}
	return content
}

// A root-relative result must resolve on the portal, not on an unrelated
// origin supplied by an upstream <base> element. Called only for pages with
// a refresh that would actually change. Check conservatively across all tags.
func localRefreshBase(input []byte, device *url.URL) bool {
	z := html.NewTokenizer(bytes.NewReader(input))
	z.SetMaxBuf(maxAdaptiveHTML + 1)
	for {
		switch z.Next() {
		case html.ErrorToken:
			return z.Err() == io.EOF
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, more := z.TagName()
			if !bytes.Equal(tag, []byte("base")) {
				continue
			}
			for more {
				key, val, again := z.TagAttr()
				more = again
				if !bytes.Equal(key, []byte("href")) {
					continue
				}
				s := strings.TrimSpace(string(val))
				if strings.ContainsAny(s, "\\\r\n\t\x00") || strings.HasPrefix(s, "///") {
					return false
				}
				u, err := url.Parse(s)
				if err != nil || u.Opaque != "" || u.User != nil || (u.Host != "" || u.IsAbs()) && !sameAdaptiveDeviceOrigin(u, device) {
					return false
				}
			}
		}
	}
}
