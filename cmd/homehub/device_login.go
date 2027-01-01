package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
)

// Credentials are separate from services, exports, session cookies and diagnostics.
// The data directory (including its key) must remain private to the service.
type savedDeviceLogin struct{ User, Password string }

//go:embed device_fill.html
var fillHTML string
var fillPage = template.Must(template.New("device").Parse(fillHTML))

func fillBinding(s Service) []byte {
	return []byte(strings.Join([]string{"homehub.device.v1", s.ID, s.URL, s.Mode, s.TLSPin, s.TLSPinTarget, s.IKuaiTLSTarget}, "\x00"))
}

func (a *App) fillCipher(create bool) (cipher.AEAD, error) {
	path := a.dataPath("device-login.key")
	key, e := os.ReadFile(path)
	if os.IsNotExist(e) && create {
		key = make([]byte, 32)
		if _, e = rand.Read(key); e != nil {
			return nil, e
		}
		if e = writePrivate(path, key); e != nil {
			return nil, e
		}
	}
	if e != nil || len(key) != 32 {
		return nil, errors.New("device key unavailable")
	}
	b, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(b)
}

func (a *App) fillPath(id string) string { return a.dataPath("login-" + id + ".bin") }
func (a *App) savedLogin(s Service) (savedDeviceLogin, bool) {
	var data savedDeviceLogin
	if !idRE.MatchString(s.ID) || s.Mode == "direct" || s.Mode == "browser" {
		return data, false
	}
	sealed, e := os.ReadFile(a.fillPath(s.ID))
	if e != nil || len(sealed) > 32768 {
		return data, false
	}
	box, e := a.fillCipher(false)
	if e != nil {
		return data, false
	}
	raw, e := box.Open(nil, nil, sealed, fillBinding(s))
	if e != nil || json.Unmarshal(raw, &data) != nil {
		return savedDeviceLogin{}, false
	}
	return data, data.Password != ""
}

// Caller holds the service lock. Never expose account names or passwords in config.
func (a *App) fillAvailability() map[string]bool {
	a.fillMu.Lock()
	defer a.fillMu.Unlock()
	has := map[string]bool{}
	for _, s := range a.services {
		if _, ok := a.savedLogin(s); ok {
			has[s.ID] = true
		}
	}
	return has
}

func (a *App) deviceLoginSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || !isJSON(r) {
		http.Error(w, "Invalid request", 400)
		return
	}
	var in struct {
		ID, URL, Mode, User, Password string
		Remove                        bool
	}
	if !decodeBody(w, r, 32768, &in) || !idRE.MatchString(in.ID) {
		http.Error(w, "Invalid settings", 400)
		return
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	// Bind a revisioned edit to the exact server-side address and mode.
	// Older clients instead supply the full URL for an exact match.
	revs := r.Header.Values(serviceRevisionHeader)
	byRevision := len(revs) > 0
	if byRevision {
		if len(revs) != 1 || !validServiceRevision(revs[0]) || in.URL != "" || in.Mode == "" {
			http.Error(w, "无效的设备版本或地址", 400)
			return
		}
		if revs[0] != serviceRevision(a.services) {
			http.Error(w, errStaleServiceRevision.Error(), http.StatusPreconditionFailed)
			return
		}
	}
	a.fillMu.Lock()
	defer a.fillMu.Unlock()
	for _, s := range a.services {
		if s.ID != in.ID || (!byRevision && s.URL != in.URL) || (in.Mode != "" && in.Mode != s.Mode) {
			continue
		}
		if in.Remove {
			if e := os.Remove(a.fillPath(s.ID)); e != nil && !os.IsNotExist(e) {
				http.Error(w, "无法清除", 500)
				return
			}
		} else {
			if a.disableSharedProxy || s.Mode == "direct" || s.Mode == "browser" || len(in.User) > 1024 || in.Password == "" || len(in.Password) > 4096 {
				http.Error(w, "无法预填该设备", 400)
				return
			}
			box, e := a.fillCipher(true)
			if e != nil {
				http.Error(w, "无法保护设备密码", 500)
				return
			}
			if strings.TrimSpace(in.User) == "" {
				in.User = ""
			}
			raw, _ := json.Marshal(savedDeviceLogin{in.User, in.Password})
			if writePrivate(a.fillPath(s.ID), box.Seal(nil, nil, raw, fillBinding(s))) != nil {
				http.Error(w, "无法保存", 500)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, "{}")
		return
	}
	http.Error(w, "设备已变化", 409)
}

// WebKit can omit Sec-Fetch-User even on a click. Require a same-origin
// document navigation in that case. The exact source page is checked below.
func (a *App) fillNavigation(r *http.Request) bool {
	h := r.Header
	media, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" || !strings.Contains(h.Get("Accept"), "text/html") {
		return false
	}
	dest, mode := h.Get("Sec-Fetch-Dest"), h.Get("Sec-Fetch-Mode")
	user, site := h.Get("Sec-Fetch-User"), h.Get("Sec-Fetch-Site")
	if dest == "" && mode == "" && user == "" && site == "" {
		// Browsers omit fetch metadata over plain LAN HTTP.
		return !a.requestUsesSecureCookies(r) && r.TLS == nil
	}
	if dest != "document" || mode != "navigate" || (site != "" && site != "same-origin") {
		return false
	}
	return user == "?1" || (user == "" && site == "same-origin")
}

// Only a deliberate full-page launch from the signed-in dashboard or its active device tab. In particular,
// this is not a JSON credential endpoint for arbitrary embedded device scripts.
func (a *App) deviceFill(w http.ResponseWriter, r *http.Request) {
	if a.disableSharedProxy || r.Method != "POST" || r.URL.RawQuery != "" || !a.fillNavigation(r) {
		http.Error(w, "请从书签或设备页打开预填登录", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512)
	if r.ParseForm() != nil || len(r.PostForm) != 1 {
		http.Error(w, "Invalid request", 400)
		return
	}
	id := r.PostForm.Get("id")
	origin := a.expectedOrigin(r)
	if origin == "" || len(r.PostForm["id"]) != 1 || !idRE.MatchString(id) ||
		(r.Referer() != origin+"/hub" && r.Referer() != origin+"/?device="+id) {
		http.Error(w, "请从当前设备打开预填登录", 403)
		return
	}
	a.mu.RLock()
	s := a.serviceLocked(id)
	a.fillMu.Lock()
	data, ok := a.savedLogin(s)
	a.fillMu.Unlock()
	a.mu.RUnlock()
	if !ok || s.DisablePrefill {
		http.Error(w, "设备预填不可用，请返回书签刷新。", 404)
		return
	}
	if adaptiveDeviceMode(s.Mode) {
		status := a.adaptiveProxyStatus(r)
		if status != "ready" && status != "lan_http_ready" {
			http.Error(w, "网页代理不可用", 403)
			return
		}
	}
	// Only this top-level user-initiated POST supplies one device's fill script.
	// The normal hub GET and config APIs never return credentials.
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	launch := deviceLaunchPath(s)
	if tag := a.routeLabel(r, s); tag != "" {
		launch = queryReference(strings.TrimPrefix(launch, "/p/"+s.ID), tag)
	}
	var script strings.Builder
	if err := fillPage.Execute(&script, struct {
		Device Service
		Path   string
		Login  savedDeviceLogin
	}{s, launch, data}); err != nil {
		http.Error(w, "预填页面无法加载", 500)
		return
	}
	page := strings.Replace(a.site().hubPage(false), "<!--device-prefill-->", script.String(), 1)
	hubHeaders(w, false)
	w.Write([]byte(page))
}
