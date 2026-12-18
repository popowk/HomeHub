package main

import (
	"net/http"
	"net/url"
	"strings"
)

const (
	dpanelVerifiedID     = "dpanel"
	dpanelUIPath         = "/dpanel/ui"
	dpanelHTMLDigest     = "fe53b94bf6f286a78c1547358bf62546b7d7b52557c7b4acf0f50bf960ce787c"
	dpanelUmiPath        = "/dpanel/static/asset/umi.56c5c89f.js"
	dpanelUmiDigest      = "3e9213dd2a1ab6b7d424bd4becff9ad82e5ebcdc1365154286e6ce4e19861e3b"
	dpanelLoginChunkPath = "/dpanel/static/asset/p__user__login__index.237ea19e.async.js"
	dpanelLoginChunkSHA  = "e9072728455614deb030c5503de5aa1a6eddaf1b58f449486d1d2290b2f09399"
	maxDPanelUmiSize     = 3 * 1024 * 1024
)

func verifiedDPanelTarget(s Service, target *url.URL, base string) bool {
	if s.ID != dpanelVerifiedID || base != "/p/"+dpanelVerifiedID || !adaptiveDeviceMode(s.Mode) ||
		target == nil || target.Opaque != "" || target.User != nil || target.Scheme != "http" || target.Port() != "8807" {
		return false
	}
	_, private := privateIPv4(target.Hostname())
	return private
}

func dpanelHTMLAsset(path, mount string) workspaceAsset {
	return workspaceAsset{path, dpanelHTMLDigest, "text/html", []workspaceAssetEdit{
		{"window.location.href = '/dpanel/ui';", "window.location.href = '" + mount + dpanelUIPath + "';", 1},
		// The inspected application reads this native template value as the
		// Axios base. Its own path prefix remains /dpanel after stripping mount.
		{"/*BASE_URL_TEMPLATE*/", "window.BASE_URL = '" + mount + "';", 1},
	}}
}

func dpanelUmiAsset(mount string) workspaceAsset {
	return workspaceAsset{dpanelUmiPath, dpanelUmiDigest, "js", mountedPathEdits(mount,
		mountedPathLiteral{dpanelUIPath, 1},
		mountedPathLiteral{dpanelUIPath + "/user/login", 1},
		mountedPathLiteral{"/dpanel/static/asset/", 3},
		mountedPathLiteral{"/dpanel/static/asset/i18n/", 1},
		mountedPathLiteral{"/dpanel/static/asset/img/logo.png", 1},
		mountedPathLiteral{"/dpanel/static/asset/img/logo-small.png", 1},
		mountedPathLiteral{"/dpanel/ws/common", 1},
	)}
}

// Must run before the standard HTML tokenizer, since that tokenizer changes
// the upstream shell bytes before the release digest could be verified. No
// root aliases or transport/authorization changes; the registered proxy still
// strips only the single HomeHub device mount from each outgoing request.
func adaptVerifiedDPanelAsset(resp *http.Response, s Service, target *url.URL, base string) error {
	if !verifiedDPanelTarget(s, target, base) || resp.Request == nil || resp.Request.URL == nil {
		return nil
	}
	path := resp.Request.URL.Path
	switch {
	case path == "/" || path == dpanelUIPath || strings.HasPrefix(path, dpanelUIPath+"/"):
		return adaptWorkspaceAsset(resp, dpanelHTMLAsset(path, base))
	case path == dpanelUmiPath:
		return adaptWorkspaceAssetWithLimit(resp, dpanelUmiAsset(base), maxDPanelUmiSize)
	case path == dpanelLoginChunkPath:
		edits := mountedPathEdits(base,
			mountedPathLiteral{"/dpanel/static/asset/img/logo.png", 1},
			mountedPathLiteral{"/dpanel/static/asset/img/logo-dark.png", 1},
		)
		// Ordinary login and an already signed-in account return to the
		// nested UI. Do not change WebAuthn / external OAuth destinations.
		edits = append(edits, workspaceAssetEdit{
			`window.location.href="/dpanel/ui"`, `window.location.href="` + base + dpanelUIPath + `"`, 3,
		})
		return adaptWorkspaceAsset(resp, workspaceAsset{dpanelLoginChunkPath, dpanelLoginChunkSHA, "js", edits})
	}
	return nil
}
