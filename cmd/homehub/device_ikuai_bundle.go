package main

import (
	"bytes"
	"net/http"
)

// This compatibility rule targets the observed iKuai 4.0.318 login bundle.
// Its root-relative Action calls otherwise reach HomeHub, not the router.
// Do not add a catch-all root route, rewrite unknown firmware or select an
// upstream from browser-provided paths or headers.
const ikuaiKnownLoginAsset = "/static/js/index-DlW6M3iE.js"
const ikuaiKnownLoginSHA = "6c1ea7283a7333221af8fdf4302d1f26c9c038530f412524372700a6fc0317b8"
const maxIKuaiLoginJS = maxVerifiedJSAsset
const ikuaiWorkspacePath = "/static/js/workspace-tHE-Mqug.js"
const ikuaiWorkspaceSHA = "a0e0508807654533e82204109cd882181ca73fb7bc01a24db113934d91eafeb1"
const ikuaiOverviewPath = "/static/js/overview-BCWshGDa.js"
const ikuaiOverviewSHA = "a84f23237524359ab6aee5ba3e5d4818422cbbe2276f963e43b466ca2b51c135"

const ikuaiViteRoot = `function(e){return"/"+e}`
const ikuaiViteMounted = `function(e){return e.startsWith("static/")?"/p/ikuai/"+e:"/"+e}`

func ikuaiDashboardAsset(path string) (workspaceAsset, bool) {
	var digest string
	var paths []mountedPathLiteral
	switch path {
	case ikuaiWorkspacePath:
		digest = ikuaiWorkspaceSHA
		paths = []mountedPathLiteral{{"/Action/call", 28}, {"/Action/message", 3}}
	case ikuaiOverviewPath:
		digest = ikuaiOverviewSHA
		paths = []mountedPathLiteral{{"/Action/call", 41}, {"/static/images/defaultMachine-BGiu1XaM.png", 1}}
	default:
		return workspaceAsset{}, false
	}
	edits := mountedPathEdits("/p/ikuai", paths...)
	if path == ikuaiWorkspacePath {
		edits = append(edits, workspaceAssetEdit{"${window.location.host}/Action/rtcollect/websocket", "${window.location.host}/p/ikuai/Action/rtcollect/websocket", 1})
	}
	return workspaceAsset{path, digest, "js", edits}, true
}

func (a *App) adaptVerifiedIKuaiBundle(resp *http.Response, r *http.Request, s Service, base string) error {
	if s.ID != "ikuai" || base != "/p/ikuai" || !adaptiveDeviceMode(s.Mode) {
		return nil
	}
	// Use the same TLS identity that verified the private upstream connection.
	tlsConfig := a.devicePageTLS(s)
	if tlsConfig == nil || tlsConfig.ServerName != iKuaiTLSName || tlsConfig.InsecureSkipVerify {
		return nil
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if asset, ok := ikuaiDashboardAsset(resp.Request.URL.Path); ok {
			return adaptWorkspaceAssetWithLimit(resp, asset, maxIKuaiLoginJS)
		}
	}
	return adaptIKuaiLoginBundle(resp, ikuaiKnownLoginSHA, encodeRequestServiceCookie(r, s.ID, "sess_key"), nativeRequestOrigin(r) != "")
}

func adaptIKuaiLoginBundle(resp *http.Response, expected, sessionCookie string, secure bool) error {
	asset := workspaceAsset{path: ikuaiKnownLoginAsset, mime: "js", digest: expected}
	b, err := verifiedAsset(resp, asset, maxIKuaiLoginJS, false)
	if err != nil || b == nil {
		return err
	}
	next := b
	// Vite resolves lazy CSS and module preloads from the origin root by
	// default. Only its own static dependencies belong under the device.
	if bytes.Count(b, []byte(ikuaiViteRoot)) == 1 {
		next = bytes.Replace(next, []byte(ikuaiViteRoot), []byte(ikuaiViteMounted), 1)
	}
	for _, p := range []string{"/Action/login", "/Action/call", "/Action/upload",
		"/static/js/first.json", "/json/menu.json",
		"/json/protocols_cn.json", "/json/protocols_en.json", "/json/protocols_tw.json",
		"/json/protocols_appid_cn.json", "/json/protocols_appid_en.json", "/json/protocols_appid_tw.json",
		"/static/images/icoRoute-B2fxQ7Bk.svg", "/static/images/mesh-DrE-gWX2.png",
	} {
		next = bytes.ReplaceAll(next, []byte(`"`+p+`"`), []byte(`"/p/ikuai`+p+`"`))
	}
	// All four full-page resets in this exact firmware must stay in its mounted origin path.
	next = bytes.ReplaceAll(next, []byte(`window.location.href="/"`), []byte(`window.location.href="/p/ikuai/"`))
	// The router checks its own session marker in the browser after login.
	// Translate only this known script, not the proxy cookie namespace.
	if sessionCookie != "" {
		next = bytes.ReplaceAll(next, []byte(`f.remove("sess_key",{path:"/"`), []byte(`f.remove("sess_key",{path:"/p/ikuai/"`))
		opt := `{path:"/p/ikuai/",sameSite:"Strict"`
		if secure {
			opt += `,secure:true`
		}
		opt += "}"
		next = bytes.ReplaceAll(next, []byte(`f.remove("sess_key")`), []byte(`f.remove("sess_key",`+opt+`)`))
		next = bytes.ReplaceAll(next, []byte(`f.set("sess_key",Z)`), []byte(`f.set("sess_key",Z,`+opt+`)`))
		next = bytes.ReplaceAll(next, []byte(`"sess_key"`), []byte(`"`+sessionCookie+`"`))
	}
	changed := !bytes.Equal(b, next)
	replaceAsset(resp, next, changed)
	if !changed {
		return nil
	}
	resp.Header.Set("Cache-Control", "no-store")
	return nil
}
