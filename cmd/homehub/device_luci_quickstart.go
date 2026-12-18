package main

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

const (
	luciQuickstartRoot   = "/cgi-bin/luci/admin/quickstart"
	luciNetworkGuideRoot = "/cgi-bin/luci/admin/network_guide/pages"
	luciQuickWiFiRoot    = "/cgi-bin/luci/admin/quickwifi/pages"
)

// The upstream Quickstart template's inline code runs before its external Vue
// bundle, and otherwise replaces a mounted path with the bare device path.
// Match the original vendor logic, not session data or arbitrary Javascript.
// This edit changes only the existing URL literal; it does not add JS.
func scopeQuickstartPrefix(raw []byte, mount, vendorRoot string) ([]byte, bool) {
	switch vendorRoot {
	case luciQuickstartRoot, luciNetworkGuideRoot, luciQuickWiFiRoot:
	default:
		return raw, false
	}
	prefix := `var vue_prefix="` + vendorRoot + `";`
	if mount != "/p/openwrt" || bytes.Count(raw, []byte(prefix)) != 1 {
		return raw, false
	}
	for _, mark := range []string{
		`window.vue_base = vue_prefix + '/';`,
		`if (location.pathname != vue_prefix && !location.pathname.startsWith(window.vue_base))`,
		`window.history.replaceState({}, null, vue_prefix);`,
		`location.href = vue_prefix;`,
	} {
		if !bytes.Contains(raw, []byte(mark)) {
			return raw, false
		}
	}
	return bytes.Replace(raw, []byte(prefix), []byte(`var vue_prefix="`+mount+vendorRoot+`";`), 1), true
}

func quickstartInlineScript(t html.Token) bool {
	if t.Data != "script" {
		return false
	}
	for _, a := range t.Attr {
		if a.Namespace != "" || a.Key == "src" || a.Key == "integrity" {
			return false
		}
		if a.Key == "type" {
			switch strings.ToLower(strings.TrimSpace(a.Val)) {
			case "", "text/javascript", "application/javascript":
			default:
				return false
			}
		}
	}
	return true
}

// Do not invalidate a script-integrity policy by editing its bytes. No CSP,
// nonce, or iframe restrictions are modified. Keep upstream policy authoritative.
func quickstartInlinePolicy(header http.Header, raw []byte) bool {
	for _, name := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		for _, value := range header.Values(name) {
			value = strings.ToLower(value)
			for _, prefix := range []string{"'sha256-", "'sha384-", "'sha512-"} {
				if strings.Contains(value, prefix) {
					return false
				}
			}
		}
	}
	// A meta policy is rare for this adapter. Leave it alone rather than
	// risk invalidating an integrity hash delivered inside the document.
	return !bytes.Contains(bytes.ToLower(raw), []byte("content-security-policy"))
}

func quickstartPageBase(path, rawPath string) string {
	if rawPath != "" || !validAdaptivePath(path) {
		return ""
	}
	for _, root := range []string{luciQuickstartRoot, luciNetworkGuideRoot, luciQuickWiFiRoot} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return root
		}
	}
	return ""
}

// Restore bookmarks or open iframe addresses produced by the old history
// bug, but only on the exact doubled root of the authenticated workspace.
// Never forward a root alias, a POST, or any arbitrary target.
func (a *App) quickstartCanonicalURL(r *http.Request, s Service, base string) (string, bool) {
	if s.ID != "openwrt" || base != "/p/openwrt" || !a.workspaceProfile(s) ||
		(r.Method != http.MethodGet && r.Method != http.MethodHead) || r.URL.RawPath != "" {
		return "", false
	}
	root := base + luciQuickstartRoot
	switch r.URL.Path {
	case root + luciQuickstartRoot:
	case root + luciQuickstartRoot + "/":
		root += "/"
	default:
		return "", false
	}
	u := url.URL{Path: root, RawQuery: r.URL.RawQuery, ForceQuery: r.URL.ForceQuery}
	return u.String(), true
}
