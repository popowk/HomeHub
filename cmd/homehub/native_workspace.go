package main

// Native workspace is hosted by the real authenticated HomeHub App. It is not
// registered on the other listener and does not own or replace portal cookies,
// credentials, settings, service records or the durable session store.
import (
	"bytes"
	"context"
	"crypto/hmac"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

//go:embed native_workspace.html
var nativePanelHTML string

//go:embed native_workspace.js
var nativePanelJS string

var isolatedIndex = strings.NewReplacer("<!--native-panel-->", nativePanelHTML, "/*native-panel*/", nativePanelJS).Replace(index)

const nativeWorkspacePath = "/api/native-workspace"
const nativeWorkspaceConfig = "native-workspace.json"

type nativeWorkspaceContextKey struct{}

type nativeWorkspaceDevice struct {
	kind, serviceID, url string
}
type nativeWorkspace struct {
	hub         *App
	origin, dir string
	portal      *nativePortal
	devices     map[string]nativeWorkspaceDevice
	free        sync.Once
}

func workspaceFrom(r *http.Request) *nativeWorkspace {
	nw, _ := r.Context().Value(nativeWorkspaceContextKey{}).(*nativeWorkspace)
	if nw == nil || !nw.hub.disableSharedProxy || nativeRequestOrigin(r) != nw.origin {
		return nil
	}
	return nw
}
func (nw *nativeWorkspace) handler(c nativeHTTPSConfig) http.Handler {
	return nw.hub.nativeHandlerFor(c, func(w http.ResponseWriter, r *http.Request) {
		nw.hub.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nativeWorkspaceContextKey{}, nw)))
	})
}
func (nw *nativeWorkspace) close() {
	nw.free.Do(func() {
		nw.portal.finish(false) // never revoke the durable HomeHub login on mode change/restart
		_ = os.RemoveAll(nw.dir)
	})
}

type nativeWorkspaceSelection struct{ id, url string }

type workspaceSpec struct {
	config, kind, ca string
	tlsOnly          bool
}

var nativeWorkspaceSpecs = []workspaceSpec{
	{"qbittorrent", "q", "qbittorrent-ca.pem", false}, {"jellyfin", "j", "jellyfin-ca.pem", false},
	{"openwrt", "openwrt", "openwrt-ca.pem", true}, {"peerbanhelper", "pbh", "peerbanhelper-ca.pem", true},
	{"dsm", "dsm", "dsm-ca.pem", true},
}

func decodeNativeWorkspaceAll(r io.Reader) (string, map[string]nativeWorkspaceSelection, error) {
	d := json.NewDecoder(r)
	var origin string
	got := make(map[string]nativeWorkspaceSelection)
	fields := map[string]func() error{"origin": laneString(d, &origin)}
	for _, spec := range nativeWorkspaceSpecs {
		fields[spec.config] = func() error {
			var v nativeWorkspaceSelection
			if e := laneObject(d, map[string]func() error{"id": laneString(d, &v.id), "url": laneString(d, &v.url)}); e != nil {
				return e
			}
			if !idRE.MatchString(v.id) || v.url == "" {
				return errors.New("invalid chosen device")
			}
			got[spec.kind] = v
			return nil
		}
	}
	bad := errors.New("native workspace: invalid device assignment")
	if e := laneObject(d, fields); e != nil || d.Decode(&struct{}{}) != io.EOF || origin == "" || len(got) == 0 {
		return "", nil, bad
	}
	selected := map[string]bool{}
	for _, v := range got {
		if selected[v.id] {
			return "", nil, bad
		}
		selected[v.id] = true
	}
	return origin, got, nil
}
func nativeWorkspaceBackend(s Service) (*nativeLaneTarget, error) {
	return nativeWorkspaceTarget("", s)
}
func nativeWorkspaceTarget(kind string, s Service) (*nativeLaneTarget, error) {
	bad := errors.New("native workspace: select a fixed literal-IP device root")
	u, e := url.Parse(s.URL)
	if e != nil || u.Opaque != "" || u.User != nil || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		strings.ContainsAny(s.URL, "?#\\\r\n\t") || u.Path != "" && u.Path != "/" && !(kind == "pbh" && u.Path == "/dashboard") {
		return nil, bad
	}
	ip, e := netip.ParseAddr(u.Hostname())
	if e != nil || ip.Zone() != "" || ip.Is4In6() {
		return nil, bad
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 || port != strconv.Itoa(n) {
		return nil, bad
	}
	addr := net.JoinHostPort(ip.String(), port)
	if u.Host != addr && u.Host != ip.String() && (!ip.Is6() || u.Host != "["+ip.String()+"]") {
		return nil, bad
	}
	switch u.Scheme {
	case "http":
		if ip.IsPrivate() {
			return &nativeLaneTarget{existingHTTPAddress: addr}, nil
		}
	case "https":
		if ip.IsPrivate() || ip.IsLoopback() {
			return &nativeLaneTarget{address: addr, name: ip.String()}, nil
		}
	}
	return nil, bad
}

// DATA is the existing operator-configured state directory, not a browser
// input. systemd StateDirectory + DynamicUser may represent it by a symlink.
// Open the resolved directory, require it to be private, and compare identity
// before reading fixed, symlink-rejected registration files through os.Root.
func nativeWorkspaceRoot(dir string) (*os.Root, error) {
	bad := errors.New("native workspace: use the service's private state directory")
	if !filepath.IsAbs(dir) || dir != filepath.Clean(dir) {
		return nil, bad
	}
	info, e := os.Stat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, bad
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, bad
	}
	actual, e := root.Stat(".")
	if e != nil || !os.SameFile(info, actual) || actual.Mode().Perm()&0077 != 0 {
		root.Close()
		return nil, bad
	}
	return root, nil
}

