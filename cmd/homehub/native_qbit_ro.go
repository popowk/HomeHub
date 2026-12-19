package main

// Browser-free qBittorrent adapter. No init hook, public handler or implicit credentials.
// Configuration and the (HomeHub user, HomeHub session, device) ownership mapping
// must be provided by trusted server-side code; a client must never supply them.
import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errQBitROConfig  = errors.New("qBittorrent: invalid registered HTTPS endpoint")
	errQBitROAuth    = errors.New("qBittorrent: authentication required")
	errQBitRODenied  = errors.New("qBittorrent: upstream denied access")
	errQBitROInvalid = errors.New("qBittorrent: unexpected upstream response")
	errQBitRODial    = errors.New("qBittorrent: verified HTTPS connection unavailable")
)

const (
	qbitROMaxTasks = 50
	qbitROTTL      = 15 * time.Minute
	qbitROLogin    = "/api/v2/auth/login"
	qbitROTasks    = "/api/v2/torrents/info?limit=50"
	qbitRORates    = "/api/v2/transfer/info"
	qbitROLogout   = "/api/v2/auth/logout"
)

// Addr is a trusted literal address; TLSName (optional) is the expected
// certificate name on that same address, not an independently resolved host.
type qbitROConfig struct {
	Addr       netip.AddrPort
	TLSName    string
	Roots      *x509.CertPool
	CookieName string // empty: accept SID or qBittorrent's port-qualified cookie
}

type qbitRODevice struct {
	origin     string
	host       string
	cookieName string
	http       *http.Client
}

