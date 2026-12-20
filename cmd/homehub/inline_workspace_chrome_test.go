package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestExperimentalFixedHomePageInChrome(t *testing.T) {
	executable := os.Getenv("HOMEHUB_TEST_CHROMIUM")
	if executable == "" {
		t.Skip("isolated Chrome executable not configured")
	}
	home, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	var lock sync.Mutex
	requests := map[string]int{}
	connected := map[string]int{}
	disconnected := map[string]int{}
	slowArrived := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/p/nas/socket" || r.URL.Path == "/p/openwrt/socket" || r.URL.Path == "/p/ikuai/socket" {
			key := r.URL.Path
			websocket.Handler(func(ws *websocket.Conn) {
				lock.Lock()
				connected[key]++
				lock.Unlock()
				var value string
				_ = websocket.Message.Receive(ws, &value)
				lock.Lock()
				disconnected[key]++
				lock.Unlock()
			}).ServeHTTP(w, r)
			return
		}
		switch r.URL.Path {
		case "/hub":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(home)
		case "/api/config":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"services":[{"id":"nas","name":"NAS","mode":"adapt","url":"http://192.168.2.5:5000/"},{"id":"openwrt","name":"OpenWrt","mode":"adapt","url":"http://192.168.2.2/"},{"id":"ikuai","name":"iKuai","mode":"adapt","url":"https://192.168.2.1/"}],"version":"fixture","lan_entry":true,"adaptive_proxy_status":"lan_http_ready","device_top_nav":{"inline_workspace":true,"origin_ready":true,"workspaces":["nas","openwrt","ikuai"]}}`)
		case "/p/nas/", "/p/openwrt/", "/p/ikuai/":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
			id := strings.Split(r.URL.Path, "/")[2]
			fmt.Fprintf(w, `<title>%s</title><p id="device">%s</p><script>window.liveSocket=new WebSocket(location.origin.replace('http','ws')+location.pathname+'socket');setInterval(()=>fetch('poll'),70);</script>`, id, id)
		case "/p/nas/poll", "/p/openwrt/poll", "/p/ikuai/poll", "/p/nas/slow", "/p/openwrt/slow":
			lock.Lock()
			requests[r.URL.Path]++
			lock.Unlock()
			if strings.HasSuffix(r.URL.Path, "/slow") {
				select {
				case slowArrived <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-r.Context().Done():
				case <-time.After(4 * time.Second):
				}
			}
			w.WriteHeader(204)
		default:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "[]")
		}
	}))
	// Close sockets (there may be a deliberately held request), then close listener.
	defer func() { srv.CloseClientConnections(); srv.Close() }()
	profile := t.TempDir()
	c := exec.Command(executable, "--headless=new", "--disable-gpu", "--disable-background-networking", "--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows", "--disable-component-update", "--no-first-run", "--no-default-browser-check", "--no-proxy-server", "--remote-debugging-port=0", "--remote-allow-origins=http://127.0.0.1", "--user-data-dir="+profile, "about:blank")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	var addr string
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(45 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil {
			x := strings.Split(string(b), "\n")[0]
			if _, err := strconv.Atoi(x); err == nil {
				addr = "http://127.0.0.1:" + x
				break
			}
		}
	}
	if addr == "" {
		t.Fatal("isolated Chrome did not start")
	}
	makeTab := func() *websocket.Conn {
		req, _ := http.NewRequest("PUT", addr+"/json/new?about:blank", nil)
		hc := &http.Client{Timeout: 4 * time.Second}
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var d struct{ WebSocketDebuggerURL string }
		if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
			resp.Body.Close()
			t.Fatal(err)
		}
		resp.Body.Close()
		ws, err := websocket.Dial(d.WebSocketDebuggerURL, "", "http://127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		return ws
	}
	seq := 0
	call := func(ws *websocket.Conn, name string, args any) json.RawMessage {
		seq++
		id := seq
		ws.SetDeadline(time.Now().Add(4 * time.Second))
		if err := websocket.JSON.Send(ws, map[string]any{"id": id, "method": name, "params": args}); err != nil {
			t.Fatal(err)
		}
		for {
			var r struct {
				ID            int
				Result, Error json.RawMessage
			}
			if err := websocket.JSON.Receive(ws, &r); err != nil {
				t.Fatal(err)
			}
			if r.ID == id {
				if len(r.Error) != 0 {
					t.Fatalf("%s: %s", name, r.Error)
				}
				return r.Result
			}
		}
	}
	evaluate := func(ws *websocket.Conn, expr string) string {
		r := call(ws, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true})
		var d struct {
			Result           struct{ Value string }
			ExceptionDetails json.RawMessage
		}
		if err := json.Unmarshal(r, &d); err != nil || len(d.ExceptionDetails) > 0 {
			t.Fatalf("JS failed: %s", r)
		}
		return d.Result.Value
	}
	wait := func(ws *websocket.Conn, expr, want string) {
		var got string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(60 * time.Millisecond) {
			got = evaluate(ws, expr)
			if got == want {
				return
			}
		}
		t.Fatalf("%s = %q, want %q", expr, got, want)
	}
	click := func(ws *websocket.Conn, id string) {
		if id == "" {
			evaluate(ws, `document.querySelector('#hubHome').click(); 'clicked'`)
			return
		}
		evaluate(ws, `document.querySelector('#tabs button[data-id="`+id+`"]').click(); 'clicked'`)
	}
	state := `(()=>{const f=document.querySelector('#workspace iframe');return [location.pathname,document.querySelectorAll('#workspace iframe').length,f?.contentDocument?.getElementById('device')?.textContent??''].join(':')})()`
	a, b := makeTab(), makeTab()
	for _, tab := range []*websocket.Conn{a, b} {
		call(tab, "Page.navigate", map[string]string{"url": srv.URL + "/hub"})
		wait(tab, `String(!!document.querySelector('#tabs button[data-id="nas"]'))`, "true")
	}
	click(a, "nas")
	wait(a, state, "/hub:1:nas")
	click(b, "nas")
	wait(b, state, "/hub:1:nas")
	waitTraffic := func(fn func() bool, message string) {
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(75 * time.Millisecond) {
			lock.Lock()
			ready := fn()
			lock.Unlock()
			if ready {
				return
			}
		}
		t.Fatal(message)
	}
	waitTraffic(func() bool { return requests["/p/nas/poll"] > 0 && connected["/p/nas/socket"] == 2 }, "both NAS frames should open their own connection")
	evaluate(a, `window.oldFrame=document.querySelector('#workspace iframe');oldFrame.contentWindow.fetch('slow').catch(()=>{}); 'started'`)
	select {
	case <-slowArrived:
	case <-time.After(2 * time.Second):
		t.Fatal("old request did not reach NAS fixture")
	}
	click(a, "openwrt")
	wait(a, state, "/hub:1:openwrt")
	wait(b, state, "/hub:1:nas")
	wait(a, `String(!oldFrame.isConnected && oldFrame.contentWindow===null)`, "true")
	waitTraffic(func() bool {
		return disconnected["/p/nas/socket"] == 1 && connected["/p/openwrt/socket"] == 1 && requests["/p/openwrt/poll"] > 1
	}, "switch should close only the old NAS socket and OpenWrt should poll")
	click(b, "")
	wait(b, state, "/hub:0:")
	waitTraffic(func() bool { return disconnected["/p/nas/socket"] == 2 }, "overview should close the second NAS socket")
	// After the final NAS frame is removed, its polling stops; OpenWrt continues.
	time.Sleep(240 * time.Millisecond)
	lock.Lock()
	nas0, ow0 := requests["/p/nas/poll"], requests["/p/openwrt/poll"]
	lock.Unlock()
	time.Sleep(360 * time.Millisecond)
	lock.Lock()
	nas1, ow1 := requests["/p/nas/poll"], requests["/p/openwrt/poll"]
	old, new := requests["/p/nas/slow"], requests["/p/openwrt/slow"]
	lock.Unlock()
	if nas0 == 0 || nas0 != nas1 || ow1 <= ow0 || old != 1 || new != 0 {
		t.Fatalf("unexpected device traffic: NAS %d→%d, OpenWrt %d→%d, delayed NAS/OpenWrt %d/%d", nas0, nas1, ow0, ow1, old, new)
	}
	click(a, "ikuai")
	wait(a, state, "/hub:1:ikuai")
	wait(b, state, "/hub:0:")
	waitTraffic(func() bool {
		return disconnected["/p/openwrt/socket"] == 1 && connected["/p/ikuai/socket"] == 1 && requests["/p/ikuai/poll"] > 1
	}, "third inline device should keep homepage, close OpenWrt and start its own socket/poll")
	click(a, "")
	wait(a, state, "/hub:0:")
	waitTraffic(func() bool { return disconnected["/p/ikuai/socket"] == 1 }, "overview should close the iKuai fixture")
	t.Log("two browser tabs, three in-page devices, one live frame each, old polling and sockets stop, and overview releases active frame")
}
