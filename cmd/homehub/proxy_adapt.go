package main

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const maxAdaptiveHTML = 768 * 1024
const adaptiveMode = "adapt"

type preservedProxyBody struct {
	io.Reader
	io.Closer
}

// Rewrite only static URLs that point to the selected device. Neither Referer
// nor a program-wide last device participates in selecting the upstream.
func scopeAdaptiveURL(raw string, target *url.URL, base string) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" || strings.ContainsAny(value, "\\\r\n\x00") {
		return raw, false
	}
	u, err := url.Parse(value)
	if err != nil || u.Opaque != "" || u.User != nil {
		return raw, false
	}
	if u.Host == "" {
		if u.IsAbs() || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") {
			return raw, false
		}
		if u.Path == base || strings.HasPrefix(u.Path, base+"/") {
			return raw, false
		}
	} else if !sameAdaptiveDeviceOrigin(u, target) {
		return raw, false
	}
	scoped, err := rewriteLocation(value, target, target, base, adaptiveMode)
	if err != nil {
		return raw, false
	}
	return scoped, scoped != raw
}

func validAdaptivePath(p string) bool {
	if strings.ContainsAny(p, "\\\r\n\x00") {
		return false
	}
	for _, segment := range strings.Split(p, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func adaptiveURLAttribute(tag, attr string) bool {
	switch attr {
	case "href":
		return tag == "a" || tag == "area" || tag == "base" || tag == "link"
	case "src":
		switch tag {
		case "script", "img", "iframe", "audio", "video", "source", "track", "embed", "input":
			return true
		}
	case "action":
		return tag == "form"
	case "formaction":
		return tag == "button" || tag == "input"
	case "poster":
		return tag == "video"
	case "data":
		return tag == "object"
	}
	return false
}

// Parse HTML tokens, not arbitrary Javascript or CSS. Preserve raw script
// content, comments, document text, and every unchanged token as received.
func adaptDeviceHTMLWithQuickstart(input []byte, target *url.URL, base, quickstartRoot string, options ...*deviceTopNav) ([]byte, bool) {
	var nav *deviceTopNav
	if len(options) > 0 {
		nav = options[0]
	}
	if !utf8.Valid(input) {
		return input, false
	}
	z := html.NewTokenizer(bytes.NewReader(input))
	z.SetMaxBuf(maxAdaptiveHTML + 1)
	var output bytes.Buffer
	var changed, inserted bool
	var checkedRefreshBase, localBase bool
	nested := 0
	patchQuickstart := false
	for {
		switch tt := z.Next(); tt {
		case html.ErrorToken:
			if z.Err() != io.EOF || !changed {
				return input, false
			}
			output.Write(z.Raw())
			if nav != nil {
				nav.added = inserted
			}
			return output.Bytes(), true
		case html.StartTagToken, html.SelfClosingTagToken:
			// Token() may normalize its backing bytes. Snapshot the raw tag
			// first so unchanged HTML is passed through byte for byte.
			raw := bytes.Clone(z.Raw())
			t := z.Token()
			patchQuickstart = quickstartRoot != "" && nested == 0 && tt == html.StartTagToken && quickstartInlineScript(t)
			dirty := false
			if nested == 0 && t.Data == "meta" {
				if i := metaRefreshContent(t); i >= 0 {
					if next, ok := scopeDeviceRefresh(t.Attr[i].Val, target, base); ok {
						if !checkedRefreshBase {
							localBase, checkedRefreshBase = localRefreshBase(input, target), true
						}
						if localBase {
							t.Attr[i].Val, dirty = next, true
						}
					}
				}
			}
			for i, attr := range t.Attr {
				if attr.Namespace != "" || !adaptiveURLAttribute(t.Data, attr.Key) {
					continue
				}
				if next, ok := scopeAdaptiveURL(attr.Val, target, base); ok {
					t.Attr[i].Val, dirty = next, true
				}
			}
			if dirty {
				changed = true
				output.WriteString(t.String())
			} else {
				output.Write(raw)
			}
			if tt == html.StartTagToken {
				switch t.Data {
				case "template", "svg", "math":
					nested++
				case "body":
					if nav != nil && nested == 0 && !inserted {
						output.WriteString(nav.markup)
						inserted = true
						changed = true
					}
				}
			}
		case html.EndTagToken:
			patchQuickstart = false
			raw := bytes.Clone(z.Raw())
			if nested > 0 {
				switch z.Token().Data {
				case "template", "svg", "math":
					nested--
				}
			}
			output.Write(raw)
		case html.TextToken:
			if patchQuickstart {
				patchQuickstart = false
				if next, ok := scopeQuickstartPrefix(z.Raw(), base, quickstartRoot); ok {
					output.Write(next)
					changed = true
					continue
				}
			}
			output.Write(z.Raw())
		default:
			output.Write(z.Raw())
		}
	}
}

func adaptDeviceResponseWithWorkspace(resp *http.Response, target *url.URL, base string, workspace bool, options ...*deviceTopNav) error {
	if resp.Body == nil || resp.Request == nil || resp.Request.URL == nil || resp.Request.Method == http.MethodHead || resp.ContentLength > maxAdaptiveHTML ||
		noTransform(resp.Header) || resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Content-Range") != "" || resp.Header.Get("Content-Disposition") != "" {
		return nil
	}
	mimeType, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil
	}
	upath := resp.Request.URL.Path
	luci := base == "/p/openwrt" && resp.Request.Method == http.MethodGet
	theme := luci && upath == "/luci-static/vantage/vantage.css" && mimeType == "text/css" && resp.StatusCode == http.StatusOK
	// Vantage correctly returns a populated login page with a 403. Asset links
	// still need the device prefix; never normalize the response status to 200.
	authDoc := luci && (upath == "/cgi-bin/luci" || strings.HasPrefix(upath, "/cgi-bin/luci/")) && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden)
	if !theme && (mimeType != "text/html" || (resp.StatusCode != http.StatusOK && !authDoc)) {
		return nil
	}
	if !supportedCharset(params) {
		return nil
	}
	b, err := readAsset(resp, maxAdaptiveHTML)
	if err != nil || b == nil {
		return err
	}
	if values := resp.Header.Values("Refresh"); !theme && len(values) == 1 {
		if next, ok := scopeDeviceRefresh(values[0], target, base); ok && localRefreshBase(b, target) {
			resp.Header.Set("Refresh", next)
		}
	}
	var next []byte
	var changed bool
	if theme {
		// The known Vantage stylesheet references a sibling SVG by a root URL.
		// Preserve every other token (including fragment filters, arbitrary CSS
		// and third-party URLs). A sibling automatically remains in this device.
		if !utf8.Valid(b) {
			next = b
		} else {
			next = bytes.ReplaceAll(b, []byte("url('/luci-static/vantage/pattern.svg')"), []byte("url('pattern.svg')"))
			changed = !bytes.Equal(next, b)
		}
	} else {
		var quickstartRoot string
		if workspace && luci && resp.StatusCode == http.StatusOK {
			quickstartRoot = quickstartPageBase(upath, resp.Request.URL.RawPath)
			if quickstartRoot != "" && !quickstartInlinePolicy(resp.Header, b) {
				quickstartRoot = ""
			}
		}
		next, changed = adaptDeviceHTMLWithQuickstart(b, target, base, quickstartRoot, options...)
	}
	replaceAsset(resp, next, changed)
	return nil
}

// Oversized assets are passed through without buffering the rest. A nil
// sample with no error means the prefix was reattached to the source.
func readAsset(resp *http.Response, limit int64) ([]byte, error) {
	body := resp.Body
	b, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		resp.Body = preservedProxyBody{io.MultiReader(bytes.NewReader(b), body), body}
		return nil, nil
	}
	return b, nil
}

func replaceAsset(resp *http.Response, next []byte, changed bool) {
	resp.Body = preservedProxyBody{bytes.NewReader(next), resp.Body}
	if !changed {
		return
	}
	resp.ContentLength = int64(len(next))
	resp.TransferEncoding = nil
	for _, h := range []string{"Transfer-Encoding", "ETag", "Content-MD5", "Digest", "Content-Digest", "Repr-Digest", "Last-Modified", "Accept-Ranges"} {
		resp.Header.Del(h)
	}
	resp.Header.Set("Content-Length", strconv.Itoa(len(next)))
}

func supportedCharset(params map[string]string) bool {
	switch strings.ToLower(params["charset"]) {
	case "", "utf-8", "utf8", "us-ascii":
		return true
	}
	return false
}