// Only explicit local opt-in is read. Ignore when globally allowing the shared
// proxy, because existing vendor pages running in the same origin could access
// the native pane. This switch grants no ability to edit the device from the web.
func (a *App) loadNativeWorkspace(c nativeHTTPSConfig) (*nativeWorkspace, error) {
	if !a.disableSharedProxy {
		return nil, nil
	}
	front, ok := laneAddr(c.Listen)
	if !ok {
		return nil, errors.New("native workspace: invalid HTTPS listen")
	}
	if _, ok := c.hostname(); !ok {
		return nil, errors.New("native workspace: invalid HTTPS origin")
	}
	data := filepath.Dir(a.file)
	// Missing opt-in is normal even when running with shared proxy disabled.
	if _, e := os.Lstat(filepath.Join(data, nativeWorkspaceConfig)); errors.Is(e, os.ErrNotExist) {
		return nil, nil
	} else if e != nil {
		return nil, errors.New("native workspace: unavailable config")
	}
	r, e := nativeWorkspaceRoot(data)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	b, e := nativeFile(r, nativeWorkspaceConfig, 4096, true)
	if e != nil {
		return nil, errors.New("native workspace: activation file must be private")
	}
	origin, selected, e := decodeNativeWorkspaceAll(bytes.NewReader(b))
	if e != nil {
		return nil, e
	}
	if origin != c.Origin {
		return nil, errors.New("native workspace: configured origin no longer matches")
	}
	a.mu.RLock()
	serviceList := append([]Service(nil), a.services...)
	a.mu.RUnlock()
	records := make(map[string]nativeWorkspaceDevice)
	boot := make(map[string]isolatedBoot)
	used := map[netip.AddrPort]bool{}
	for _, spec := range nativeWorkspaceSpecs {
		choice, ok := selected[spec.kind]
		if !ok {
			continue
		}
		var s Service
		for _, candidate := range serviceList {
			if candidate.ID == choice.id {
				s = candidate
				break
			}
		}
		if s.ID == "" || s.URL != choice.url {
			return nil, errors.New("native workspace: selected service ID or URL no longer matches")
		}
		target, e := nativeWorkspaceTarget(spec.kind, s)
		if e != nil {
			return nil, e
		}
		if spec.tlsOnly && target.existingHTTPAddress != "" {
			return nil, errors.New("native workspace: this device's authorization requires verified HTTPS")
		}
		reg, e := target.backend(r, front, spec.ca)
		if e != nil {
			return nil, e
		}
		if used[reg.addr] {
			return nil, errors.New("native workspace: two selected devices share the same address")
		}
		used[reg.addr] = true
		b := isolatedBoot{Address: reg.addr.String(), Name: reg.name, Plain: reg.plain != nil}
		if !b.Plain {
			b.Trust, e = nativeFile(r, spec.ca, 128<<10, false)
			if e != nil {
				return nil, errors.New("native workspace: unreadable registered CA")
			}
		}
		boot[spec.kind] = b
		records[s.ID] = nativeWorkspaceDevice{spec.kind, s.ID, s.URL}
	}
	if len(records) == 0 {
		return nil, errors.New("native workspace: no devices selected")
	}
	dir, e := os.MkdirTemp("/tmp", "hh-workspace-")
	if e != nil {
		return nil, errors.New("native workspace: private IPC directory unavailable")
	}
	p := &nativePortal{hub: a, origin: c.Origin, front: front, workers: map[string]*isolatedWorker{}, sessions: map[string]*nativePortalSession{}}
	nw := &nativeWorkspace{hub: a, origin: c.Origin, dir: dir, portal: p, devices: records}
	for _, spec := range nativeWorkspaceSpecs {
		kind := spec.kind
		data, ok := boot[kind]
		if !ok {
			continue
		}
		w, e := startIsolatedWorker(dir, kind, data)
		if e != nil {
			nw.close()
			return nil, errIsolated
		}
		p.workers[kind] = w
	}
	return nw, nil
}

