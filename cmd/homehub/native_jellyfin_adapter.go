// Package main. Nothing in this file registers routes or enables a feature.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const nativeJFPrefix = "/api/v1/native/jellyfin/"
const nativeJFPageSize = 30
const nativeJFMaxReply = 2 << 20
const nativeJFMaxSessions = 32
const nativeJFPendingTTL = 3 * time.Minute
const nativeJFSessionTTL = 30 * time.Minute
const nativeJFPollDelay = 5 * time.Second

var nativeJFCode = regexp.MustCompile("^[0-9]{6}$")
var nativeJFID = regexp.MustCompile("^(?:[0-9a-fA-F]{32}|[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})$")
var nativeJFToken = regexp.MustCompile("^[a-zA-Z0-9._~-]{16,512}$")

type nativeJFError string

func (e nativeJFError) Error() string { return string(e) }

const (
	jfInvalid     nativeJFError = "invalid_request"
	jfDenied      nativeJFError = "forbidden"
	jfSession     nativeJFError = "jellyfin_pairing_required"
	jfBusy        nativeJFError = "retry_later"
	jfUpstream    nativeJFError = "jellyfin_unavailable"
	jfUnsupported nativeJFError = "quick_connect_unavailable"
	jfUnknown     nativeJFError = "unknown_library"
)

type nativeJellyfin struct {
	origin   string
	client   *http.Client
	mu       sync.Mutex
	closed   bool
	retiring sync.WaitGroup
	sessions map[[32]byte]*nativeJFSession
}
type nativeJFSession struct {
	device, code, secret, token string
	allow                       map[string]bool
	busy                        bool
	expires, nextPoll           time.Time
	timer                       *time.Timer
}
type nativeJFAccess struct {
	key                         [32]byte
	s                           *nativeJFSession
	device, code, secret, token string
	nextPoll                    time.Time
	allow                       map[string]bool // immutable snapshot; replace, never mutate, on refresh
}
type nativeJFPair struct {
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
}
type nativeJFLibrary struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
type nativeJFTitle struct {
	Title string `json:"title"`
	Kind  string `json:"kind"`
}
type nativeJFPage struct {
	Titles []nativeJFTitle `json:"titles"`
	Page   int             `json:"page"`
	More   bool            `json:"more"`
}
type nativeJFAPIList struct {
	Items *[]struct{ ID, Name, Type string } `json:"Items"`
	Total *int                               `json:"TotalRecordCount"`
}

// Construct once PER configured device from trusted server configuration only.
// e.g. origin https://nas.home.arpa:8920, pinned to the configured LAN IP:8920.
// The authority is verified by TLS even when the dial target differs from its name.
func newNativeJellyfin(origin string, dial netip.AddrPort, roots *x509.CertPool) (*nativeJellyfin, error) {
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "https" || u.Opaque != "" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(origin, "#\\") || !dial.IsValid() || dial.Addr().Zone() != "" || !(dial.Addr().IsPrivate() || dial.Addr().IsLoopback()) {
		return nil, jfInvalid
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	if port != strconv.Itoa(int(dial.Port())) || dial.Port() == 0 {
		return nil, jfInvalid
	}
	if roots != nil {
		roots = roots.Clone()
	}
	authority := net.JoinHostPort(u.Hostname(), port)
	d := net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname(), RootCAs: roots},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || !strings.EqualFold(addr, authority) {
				return nil, jfDenied
			}
			return d.DialContext(ctx, "tcp", dial.String())
		},
		Proxy: nil, DisableCompression: true, TLSHandshakeTimeout: 4 * time.Second, ResponseHeaderTimeout: 5 * time.Second,
		IdleConnTimeout: 20 * time.Second, MaxIdleConns: 4, MaxConnsPerHost: 8, MaxResponseHeaderBytes: 32 << 10}
	return &nativeJellyfin{origin: "https://" + u.Host, client: &http.Client{Transport: tr, Timeout: 7 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, sessions: make(map[[32]byte]*nativeJFSession)}, nil
}

type nativeJFOp uint8

const (
	jfStart nativeJFOp = iota
	jfCheck
	jfExchange
	jfViews
	jfItems
	jfLogout
)

