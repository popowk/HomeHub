package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

const maxWorkspaceAsset = 192 * 1024
const maxVerifiedJSAsset = 1100 * 1024

// Exact, reviewed path literals in a digest-locked response. A recipe is
// only available after the proxy has selected its registered device; this
// does not create any root route or interpret Referer to pick an upstream.
type mountedPathLiteral struct {
	path  string
	count int
}

func mountedPathEdits(mount string, literals ...mountedPathLiteral) []workspaceAssetEdit {
	edits := make([]workspaceAssetEdit, 0, len(literals))
	for _, lp := range literals {
		edits = append(edits, workspaceAssetEdit{
			strconv.Quote(lp.path), strconv.Quote(mount + lp.path), lp.count,
		})
	}
	return edits
}

type workspaceAssetEdit struct {
	before, after string
	count         int
}

type workspaceAsset struct {
	path, digest, mime string
	edits              []workspaceAssetEdit
}

const luciQuickstartPath = "/luci-static/quickstart/index.js"
const luciQuickstartDigest = "264e4b667fbe7f033b02ec936d70e63fef7bc22f35a24a42ca945116db5614b4"

// Apply a mount to a narrowly verified runtime URL from a vendor bundle.
// Only a whole-path match is eligible; external, already mounted and other
// vendor URLs keep their original value. Called inside an exact SHA recipe.
func mountedRuntimeURL(mount, expr, pathRE string) string {
	return `(function(u){return typeof u==="string"&&` + pathRE + `.test(u)?` + strconv.Quote(mount) + `+u:u})(` + expr + `)`
}

func luCITranslationEdit(mount, app string) workspaceAssetEdit {
	return workspaceAssetEdit{`url:window.vue_lang_data`, `url:` + mountedRuntimeURL(mount, "window.vue_lang_data", `/^[/]luci-static[/]`+app+`[/]i18n[/][a-z0-9_-]+[.]json(?:[?][^#]*)?$/i`), 1}
}

func luciQuickstartAsset(mount string) workspaceAsset {
	edits := mountedPathEdits(mount,
		mountedPathLiteral{"/cgi-bin/luci/istore", 1},
		mountedPathLiteral{"/cgi-bin/luci/admin", 1},
	)
	const router = `window.vue_base||"/cgi-bin/luci/admin/quickstart"`
	edits = append(edits, luCITranslationEdit(mount, "quickstart"), workspaceAssetEdit{router, mountedRuntimeURL(mount, router, `/^[/]cgi-bin[/]luci[/]admin[/]quickstart[/]?$/`), 1})
	return workspaceAsset{luciQuickstartPath, luciQuickstartDigest, "js", edits}
}

const luciStorePath = "/luci-static/istore/index.js"
const luciStoreDigest = "8ad98aa390bdd407a00a043a1629518be7fd00086ee567c14132be62fba51c61"

func luciStoreAsset(mount string) workspaceAsset {
	edits := mountedPathEdits(mount,
		mountedPathLiteral{"/cgi-bin/luci/admin/store/installed", 1},
		mountedPathLiteral{"/cgi-bin/luci/admin/store/check_self_upgrade", 1},
	)
	edits = append(edits, workspaceAssetEdit{"`/luci-static/resources/app-icons/${w}.png`", "`" + mount + "/luci-static/resources/app-icons/${w}.png`", 2}, luCITranslationEdit(mount, "istore"), workspaceAssetEdit{`it=()=>window.vue_base`, `it=()=>` + mountedRuntimeURL(mount, "window.vue_base", `/^[/]cgi-bin[/]luci[/]admin[/]services[/]store[/]pages[/]?$/`), 1})
	return workspaceAsset{luciStorePath, luciStoreDigest, "js", edits}
}

const luciBootstrapPath = "/luci-static/resources/luci.js"
const luciBootstrapDigest = "7c7aeca5421c026d28ce83e9a142c6625f910cc9ae968b99b08695ee0b880755"
const dsmWidgetCSSPath = "/webman/modules/Widgets/style.css"
const dsmWidgetCSSDigest = "f46245d79f4a6f61e22846c5c9017801ea125b208acf1c31707ff6d406218d6d"
const dsmEnginePath = "/synoSDSjslib/dist/sds.bundle.js"
const dsmEngineDigest = "fcd07eb145c89175fa4eb9aae3a53a2f8157ef388562ee4e6bf0d49a3e5ac1af"

