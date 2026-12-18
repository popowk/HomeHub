package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func passWallTestNode(t *testing.T) string {
	t.Helper()
	if node := os.Getenv("HOMEHUB_TEST_NODE"); node != "" {
		return node
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("set HOMEHUB_TEST_NODE to test LuCI requests")
	}
	return node
}

func TestLuCIPassWallGETRewrite(t *testing.T) {
	node := passWallTestNode(t)
	asset := luciWorkspaceAsset()
	hook := luciPassWallGETRewrite()
	if !strings.Contains(asset.edits[0].after, hook) {
		t.Fatal("tested compatibility code is not attached to LuCI")
	}
	const mount = "/p/openwrt"
	u, c := luciPassWallURLTestPath, luciPassWallConnectPath
	fixed := map[string]string{"type": "github", "url": "https://github.com/"}
	nodeQuery := map[string]string{"id": "fixture_01"}
	type check struct {
		Method, Path, Want string
		Query              any
	}
	tests := []check{
		{"", u, mount + u, nodeQuery},
		{"get", u, mount + u, nodeQuery},
		{"GET", u, u, nil},
		{"GET", u, u, map[string]string{"id": ""}},
		{"GET", u, u, map[string]string{"id": strings.Repeat("a", 65)}},
		{"GET", u, u, map[string]string{"id": "invalid.id"}},
		{"GET", u, u, map[string]string{"id": "invalid\n"}},
		{"GET", u, u, map[string]string{"id": "fixture", "extra": "fixture"}},
		{"GET", u + "?id=fixture", u + "?id=fixture", nodeQuery},
		{"GET", luciPassWallRoot + "index_status", mount + luciPassWallRoot + "index_status", nil},
		{"GET", luciPassWallRoot + "socks_status", mount + luciPassWallRoot + "socks_status", nil},
		{"HEAD", u, u, nodeQuery},
		{"POST", u, u, nodeQuery},
		{"PATCH", u, u, nil},
		{"GET", mount + u, mount + u, nil},
		{"GET", u + "extra", u + "extra", nil},
		{"GET", u + "/next", u + "/next", nil},
		{"GET", u + "#fragment", u + "#fragment", nil},
		{"GET", "https://outside.invalid" + u, "https://outside.invalid" + u, nil},
		{"GET", "/api/config", "/api/config", nil},
		{"GET", luciPassWallRoot + "ping_node", luciPassWallRoot + "ping_node", nil},
		{"GET", luciPassWallRoot + "node_config", luciPassWallRoot + "node_config", nil},
		{"GET", c, mount + c, fixed},
		{"GET", c, mount + c, map[string]string{"type": "aliyun", "url": "https://www.aliyun.com/favicon.ico"}},
		{"GET", c, mount + c, map[string]string{"type": "github", "url": "https://github.com/favicon.ico"}},
		{"GET", c, c, map[string]string{"type": "github", "url": "https://www.aliyun.com/favicon.ico"}},
		{"GET", c, c, map[string]string{"type": "github", "url": "https://github.com/favicon.ico?extra=fixture"}},
		{"GET", c, c, map[string]string{"type": "aliyun", "url": "https://www.aliyun.com/other"}},
		{"POST", c, c, map[string]string{"type": "aliyun", "url": "https://www.aliyun.com/favicon.ico"}},
		{"GET", c, mount + c, map[string]string{"type": "google", "url": "https://www.google.com/generate_204"}},
		{"GET", c, mount + c, map[string]string{"type": "aliyun", "url": "https://www.aliyun.com/"}},
		{"GET", c, mount + c, map[string]string{"type": "youtube", "url": "https://www.youtube.com/generate_204"}},
		{"GET", c, c, nil},
		{"GET", c, c, map[string]string{"type": "github", "url": "https://outside.invalid/"}},
		{"GET", c, c, map[string]string{"type": "github", "url": "https://github.com/", "extra": "fixture"}},
		{"GET", c, c, map[string]string{"type": "not-a-tile", "url": "https://github.com/"}},
		{"GET", c + "?type=github", c + "?type=github", fixed},
		{"GET", c + "/next", c + "/next", fixed},
		{"GET", mount + c, mount + c, fixed},
		{"GET", "https://outside.invalid" + c, "https://outside.invalid" + c, fixed},
		{"POST", c, c, fixed},
	}
	js := `const {strictEqual}=require("node:assert");
const checks=JSON.parse(require("node:fs").readFileSync(0,"utf8"));
for(const {Method: method,Path:path,Want:want,Query:query} of checks){
 const options={method,query};
 const before=JSON.stringify(options);
 let url=path;
` + hook + `
 strictEqual(url,want,method+" "+path);
 strictEqual(JSON.stringify(options),before);
}`
	input, _ := json.Marshal(tests)
	cmd := exec.Command(node, "-e", js)
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("scoped PassWall runtime URLs: %v\n%s", err, out)
	}
}

func TestPassWallLatencyPathsDoNotAddBareRouteOrSkipHomeHubAuth(t *testing.T) {
	_, request := workspaceFixture(t)
	for _, path := range []string{luciPassWallURLTestPath, luciPassWallConnectPath} {
		if response := request(http.MethodGet, path, true); response.Code != http.StatusNotFound {
			t.Fatalf("bare %s: got %d, want 404", path, response.Code)
		}
		if response := request(http.MethodGet, "/p/openwrt"+path, false); response.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s: got %d, want 401", path, response.Code)
		}
		if escapedServiceRouteClass("openwrt", path) != "device_latency" ||
			escapedServiceRouteClass("other", path) != "other" ||
			escapedServiceRouteClass("openwrt", path+"/extra") != "other" {
			t.Fatalf("unexpected path-escape category for %s", path)
		}
	}
}

