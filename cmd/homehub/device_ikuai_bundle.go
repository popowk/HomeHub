package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"strconv"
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

const ikuaiLineMonitoringPath = "/static/js/index-CxSgx3wy.js"
const ikuaiLineMonitoringSHA = "f434327293a093a8a36b0626a843ebe7f6505ebb938172314bb61bc9c29f96ca"

const ikuaiTerminalReadPath = "/static/js/terminalMonitoring-CEqdnlSy.js"
const ikuaiTerminalReadSHA = "d44436a757011ec526cb729ec81d393678a081816221904f10fd5b64ec361820"

const ikuaiIPv4PagePath = "/static/js/IPv4Page-Dc9KWpPv.js"
const ikuaiIPv4PageSHA = "7e6665375f754a9bf0432ec287101b7f27fff465dd609b1bf2954cf596f8e9ea"

const ikuaiViteRoot = `function(e){return"/"+e}`
const ikuaiViteMounted = `function(e){return e.startsWith("static/")?"/p/ikuai/"+e:"/"+e}`

func ikuaiDashboardAsset(path string) (workspaceAsset, bool) {
	const base = "/p/ikuai"
	switch path {
	case ikuaiWorkspacePath:
		edits := mountedPathEdits(base, mountedPathLiteral{"/Action/call", 28}, mountedPathLiteral{"/Action/message", 3})
		// Keep the vendor WebSocket scheme and current authority. Only move
		// its observed path behind the existing authenticated device mount.
		edits = append(edits, workspaceAssetEdit{
			`${window.location.host}/Action/rtcollect/websocket`,
			`${window.location.host}/p/ikuai/Action/rtcollect/websocket`, 1,
		})
		return workspaceAsset{path, ikuaiWorkspaceSHA, "js", edits}, true
	case ikuaiOverviewPath:
		edits := mountedPathEdits(base, mountedPathLiteral{"/Action/call", 41}, mountedPathLiteral{"/static/images/defaultMachine-BGiu1XaM.png", 1})
		return workspaceAsset{path, ikuaiOverviewSHA, "js", edits}, true
	case ikuaiLineMonitoringPath:
		// The original read queries use the HomeHub root rather than the
		// authenticated iKuai mount. Keep the separate clear-statistics action
		// and all other request types untouched.
		const iface = `M("/Action/call",{func_name:"monitor_iface",action:"show"`
		const ipv6 = `M("/Action/call",{func_name:"ipv6_stream",action:"show"`
		return workspaceAsset{path, ikuaiLineMonitoringSHA, "js", []workspaceAssetEdit{
			{iface, `M("/p/ikuai/Action/call",{func_name:"monitor_iface",action:"show"`, 4},
			{ipv6, `M("/p/ikuai/Action/call",{func_name:"ipv6_stream",action:"show"`, 1},
		}}, true
	case ikuaiTerminalReadPath:
		// The IPv4 terminal workspace uses the shared vendor helper for its
		// online/offline list, remote-address summary and vendor lookup.
		// Keep the list mount conditional on monitor_lanip: other callers,
		// modifications, deletes and exports retain their original paths.
		const list = `r=(a,n,o)=>l("/Action/call",{func_name:a,action:"show",param:i({TYPE:""+(1===n?"data,total":"offline,offline_total")},o)})`
		const summary = `u=()=>l("/Action/call",{func_name:"monitor_lanip",action:"show",param:{TYPE:"remote_addr"}})`
		const mountedList = `r=(a,n,o)=>l(a==="monitor_lanip"?"/p/ikuai/Action/call":"/Action/call",{func_name:a,action:"show",param:i({TYPE:""+(1===n?"data,total":"offline,offline_total")},o)})`
		const mountedSummary = `u=()=>l("/p/ikuai/Action/call",{func_name:"monitor_lanip",action:"show",param:{TYPE:"remote_addr"}})`
		return workspaceAsset{path, ikuaiTerminalReadSHA, "js", []workspaceAssetEdit{
			{list, mountedList, 1},
			{summary, mountedSummary, 1},
			{`"/json/vendor.json"`, `"/p/ikuai/json/vendor.json"`, 2},
		}}, true
	case ikuaiIPv4PagePath:
		// This firmware sends the incomplete brand key "1_" for some
		// devices. Let its own image component display its existing
		// defaultSrc for this exact missing icon, without changing valid URLs.
		edits := make([]workspaceAssetEdit, 0, 4)
		for _, field := range []string{"l.device_icon", "t.vendor_icon", "e.device_icon"} {
			url := "`${O}/images/brand/${" + field + "}.png`"
			edits = append(edits, workspaceAssetEdit{
				field + "?" + url,
				field + "&&" + field + `!=="1_"?` + url, 1,
			})
		}
		edits = append(edits, workspaceAssetEdit{
			`C("/Action/call/associationalWord",{keyword:e})`,
			`C("/p/ikuai/Action/call/associationalWord",{keyword:e})`, 1,
		})
		return workspaceAsset{path, ikuaiIPv4PageSHA, "js", edits}, true
	default:
		return workspaceAsset{}, false
	}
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
	if resp.Request == nil || resp.Request.URL == nil || resp.Request.URL.RawPath != "" || resp.Request.Method != http.MethodGet || resp.Request.URL.Path != ikuaiKnownLoginAsset ||
		resp.StatusCode != http.StatusOK || resp.Body == nil || resp.ContentLength > maxIKuaiLoginJS ||
		noTransform(resp.Header) || resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Content-Disposition") != "" ||
		resp.Header.Get("Content-Range") != "" {
		return nil
	}
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || (mt != "text/javascript" && mt != "application/javascript") {
		return nil
	}
	body := resp.Body
	b, err := io.ReadAll(io.LimitReader(body, maxIKuaiLoginJS+1))
	if err != nil {
		return err
	}
	if len(b) > maxIKuaiLoginJS {
		resp.Body = preservedProxyBody{io.MultiReader(bytes.NewReader(b), body), body}
		return nil
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != expected {
		resp.Body = preservedProxyBody{bytes.NewReader(b), body}
		return nil
	}
	next := b
	// Vite resolves lazy CSS and module preloads from the origin root by
	// default. Only its own static dependencies belong under the device.
	if bytes.Count(b, []byte(ikuaiViteRoot)) == 1 {
		next = bytes.Replace(next, []byte(ikuaiViteRoot), []byte(ikuaiViteMounted), 1)
	}
	for _, p := range []string{"/Action/login", "/Action/call", "/Action/upload", "/json/protocols_appid_cn.json"} {
		next = bytes.ReplaceAll(next, []byte(`"`+p+`"`), []byte(`"/p/ikuai`+p+`"`))
	}
	// The authenticated workspace builds its visible navigation from this
	// native menu response. Keep credentials and device-side access rules.
	const menuFetch = `oe.get("/json/menu.json",{withCredentials:!0})`
	if bytes.Count(b, []byte(menuFetch)) == 1 {
		next = bytes.Replace(next, []byte(menuFetch), []byte(`oe.get("/p/ikuai/json/menu.json",{withCredentials:!0})`), 1)
	}
	const firstFetch = `oe.get("/static/js/first.json",{withCredentials:!0})`
	if bytes.Count(b, []byte(firstFetch)) == 1 {
		next = bytes.Replace(next, []byte(firstFetch), []byte(`oe.get("/p/ikuai/static/js/first.json",{withCredentials:!0})`), 1)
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
	resp.Body = preservedProxyBody{bytes.NewReader(next), body}
	if bytes.Equal(b, next) {
		return nil
	}
	resp.ContentLength = int64(len(next))
	resp.TransferEncoding = nil
	for _, h := range []string{"Transfer-Encoding", "ETag", "Content-MD5", "Digest", "Content-Digest", "Repr-Digest", "Last-Modified", "Accept-Ranges"} {
		resp.Header.Del(h)
	}
	resp.Header.Set("Content-Length", strconv.Itoa(len(next)))
	resp.Header.Set("Cache-Control", "no-store")
	return nil
}