const (
	luciPassWallRoot        = "/cgi-bin/luci/admin/services/passwall/"
	luciPassWallURLTestPath = luciPassWallRoot + "urltest_node"
	luciPassWallConnectPath = luciPassWallRoot + "connect_status"
)

// The installed LuCI bootstrap gives legacy XHR.get the device's bare
// route. Keep the existing status checks and the configured-node URL test
// within this device's authenticated path. For the homepage test, only the
// exact built-in type/URL pairs from upstream and the installed fork qualify.
// The browser forwards the original query values unchanged.
// This adds no proxy alias, methods, targets, or server-side permissions.
func luciPassWallGETRewrite() string {
	const paths = `/^[/]cgi-bin[/]luci[/]admin[/]services[/]passwall[/](?:index_status|socks_status)(?:[?][^#\r\n]*)?$/`
	return `
if(String((options&&options.method)||"GET").toUpperCase()==="GET"){
 const q=options&&options.query;
 if(url===` + strconv.Quote(luciPassWallConnectPath) + `){
  const builtIn=new Map([
   ["aliyun",["https://www.aliyun.com/","https://www.aliyun.com/favicon.ico"]],
   ["google",["https://www.google.com/generate_204"]],
   ["github",["https://github.com/","https://github.com/favicon.ico"]],
   ["youtube",["https://www.youtube.com/generate_204"]]
  ]);
  if(q&&typeof q==="object"&&Object.keys(q).sort().join(",")==="type,url"&&
     typeof q.url==="string"&&builtIn.get(q.type)?.includes(q.url))url="/p/openwrt"+url;
 }else if(url===` + strconv.Quote(luciPassWallURLTestPath) + `){
  if(q&&typeof q==="object"&&Object.keys(q).join(",")==="id"&&
     typeof q.id==="string"&&q.id.length>=1&&q.id.length<=64&&!/[^A-Za-z0-9_]/.test(q.id))url="/p/openwrt"+url;
 }else url=` + mountedRuntimeURL("/p/openwrt", "url", paths) + `;
}`
}

func luciWorkspaceAsset() workspaceAsset {
	const init = "setenv.cgi_base=setenv.scriptname.replace"
	const cache = "rpcBaseURL=Session.getLocalData('rpcBaseURL');"
	const store = "Session.setLocalData('rpcBaseURL',url);"
	return workspaceAsset{luciBootstrapPath, luciBootstrapDigest, "js", []workspaceAssetEdit{
		{`request(target,options){return Promise.resolve(target).then(url=>{const state=`, `request(target,options){return Promise.resolve(target).then(url=>{` + luciPassWallGETRewrite() + `const state=`, 1},
		{init, `{
const paths={scriptname:"/cgi-bin/luci",ubuspath:"/ubus",resource:"/luci-static/resources",media:"/luci-static/vantage"};
for(const k of Object.keys(paths)){
 const v=setenv[k], p=paths[k];
 if(v===p||v===p+"/")setenv[k]="/p/openwrt"+(k==="scriptname"?p:v);
}
}` + init, 1},
		{cache, `{
const saved=Session.getLocalData("homehub-openwrt-rpc:v1");
if(typeof saved==="string"&&saved.startsWith("/p/openwrt/")&&(saved===env.ubuspath||saved===this.url('admin/ubus')))rpcBaseURL=saved;
}`, 1},
		{store, `Session.setLocalData("homehub-openwrt-rpc:v1",url);`, 1},
	}}
}

func dsmWidgetAsset() workspaceAsset {
	return workspaceAsset{dsmWidgetCSSPath, dsmWidgetCSSDigest, "text/css", []workspaceAssetEdit{
		{"url(/webman/modules/Widgets/assets/", "url(assets/", 42},
	}}
}