var nativeJFEndpoints = [...]struct{ method, path string }{
	{http.MethodPost, "/QuickConnect/Initiate"}, {http.MethodGet, "/QuickConnect/Connect"}, {http.MethodPost, "/Users/AuthenticateWithQuickConnect"},
	{http.MethodGet, "/UserViews"}, {http.MethodGet, "/Items"}, {http.MethodPost, "/Sessions/Logout"},
}

// Only callers below select an operation and construct query/body. Upstream
// URL, query, headers, response bodies and raw transport errors are never returned.
func (j *nativeJellyfin) call(ctx context.Context, op nativeJFOp, dev, token string, q url.Values, payload []byte, out any) (int, error) {
	if int(op) >= len(nativeJFEndpoints) || !nativeJFToken.MatchString(dev) || (token != "" && !nativeJFToken.MatchString(token)) {
		return 0, jfInvalid
	}
	ep := nativeJFEndpoints[op]
	target := j.origin + ep.path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	req, e := http.NewRequestWithContext(ctx, ep.method, target, bytes.NewReader(payload))
	if e != nil {
		return 0, jfUpstream
	}
	auth := "MediaBrowser Client=\"HomeHub\", Device=\"HomeHub\", DeviceId=" + strconv.Quote(dev) + ", Version=\"1.0\""
	if token != "" {
		auth += ", Token=" + strconv.Quote(token)
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "HomeHub-Jellyfin/1")
	if len(payload) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := j.client.Do(req)
	if e != nil {
		return 0, jfUpstream
	}
	defer resp.Body.Close()
	if op == jfLogout && resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, nil
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, jfUpstream
	}
	if out == nil {
		return resp.StatusCode, nil
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt != "application/json" || resp.ContentLength > nativeJFMaxReply {
		return resp.StatusCode, jfUpstream
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, nativeJFMaxReply+1))
	if e != nil || len(b) > nativeJFMaxReply || !utf8.Valid(b) || json.Unmarshal(b, out) != nil {
		return resp.StatusCode, jfUpstream
	}
	return resp.StatusCode, nil
}
func (j *nativeJellyfin) endRemote(dev, tok string) bool {
	if tok == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, e := j.call(ctx, jfLogout, dev, tok, nil, nil, nil)
	return e == nil
}
func (j *nativeJellyfin) detach(k [32]byte, s *nativeJFSession) (string, string) {
	// Called with mu held.
	delete(j.sessions, k)
	if s.timer != nil {
		s.timer.Stop()
	}
	d, t := s.device, s.token
	s.secret, s.token, s.code = "", "", ""
	s.allow = nil
	return d, t
}
func (j *nativeJellyfin) schedule(k [32]byte, s *nativeJFSession, d time.Duration) {
	// Called with mu held. Superseded timers cannot revoke newer sessions.
	if s.timer != nil {
		s.timer.Stop()
	}
	until := time.Now().Add(d)
	s.expires = until
	s.timer = time.AfterFunc(d, func() {
		j.mu.Lock()
		if j.closed || j.sessions[k] != s || s.expires != until {
			j.mu.Unlock()
			return
		}
		dev, token := j.detach(k, s)
		j.retiring.Add(1)
		j.mu.Unlock()
		defer j.retiring.Done()
		j.endRemote(dev, token)
	})
}

// Called after the portal has revoked all its owners. Wait for any upstream
// logout already started by the expiry timer before disposing its transport.
func (j *nativeJellyfin) closeRetired() {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	j.retiring.Wait()
	j.client.CloseIdleConnections()
}