// Caller already holds a.mu read lock. Keep all original service records;
// advertise only the exact configured worker and still-matching service URL.
func (nw *nativeWorkspace) optionsLocked() map[string]string {
	m := map[string]string{}
	for _, s := range nw.hub.services {
		if d, ok := nw.devices[s.ID]; ok && d.url == s.URL {
			m[s.ID] = d.kind
		}
	}
	return m
}
func (nw *nativeWorkspace) device(id string) (nativeWorkspaceDevice, bool) {
	d, ok := nw.devices[id]
	if !ok {
		return d, false
	}
	nw.hub.mu.RLock()
	defer nw.hub.mu.RUnlock()
	for _, s := range nw.hub.services {
		if s.ID == d.serviceID && s.URL == d.url {
			return d, true
		}
	}
	return d, false
}
func (nw *nativeWorkspace) serve(w http.ResponseWriter, raw *http.Request) {
	if raw.URL.RawPath != "" || raw.URL.IsAbs() || raw.URL.Opaque != "" || raw.URL.Path != nativeWorkspacePath {
		http.NotFound(w, raw)
		return
	}
	if raw.Method != http.MethodGet && raw.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "方法不支持", 405)
		return
	}
	ap, e := netip.ParseAddrPort(raw.RemoteAddr)
	if e != nil || !ap.Addr().Unmap().IsPrivate() && !ap.Addr().Unmap().IsLoopback() {
		http.NotFound(w, raw)
		return
	}
	if len(raw.CookiesNamed(requestSessionCookie(raw))) != 1 {
		http.Error(w, "登录已失效", 401)
		return
	}
	r, release, ok := nw.hub.bindProxySession(raw)
	if !ok {
		http.Error(w, "登录已失效", 401)
		return
	}
	defer release()
	var device string
	if r.Method == http.MethodGet {
		fields, e := url.ParseQuery(r.URL.RawQuery)
		if e != nil || len(fields) != 1 || len(fields["device"]) != 1 {
			http.Error(w, "设备参数无效", 400)
			return
		}
		device = fields.Get("device")
	} else {
		if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != nw.origin || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.Error(w, "来源不匹配", 403)
			return
		}
		ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || ct != "application/x-www-form-urlencoded" {
			http.Error(w, "表单格式无效", 415)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if r.ParseForm() != nil || len(r.PostForm["device"]) != 1 {
			http.Error(w, "操作字段无效", 400)
			return
		}
		device = r.PostForm.Get("device")
		r.PostForm.Del("device")
		if !nativePortalFields(r.PostForm) {
			http.Error(w, "操作字段无效", 400)
			return
		}
	}
	if !idRE.MatchString(device) {
		http.NotFound(w, r)
		return
	}
	registered, ok := nw.device(device)
	if !ok {
		http.NotFound(w, r)
		return
	}
	worker := nw.portal.workers[registered.kind]
	if worker == nil {
		http.Error(w, "设备暂不可用", 502)
		return
	}
	owner, s := nw.portal.state(r)
	if s == nil {
		http.Error(w, "会话已失效", 401)
		return
	}
	v := nativePortalView{Device: device, Tab: registered.kind, CSRF: nw.hub.sign("native-workspace/form/v1\x00" + owner + "\x00" + nw.origin + "\x00" + device)}
	v.HasQ = registered.kind == "q"
	v.HasJ = registered.kind == "j"
	v.QPlain = v.HasQ && worker.plain
	v.JPlain = v.HasJ && worker.plain
	status := 200
	if r.Method == http.MethodPost {
		op := r.PostForm.Get("op")
		if !hmac.Equal([]byte(v.CSRF), []byte(r.PostForm.Get("csrf"))) {
			http.Error(w, "表单来源无效", 403)
			return
		}
		if !strings.HasPrefix(op, registered.kind+".") {
			status, v.Note = 400, "此设备不支持该操作"
		} else {
			s.mu.Lock()
			if !s.dead && s.life.Err() == nil && r.Context().Err() == nil {
				if err := nw.portal.isolatedAction(r.Context(), owner, s, r.PostForm, &v); err != nil {
					status, v.Note = nativePortalError(err)
				}
			} else {
				status, v.Note = 401, "会话已失效"
			}
			s.mu.Unlock()
		}
	}
	if s.life.Err() != nil || r.Context().Err() != nil {
		http.Error(w, "会话已失效", 401)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