func newQBitRODevice(cfg qbitROConfig) (*qbitRODevice, error) {
	ip := cfg.Addr.Addr().Unmap()
	if !ip.IsValid() || cfg.Addr.Port() == 0 || ip.Zone() != "" || !(ip.IsPrivate() || ip.IsLoopback()) {
		return nil, errQBitROConfig
	}
	host := strings.ToLower(cfg.TLSName)
	if host == "" {
		host = ip.String()
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Zone() != "" || a.Unmap() != ip {
			return nil, errQBitROConfig
		}
		host = ip.String()
	} else if !qbitRODNSName(host) {
		return nil, errQBitROConfig
	}
	if n := cfg.CookieName; n != "" && (len(n) > 128 || (&http.Cookie{Name: n, Value: "x"}).Valid() != nil) {
		return nil, errQBitROConfig
	}
	port := strconv.Itoa(int(cfg.Addr.Port()))
	authority := net.JoinHostPort(host, port)
	fixed := net.JoinHostPort(ip.String(), port)
	var pool *x509.CertPool
	if cfg.Roots != nil {
		pool = cfg.Roots.Clone()
	}
	d := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		Proxy: nil, DisableCompression: true, MaxIdleConns: 2, MaxIdleConnsPerHost: 2,
		MaxConnsPerHost: 4, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 4 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: pool},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != authority {
				return nil, errQBitROConfig
			}
			return d.DialContext(ctx, "tcp", fixed)
		},
	}
	return &qbitRODevice{origin: "https://" + authority, host: host, cookieName: cfg.CookieName, http: &http.Client{
		Transport: tr, Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func qbitRODNSName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// The only upstream call sites are the four fixed operations below. Never proxy
// inbound headers or expose response bodies, URLs or header values as errors.
func (d *qbitRODevice) call(ctx context.Context, op string, form url.Values, cookie *http.Cookie) (*http.Response, error) {
	method := http.MethodGet
	var body io.Reader
	switch op {
	case qbitROLogin:
		if form == nil || cookie != nil {
			return nil, errQBitROConfig
		}
		method = http.MethodPost
		body = strings.NewReader(form.Encode())
	case qbitROLogout:
		if form != nil || cookie == nil {
			return nil, errQBitROAuth
		}
		method = http.MethodPost
	case qbitROTasks, qbitRORates:
		if form != nil || cookie == nil {
			return nil, errQBitROAuth
		}
	default:
		return nil, errQBitROConfig
	}
	req, err := http.NewRequestWithContext(ctx, method, d.origin+op, body)
	if err != nil {
		return nil, errQBitROConfig
	}
	req.Header.Set("Origin", d.origin)
	req.Header.Set("Accept-Encoding", "identity")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if op == qbitROTasks || op == qbitRORates {
		req.Header.Set("Accept", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res, err := d.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errQBitRODial
	}
	return res, nil
}

func qbitROStatus(code int) error {
	if code == http.StatusUnauthorized {
		return errQBitROAuth
	}
	if code == http.StatusForbidden {
		return errQBitRODenied
	}
	return errQBitROInvalid
}

func qbitRORead(res *http.Response, max int64) ([]byte, error) {
	enc := res.Header.Get("Content-Encoding")
	if enc != "" && !strings.EqualFold(enc, "identity") || res.ContentLength > max {
		return nil, errQBitROInvalid
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, max+1))
	if e != nil || int64(len(b)) > max {
		return nil, errQBitROInvalid
	}
	return b, nil
}

type qbitROSession struct {
	device *qbitRODevice
	mu     sync.Mutex
	auth   *http.Cookie // only name/value retained, never exported
	until  time.Time
}

func qbitROCookieName(name, configured string) bool {
	if configured != "" {
		return name == configured
	}
	if name == "SID" {
		return true
	}
	n, ok := strings.CutPrefix(name, "QBT_SID_")
	if !ok || len(n) == 0 || len(n) > 5 {
		return false
	}
	for _, ch := range n {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	v, err := strconv.ParseUint(n, 10, 16)
	return err == nil && v > 0
}

// Login is explicit and one-shot; failures never cause an automatic credential retry.
// All cookie-bearing requests subsequently target only the registered backing device.
func (d *qbitRODevice) Login(ctx context.Context, username, password string) (*qbitROSession, error) {
	if username == "" || password == "" || len(username) > 512 || len(password) > 4096 {
		return nil, errQBitROAuth
	}
	res, err := d.call(ctx, qbitROLogin, url.Values{"username": {username}, "password": {password}}, nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return nil, qbitROStatus(res.StatusCode)
	}
	b, err := qbitRORead(res, 128)
	if err != nil {
		return nil, err
	}
	msg := string(bytes.TrimSpace(b))
	if res.StatusCode == http.StatusOK && msg != "Ok." || res.StatusCode == http.StatusNoContent && msg != "" {
		return nil, errQBitROAuth
	}
	now := time.Now()
	until := now.Add(qbitROTTL)
	var auth *http.Cookie
	for _, c := range res.Cookies() {
		if !qbitROCookieName(c.Name, d.cookieName) {
			continue
		}
		domain := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		// Missing Path would default to /api/v2/auth and must not be sent
		// to sibling data APIs. Accept only the documented/common scopes.
		if auth != nil || c.Valid() != nil || c.Value == "" || len(c.Value) > 1024 || c.MaxAge < 0 ||
			(domain != "" && domain != d.host) || !(c.Path == "/" || c.Path == "/api" || c.Path == "/api/" || c.Path == "/api/v2" || c.Path == "/api/v2/") ||
			!c.Expires.IsZero() && !c.Expires.After(now) {
			return nil, errQBitROAuth
		}
		if !c.Expires.IsZero() && c.Expires.Before(until) {
			until = c.Expires
		}
		if c.MaxAge > 0 && c.MaxAge < int(qbitROTTL/time.Second) {
			exp := now.Add(time.Duration(c.MaxAge) * time.Second)
			if exp.Before(until) {
				until = exp
			}
		}
		auth = &http.Cookie{Name: c.Name, Value: c.Value, Quoted: c.Quoted}
	}
	if auth == nil {
		return nil, errQBitROAuth
	}
	return &qbitROSession{device: d, auth: auth, until: until}, nil
}

type qbitROTask struct {
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	DownloadBPS int64   `json:"download_bytes_per_second"`
	UploadBPS   int64   `json:"upload_bytes_per_second"`
}
type qbitRORate struct {
	DownloadBPS int64 `json:"download_bytes_per_second"`
	UploadBPS   int64 `json:"upload_bytes_per_second"`
}
type qbitROSnapshot struct {
	Tasks []qbitROTask `json:"tasks"`
	Rates qbitRORate   `json:"rates"`
}

func (s *qbitROSession) get(ctx context.Context, op string, limit int64, dst any) error {
	res, err := s.device.call(ctx, op, nil, s.auth)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == 401 || res.StatusCode == 403 {
			s.auth = nil
		}
		return qbitROStatus(res.StatusCode)
	}
	typ, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" {
		return errQBitROInvalid
	}
	b, err := qbitRORead(res, limit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return errQBitROInvalid
	}
	return nil
}

// Snapshot is all-or-nothing. Unspecified upstream fields, paths, tracker URLs,
// hashes and tokens are never returned. Task strings are data, not trusted markup.
func (s *qbitROSession) Snapshot(ctx context.Context) (*qbitROSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auth == nil || !time.Now().Before(s.until) {
		s.auth = nil
		return nil, errQBitROAuth
	}
	ctx, cancel := context.WithDeadline(ctx, s.until)
	defer cancel()
	var rows []struct {
		Name     *string  `json:"name"`
		State    *string  `json:"state"`
		Progress *float64 `json:"progress"`
		Down     *int64   `json:"dlspeed"`
		Up       *int64   `json:"upspeed"`
	}
	if err := s.get(ctx, qbitROTasks, 1<<20, &rows); err != nil {
		return nil, err
	}
	if rows == nil || len(rows) > qbitROMaxTasks {
		return nil, errQBitROInvalid
	}
	out := &qbitROSnapshot{Tasks: make([]qbitROTask, 0, len(rows))}
	for _, r := range rows {
		if r.Name == nil || *r.Name == "" || len(*r.Name) > 1024 || r.State == nil || *r.State == "" || len(*r.State) > 64 ||
			r.Progress == nil || *r.Progress < 0 || *r.Progress > 1 || r.Down == nil || *r.Down < 0 || r.Up == nil || *r.Up < 0 {
			return nil, errQBitROInvalid
		}
		out.Tasks = append(out.Tasks, qbitROTask{*r.Name, *r.State, *r.Progress, *r.Down, *r.Up})
	}
	var rates struct {
		Down *int64 `json:"dl_info_speed"`
		Up   *int64 `json:"up_info_speed"`
	}
	if err := s.get(ctx, qbitRORates, 32<<10, &rates); err != nil {
		return nil, err
	}
	if rates.Down == nil || *rates.Down < 0 || rates.Up == nil || *rates.Up < 0 {
		return nil, errQBitROInvalid
	}
	if !time.Now().Before(s.until) {
		s.auth = nil
		return nil, errQBitROAuth
	}
	out.Rates = qbitRORate{*rates.Down, *rates.Up}
	return out, nil
}

// Invalidate immediately locally; upstream logout is best-effort and its failure
// is observable. Calling again cannot resurrect credentials or issue more requests.
func (s *qbitROSession) Logout(ctx context.Context) error {
	s.mu.Lock()
	c := s.auth
	s.auth = nil
	s.mu.Unlock()
	if c == nil {
		return nil
	}
	res, err := s.device.call(ctx, qbitROLogout, nil, c)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return qbitROStatus(res.StatusCode)
	}
	return nil
}