func nativeJFKey(scope string) ([32]byte, error) {
	if len(scope) < 16 || len(scope) > 512 {
		return [32]byte{}, jfDenied
	}
	return sha256.Sum256([]byte(scope)), nil
}
func (j *nativeJellyfin) acquire(scope string, create bool) (nativeJFAccess, error) {
	k, e := nativeJFKey(scope)
	if e != nil {
		return nativeJFAccess{}, e
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nativeJFAccess{}, jfSession
	}
	s := j.sessions[k]
	if s != nil && !time.Now().Before(s.expires) {
		return nativeJFAccess{}, jfSession
	}
	if s == nil {
		if !create {
			return nativeJFAccess{}, jfSession
		}
		if len(j.sessions) >= nativeJFMaxSessions {
			return nativeJFAccess{}, jfBusy
		}
		var b [16]byte
		if _, e = rand.Read(b[:]); e != nil {
			return nativeJFAccess{}, jfUpstream
		}
		s = &nativeJFSession{device: hex.EncodeToString(b[:])}
		j.sessions[k] = s
		j.schedule(k, s, nativeJFPendingTTL)
	}
	if s.busy {
		return nativeJFAccess{}, jfBusy
	}
	s.busy = true
	return nativeJFAccess{k, s, s.device, s.code, s.secret, s.token, s.nextPoll, s.allow}, nil
}
func (j *nativeJellyfin) change(a nativeJFAccess, fn func(*nativeJFSession)) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.sessions[a.key] != a.s || !time.Now().Before(a.s.expires) {
		return false
	}
	if fn != nil {
		fn(a.s)
	}
	return true
}
func (j *nativeJellyfin) release(a nativeJFAccess) {
	j.change(a, func(s *nativeJFSession) { s.busy = false })
}
func (j *nativeJellyfin) drop(a nativeJFAccess) {
	j.mu.Lock()
	if j.sessions[a.key] == a.s {
		j.detach(a.key, a.s)
	}
	j.mu.Unlock()
}
func (j *nativeJellyfin) revoke(scope string) error {
	k, e := nativeJFKey(scope)
	if e != nil {
		return e
	}
	j.mu.Lock()
	s := j.sessions[k]
	if s == nil {
		j.mu.Unlock()
		return nil
	}
	d, t := j.detach(k, s)
	j.mu.Unlock()
	if !j.endRemote(d, t) {
		return jfUpstream
	}
	return nil
}
func (j *nativeJellyfin) pair(ctx context.Context, scope string) (nativeJFPair, error) {
	a, e := j.acquire(scope, true)
	if e != nil {
		return nativeJFPair{}, e
	}
	defer j.release(a)
	if a.token != "" {
		return nativeJFPair{State: "connected"}, nil
	}
	if a.code != "" {
		return nativeJFPair{State: "pending", Code: a.code}, nil
	}
	var out struct{ Secret, Code string }
	status, e := j.call(ctx, jfStart, a.device, "", nil, nil, &out)
	if e != nil || !nativeJFCode.MatchString(out.Code) || len(out.Secret) < 16 || len(out.Secret) > 512 || strings.ContainsFunc(out.Secret, unicode.IsControl) {
		j.drop(a)
		if status == 401 || status == 403 || status == 404 {
			return nativeJFPair{}, jfUnsupported
		}
		return nativeJFPair{}, jfUpstream
	}
	if !j.change(a, func(s *nativeJFSession) {
		s.code, s.secret = out.Code, out.Secret
		s.nextPoll = time.Now().Add(nativeJFPollDelay)
	}) {
		return nativeJFPair{}, jfSession
	}
	return nativeJFPair{State: "pending", Code: out.Code}, nil
}
func (j *nativeJellyfin) poll(ctx context.Context, scope string) (nativeJFPair, error) {
	a, e := j.acquire(scope, false)
	if e != nil {
		return nativeJFPair{}, e
	}
	defer j.release(a)
	if a.token != "" {
		return nativeJFPair{State: "connected"}, nil
	}
	if a.secret == "" {
		return nativeJFPair{}, jfSession
	}
	if time.Now().Before(a.nextPoll) {
		return nativeJFPair{State: "pending"}, nil
	}
	if !j.change(a, func(s *nativeJFSession) { s.nextPoll = time.Now().Add(nativeJFPollDelay) }) {
		return nativeJFPair{}, jfSession
	}
	var result struct{ Authenticated *bool }
	status, e := j.call(ctx, jfCheck, a.device, "", url.Values{"secret": {a.secret}}, nil, &result)
	if e != nil {
		if status == 401 || status == 403 || status == 404 {
			j.drop(a)
			return nativeJFPair{}, jfSession
		}
		return nativeJFPair{}, jfUpstream
	}
	if result.Authenticated == nil {
		return nativeJFPair{}, jfUpstream
	}
	if !*result.Authenticated {
		return nativeJFPair{State: "pending"}, nil
	}
	if !j.change(a, nil) {
		return nativeJFPair{}, jfSession
	}
	var login struct {
		AccessToken string
		User        struct{ Id string }
	}
	body, _ := json.Marshal(struct{ Secret string }{a.secret})
	status, e = j.call(ctx, jfExchange, a.device, "", nil, body, &login)
	if e != nil || !nativeJFToken.MatchString(login.AccessToken) || !nativeJFID.MatchString(login.User.Id) {
		if nativeJFToken.MatchString(login.AccessToken) {
			j.endRemote(a.device, login.AccessToken)
		}
		if status == 401 || status == 403 || status == 404 {
			j.drop(a)
			return nativeJFPair{}, jfSession
		}
		return nativeJFPair{}, jfUpstream
	}
	if !j.change(a, func(s *nativeJFSession) {
		s.token = login.AccessToken
		s.code, s.secret = "", ""
		j.schedule(a.key, s, nativeJFSessionTTL)
	}) {
		j.endRemote(a.device, login.AccessToken)
		return nativeJFPair{}, jfSession
	}
	return nativeJFPair{State: "connected"}, nil
}
func nativeJFName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > 256 || strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) {
		return ""
	}
	return s
}
func (j *nativeJellyfin) list(ctx context.Context, a nativeJFAccess, op nativeJFOp, q url.Values) (nativeJFAPIList, error) {
	var result nativeJFAPIList
	if a.token == "" {
		return result, jfSession
	}
	status, e := j.call(ctx, op, a.device, a.token, q, nil, &result)
	if e != nil {
		if status == 401 {
			j.drop(a)
			return result, jfSession
		}
		if status == 403 {
			return result, jfDenied
		}
		return result, jfUpstream
	}
	if result.Items == nil || !j.change(a, nil) {
		if result.Items == nil {
			return result, jfUpstream
		}
		return result, jfSession
	}
	return result, nil
}
func (j *nativeJellyfin) libraries(ctx context.Context, scope string) ([]nativeJFLibrary, error) {
	a, e := j.acquire(scope, false)
	if e != nil {
		return nil, e
	}
	defer j.release(a)
	v, e := j.list(ctx, a, jfViews, url.Values{"includeExternalContent": {"false"}, "includeHidden": {"false"}})
	if e != nil {
		return nil, e
	}
	if len(*v.Items) > 512 {
		return nil, jfUpstream
	}
	rows := make([]nativeJFLibrary, 0, len(*v.Items))
	allow := map[string]bool{}
	for _, s := range *v.Items {
		n := nativeJFName(s.Name)
		id := strings.ToLower(s.ID)
		if n != "" && nativeJFID.MatchString(id) && !allow[id] {
			rows = append(rows, nativeJFLibrary{id, n})
			allow[id] = true
		}
	}
	if !j.change(a, func(s *nativeJFSession) { s.allow = allow }) {
		return nil, jfSession
	}
	return rows, nil
}
func (j *nativeJellyfin) titles(ctx context.Context, scope, id string, page int) (nativeJFPage, error) {
	if !nativeJFID.MatchString(id) || page < 0 || page > 10000 {
		return nativeJFPage{}, jfInvalid
	}
	a, e := j.acquire(scope, false)
	if e != nil {
		return nativeJFPage{}, e
	}
	defer j.release(a)
	if a.token == "" {
		return nativeJFPage{}, jfSession
	}
	id = strings.ToLower(id)
	if !a.allow[id] {
		return nativeJFPage{}, jfUnknown
	}
	q := url.Values{"parentId": {id}, "recursive": {"true"}, "includeItemTypes": {"Movie,Series"}, "sortBy": {"SortName"}, "sortOrder": {"Ascending"},
		"startIndex": {strconv.Itoa(page * nativeJFPageSize)}, "limit": {strconv.Itoa(nativeJFPageSize)}, "enableImages": {"false"}, "enableUserData": {"false"}, "enableTotalRecordCount": {"true"}}
	v, e := j.list(ctx, a, jfItems, q)
	if e != nil {
		return nativeJFPage{}, e
	}
	if len(*v.Items) > nativeJFPageSize || v.Total == nil || *v.Total < 0 {
		return nativeJFPage{}, jfUpstream
	}
	out := nativeJFPage{Titles: []nativeJFTitle{}, Page: page, More: len(*v.Items) == nativeJFPageSize && (page+1)*nativeJFPageSize < *v.Total}
	for _, it := range *v.Items {
		n := nativeJFName(it.Name)
		if n != "" && (it.Type == "Movie" || it.Type == "Series") {
			out.Titles = append(out.Titles, nativeJFTitle{n, it.Type})
		}
	}
	if !j.change(a, nil) {
		return nativeJFPage{}, jfSession
	}
	return out, nil
}