func dsmEngineAsset() workspaceAsset {
	// Vendor g(t) yields "/" normally or the current pathname in standalone
	// mode. Preserve standalone subpaths, Origin and native SynoToken query.
	const before = `path:g(t)+"/synoscgi.sock/socket.io"`
	const after = `path:(function(p){return p==="/p/nas"||p.startsWith("/p/nas/")?p.replace(/[/]+$/,""):"/p/nas"})(g(t))+"/synoscgi.sock/socket.io"`
	return workspaceAsset{dsmEnginePath, dsmEngineDigest, "js", []workspaceAssetEdit{{before, after, 1}}}
}

// These exact vendor script revisions were inspected on the selected LAN
// devices. Remap their own URLs, not arbitrary scripts, RPC methods, or
// security policies. Undeclared workspace devices and unknown revisions stay
// unchanged. The browser continues through the authenticated /p/<id>/ route.
func (a *App) adaptVerifiedWorkspaceAsset(resp *http.Response, s Service, base string) error {
	if resp.Request == nil || resp.Request.URL == nil || base != "/p/"+s.ID || !a.workspaceProfile(s) {
		return nil
	}
	switch s.ID {
	case "openwrt":
		switch resp.Request.URL.Path {
		case luciQuickstartPath:
			return adaptWorkspaceAssetWithLimit(resp, luciQuickstartAsset(base), maxVerifiedJSAsset)
		case luciStorePath:
			return adaptWorkspaceAsset(resp, luciStoreAsset(base))
		case luciBootstrapPath:
			return adaptWorkspaceAsset(resp, luciWorkspaceAsset())
		}
	case "nas":
		switch resp.Request.URL.Path {
		case dsmWidgetCSSPath:
			return adaptWorkspaceAsset(resp, dsmWidgetAsset())
		case dsmEnginePath:
			return adaptWorkspaceAsset(resp, dsmEngineAsset())
		}
	}
	return nil
}

func adaptWorkspaceAsset(resp *http.Response, asset workspaceAsset) error {
	return adaptWorkspaceAssetWithLimit(resp, asset, maxWorkspaceAsset)
}

func adaptWorkspaceAssetWithLimit(resp *http.Response, asset workspaceAsset, limit int64) error {
	if resp.Request == nil || resp.Request.URL == nil || resp.Request.Method != http.MethodGet ||
		resp.Request.URL.Path != asset.path || resp.Request.URL.RawPath != "" ||
		resp.StatusCode != http.StatusOK || resp.Body == nil || resp.ContentLength > limit ||
		noTransform(resp.Header) || resp.Header.Get("Content-Encoding") != "" ||
		resp.Header.Get("Content-Disposition") != "" || resp.Header.Get("Content-Range") != "" {
		return nil
	}
	mt, params, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || (asset.mime == "js" && mt != "text/javascript" && mt != "application/javascript") || (asset.mime != "js" && mt != asset.mime) {
		return nil
	}
	switch strings.ToLower(params["charset"]) {
	case "", "utf-8", "utf8", "us-ascii":
	default:
		return nil
	}
	body := resp.Body
	b, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > limit {
		resp.Body = preservedProxyBody{io.MultiReader(bytes.NewReader(b), body), body}
		return nil
	}
	resp.Body = preservedProxyBody{bytes.NewReader(b), body}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != asset.digest {
		return nil
	}
	for _, edit := range asset.edits {
		if bytes.Count(b, []byte(edit.before)) != edit.count {
			return nil
		}
	}
	next := b
	for _, edit := range asset.edits {
		next = bytes.Replace(next, []byte(edit.before), []byte(edit.after), edit.count)
	}
	resp.Body = preservedProxyBody{bytes.NewReader(next), body}
	resp.ContentLength = int64(len(next))
	resp.TransferEncoding = nil
	resp.Header.Set("Content-Length", strconv.Itoa(len(next)))
	for _, h := range []string{"Transfer-Encoding", "ETag", "Digest", "Content-Digest", "Repr-Digest", "Content-MD5", "Last-Modified", "Accept-Ranges"} {
		resp.Header.Del(h)
	}
	resp.Header.Set("Cache-Control", "no-store")
	return nil
}