// Exercise the observed, SHA-checked LuCI XHR.get in a mock browser. The
// fixture returns synthetic statuses and latency values; it cannot contact
// a router, remote service, or configured node.
func TestObservedLuCIPassWallLatencyCallbacks(t *testing.T) {
	dir := os.Getenv("HOMEHUB_TEST_PUBLIC_VENDOR_ASSETS")
	if dir == "" {
		t.Skip("set HOMEHUB_TEST_PUBLIC_VENDOR_ASSETS for the observed public LuCI bundle")
	}
	node := passWallTestNode(t)
	a := luciWorkspaceAsset()
	raw, err := os.ReadFile(filepath.Join(dir, "luci.js"))
	if err != nil {
		t.Fatal(err)
	}
	adapted := applyWorkspaceAsset(t, a, workspaceResponse(a.path, "application/javascript", raw))
	if bytes.Equal(raw, adapted) {
		t.Fatal("the pinned asset failed to adapt")
	}
	for _, fixture := range []struct {
		name   string
		script []byte
	}{
		{"baseline-404", raw},
		{"patched-results", adapted},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			cmd := exec.Command(node, "-e", passWallLatencyMock, fixture.name)
			cmd.Stdin = bytes.NewReader(fixture.script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("mock PassWall callback: %v\n%s", err, out)
			}
		})
	}
}

const passWallLatencyMock = `
const assert=require("node:assert/strict"), vm=require("node:vm");
const raw=require("node:fs").readFileSync(0,"utf8");
const baseline=process.argv[1]==="baseline-404";
const root="/cgi-bin/luci/admin/services/passwall/";
const mount="/p/openwrt", got=[];
const location={protocol:"https:",host:"fixture.test"};
const installedTiles=[
 ["aliyun","https://www.aliyun.com/favicon.ico"],
 ["github","https://github.com/favicon.ico"],
 ["google","https://www.google.com/generate_204"],
 ["youtube","https://www.youtube.com/generate_204"]
];
class FixtureXHR {
 open(method, url) { this.method=method; this.target=new URL(url); }
 getAllResponseHeaders(){ return "Content-Type: "+(this.status===200?"application/json":"text/plain")+"\r\n"; }
 send(content) {
   assert.equal(content,null);
   const key=this.target.pathname, params=this.target.searchParams;
   assert.equal(this.target.origin,"https://fixture.test");
   got.push({ method:this.method, key });
   if(key===mount+root+"connect_status"){
     assert.deepEqual([params.get("type"),params.get("url")],installedTiles[got.length-1]);
     this.responseText=JSON.stringify({ ping_type:"curl", use_time:"31.5" });
   }else if(key===mount+root+"urltest_node"){
     assert.ok(["fixture","fixture_timeout"].includes(params.get("id")));
     this.responseText=params.get("id")==="fixture"?'{"use_time":"54.9"}':"{}";
   }
   this.status=this.responseText===undefined?404:200;
   this.statusText=this.status===200?"OK":"Not Found";
   this.readyState=4;
   this.responseURL=this.target.href;
   queueMicrotask(()=>this.onreadystatechange());
 }
}
const ctx=vm.createContext({document:{},location,window:{},DOMParser:class {},XMLHttpRequest:FixtureXHR,Blob});
vm.runInContext('String.prototype.format=function(...v){let i=0;return this.replace(/%s/g,()=>String(v[i++]));};',ctx);
vm.runInContext(raw,ctx);
const xhr=ctx.window.XHR;
async function run(){
  let tiles=[], node="检测中", timed="检测中";
  for(const [type,url] of installedTiles){
    let tile="检测中";
    await xhr.get(root+"connect_status",{type,url},(x,rv)=>{
      if(baseline){ assert.equal(x.status,404);assert.equal(rv,null);return; }
      assert.equal(x.status,200);
      tile=rv.ping_type==="curl"?rv.use_time+" ms":"检测失败";
    });
    tiles.push(tile);
  }
  await xhr.get(root+"urltest_node",{id:"fixture"},(x,rv)=>{
    if(baseline){ assert.equal(x.status,404);assert.equal(rv,null);return; }
    assert.equal(x.status,200);
    node=rv.use_time?parseInt(rv.use_time,10)+" ms":"超时";
  });
  await xhr.get(root+"urltest_node",{id:"fixture_timeout"},(x,rv)=>{
    if(baseline){ assert.equal(x.status,404);assert.equal(rv,null);return; }
    assert.equal(x.status,200);
    timed=rv.use_time?parseInt(rv.use_time,10)+" ms":"超时";
  });
  assert.deepEqual(tiles,installedTiles.map(()=>baseline?"检测中":"31.5 ms"));
  assert.deepEqual([node,timed],baseline?["检测中","检测中"]:["54 ms","超时"]);
  const endpoints=[...installedTiles.map(()=>"connect_status"),"urltest_node","urltest_node"];
  assert.deepEqual(got.map(row=>row.method),endpoints.map(()=>"GET"));
  assert.deepEqual(got.map(row=>row.key),endpoints.map(n=>(baseline?"":mount)+root+n));
}
run().catch(e=>{console.error(e);process.exitCode=1;});
`