// Gate returns a SERVER-DERIVED active HomeHub session identity; never use a client-supplied
// handle or user id. For writes it MUST verify the HomeHub CSRF token and trusted Origin.
// nil fails closed. No handler is installed by init() or by a default switch.
func (j *nativeJellyfin) handler(gate func(*http.Request, bool) (string, bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		sendErr := func(e error) {
			status := http.StatusBadGateway
			switch {
			case errors.Is(e, jfInvalid):
				status = 400
			case errors.Is(e, jfDenied):
				status = 403
			case errors.Is(e, jfSession):
				status = 401
			case errors.Is(e, jfUnknown):
				status = 404
			case errors.Is(e, jfBusy):
				status = 429
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": e.Error()})
		}
		route := strings.TrimPrefix(r.URL.Path, nativeJFPrefix)
		if r.URL.RawPath != "" || r.URL.Path == route {
			w.WriteHeader(404)
			return
		}
		post := false
		switch route {
		case "pair", "poll", "logout":
			post = true
		case "libraries", "titles":
		default:
			w.WriteHeader(404)
			return
		}
		method := "GET"
		if post {
			method = "POST"
		}
		if r.Method != method {
			w.Header().Set("Allow", method)
			w.WriteHeader(405)
			return
		}
		if j == nil || gate == nil || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			sendErr(jfDenied)
			return
		}
		scope, ok := gate(r, post)
		if !ok {
			sendErr(jfDenied)
			return
		}
		if _, e := nativeJFKey(scope); e != nil {
			sendErr(e)
			return
		}
		if r.URL.ForceQuery || (route != "titles" && r.URL.RawQuery != "") {
			sendErr(jfInvalid)
			return
		}
		if post {
			mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			b, e := io.ReadAll(io.LimitReader(r.Body, 65))
			if mt != "application/json" || e != nil || len(b) > 64 || string(bytes.TrimSpace(b)) != "{}" {
				sendErr(jfInvalid)
				return
			}
		} else if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			sendErr(jfInvalid)
			return
		}
		var output any
		var err error
		switch route {
		case "pair":
			output, err = j.pair(r.Context(), scope)
		case "poll":
			output, err = j.poll(r.Context(), scope)
		case "logout":
			err = j.revoke(scope)
			output = nativeJFPair{State: "disconnected"}
		case "libraries":
			var rows []nativeJFLibrary
			rows, err = j.libraries(r.Context(), scope)
			output = struct {
				Libraries []nativeJFLibrary `json:"libraries"`
			}{rows}
		case "titles":
			q, e := url.ParseQuery(r.URL.RawQuery)
			if e != nil || len(q["library"]) != 1 || len(q["page"]) > 1 || len(q) > 2 {
				sendErr(jfInvalid)
				return
			}
			for k := range q {
				if k != "page" && k != "library" {
					sendErr(jfInvalid)
					return
				}
			}
			page := 0
			if vs, yes := q["page"]; yes {
				page, e = strconv.Atoi(vs[0])
				if e != nil || strconv.Itoa(page) != vs[0] {
					sendErr(jfInvalid)
					return
				}
			}
			output, err = j.titles(r.Context(), scope, q.Get("library"), page)
		}
		if err != nil {
			sendErr(err)
			return
		}
		_ = json.NewEncoder(w).Encode(output)
	})
}
