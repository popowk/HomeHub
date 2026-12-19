package main

// Native File Station directory navigation. No forwarding, device login,
// file I/O or HTTP handler. Construct one reader per authorized
// (HomeHub user, HomeHub session, registered DSM device, File Station session).
import (
	"container/list"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	dsmDiscovery = "/webapi/query.cgi"
	dsmListCGI   = "/webapi/entry.cgi"
	dsmListAPI   = "SYNO.FileStation.List"
	dsmMaxPage   = 50
	dsmMaxOffset = 1000000
	dsmMaxNodes  = 256
)

var (
	errDSMFolder = errors.New("folder selection expired or is not available in this session")
	errDSMPage   = errors.New("invalid directory page")
)

type nativeDSMFolder struct {
	Name   string `json:"name"`
	Handle string `json:"handle"`
}

type nativeDSMPage struct {
	Folders    []nativeDSMFolder `json:"folders"`
	NextOffset *int              `json:"nextOffset,omitempty"`
}

// exp comes from a trusted authorization broker, not the browser. This
// reader never keeps its local grant longer than fifteen minutes; DSM still
// checks its own session, application privileges and shared-folder ACLs.
type nativeDSMListingReader struct {
	s          *nativeStatusSession
	token      string
	until      time.Time
	discovered bool
	nodes      map[string]*list.Element // opaque handle -> registered node
	byPath     map[string]*list.Element
	lru        list.List
}

func (*nativeDSMListingReader) String() string     { return "File Station directory reader (redacted)" }
func (s *nativeDSMListingReader) GoString() string { return s.String() }

func newNativeDSMListingReader(reg nativeStatusRegistration, sid, synoToken string, exp time.Time) (*nativeDSMListingReader, error) {
	validSecret := func(s string) bool {
		if s == "" || len(s) > 2048 {
			return false
		}
		for i := 0; i < len(s); i++ {
			if s[i] < '!' || s[i] > '~' {
				return false
			}
		}
		return true
	}
	now := time.Now()
	if !validSecret(sid) || (synoToken != "" && !validSecret(synoToken)) || !exp.After(now) {
		return nil, errNativeStatusAuth
	}
	if cap := now.Add(15 * time.Minute); exp.After(cap) {
		exp = cap
	}
	ep, e := newNativeRegisteredHTTPS(reg.Addr, reg.TLSName, reg.Roots)
	if e != nil {
		return nil, e
	}
	return &nativeDSMListingReader{s: &nativeStatusSession{ep: ep, credential: sid}, token: synoToken, until: exp,
		nodes: map[string]*list.Element{}, byPath: map[string]*list.Element{}}, nil
}

func (r *nativeDSMListingReader) clearLocked(e error) {
	r.s.credential, r.token, r.s.blocked = "", "", e
	clear(r.nodes)
	clear(r.byPath)
	r.lru.Init()
	r.s.ep.http.CloseIdleConnections()
}
func (r *nativeDSMListingReader) Close() {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.clearLocked(errNativeStatusAuth)
}

// Select "" to list the user's accessible shares. For subdirectories the only
// input accepted is a handle already emitted by this reader. No request field
// can select an API, method, path, host, origin, cookie, TLS name or transport.
func (r *nativeDSMListingReader) Folders(ctx context.Context, handle string, offset, limit int) (nativeDSMPage, error) {
	var empty nativeDSMPage
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return empty, e
	}
	if r.s.blocked != nil {
		return empty, r.s.blocked
	}
	if !time.Now().Before(r.until) {
		r.clearLocked(errNativeStatusAuth)
		return empty, errNativeStatusAuth
	}
	if offset < 0 || offset > dsmMaxOffset || limit < 1 || limit > dsmMaxPage {
		return empty, errDSMPage
	}
	var parent string
	if handle != "" {
		if len(handle) > 64 {
			return empty, errDSMFolder
		}
		node := r.nodes[handle]
		if node == nil {
			return empty, errDSMFolder
		}
		r.lru.MoveToFront(node)
		parent = node.Value.(dsmNavigation).path
	}
	// Do not cache authentication failures, forged discovery paths, or transport errors as success.
	if !r.discovered {
		var data map[string]struct {
			Path   string `json:"path"`
			Min    int    `json:"minVersion"`
			Max    int    `json:"maxVersion"`
			Format string `json:"requestFormat"`
		}
		form := url.Values{"api": {"SYNO.API.Info"}, "version": {"1"}, "method": {"query"}, "query": {dsmListAPI}}
		err := r.post(ctx, dsmListCGI, form, &data)
		if err == errNativeStatusMissing {
			// Older documented discovery alias: no authorization or non-query values are sent.
			err = r.post(ctx, dsmDiscovery, form, &data)
		}
		if err != nil {
			return empty, r.applyError(err)
		}
		d, ok := data[dsmListAPI]
		// Only FileStation v2's documented entry.cgi shape is implemented.
		// Never use the discovery-provided value as an URL, even on the same NAS.
		if !ok || d.Path != "entry.cgi" || d.Min < 1 || d.Min > 2 || d.Max < 2 || d.Format != "JSON" {
			r.clearLocked(errNativeStatusMissing)
			return empty, errNativeStatusMissing
		}
		r.discovered = true
	}
	if !time.Now().Before(r.until) {
		r.clearLocked(errNativeStatusAuth)
		return empty, errNativeStatusAuth
	}
	form := url.Values{"api": {dsmListAPI}, "version": {"2"}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}, "_sid": {r.s.credential}}
	if r.token != "" {
		form.Set("SynoToken", r.token)
	}
	if parent == "" {
		form.Set("method", "list_share")
	} else {
		form.Set("method", "list")
		path, _ := json.Marshal(parent)
		form.Set("folder_path", string(path))
		form.Set("filetype", `"dir"`)
	}
	var data struct {
		Offset *int                `json:"offset"`
		Total  *int                `json:"total"`
		Shares []dsmNamedDirectory `json:"shares"`
		Files  []dsmNamedDirectory `json:"files"`
	}
	if e := r.post(ctx, dsmListCGI, form, &data); e != nil {
		return empty, r.applyError(e)
	}
	items := data.Shares
	if parent != "" {
		if data.Shares != nil {
			return empty, errNativeStatusReply
		}
		items = data.Files
	} else if data.Files != nil {
		return empty, errNativeStatusReply
	}
	if items == nil || len(items) > limit || data.Offset == nil || *data.Offset != offset || data.Total == nil || *data.Total < 0 || (len(items) > 0 && *data.Total < offset+len(items)) || (len(items) == 0 && *data.Total > offset) {
		return empty, errNativeStatusReply
	}
	if !time.Now().Before(r.until) {
		r.clearLocked(errNativeStatusAuth)
		return empty, errNativeStatusAuth
	}
	seen := map[string]bool{}
	for _, f := range items {
		if !f.Dir || !dsmSafeName(f.Name) || len(f.Path) > 2048 || f.Path != parent+"/"+f.Name || seen[f.Path] {
			return empty, errNativeStatusReply
		}
		seen[f.Path] = true
	}
	out := nativeDSMPage{Folders: make([]nativeDSMFolder, 0, len(items))}
	for _, f := range items {
		out.Folders = append(out.Folders, nativeDSMFolder{Name: f.Name, Handle: r.remember(f.Path)})
	}
	if next := offset + len(items); next < *data.Total && next <= dsmMaxOffset {
		out.NextOffset = &next
	}
	return out, nil
}

type dsmNamedDirectory struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Dir  bool   `json:"isdir"`
}

func dsmSafeName(s string) bool {
	if s == "" || len(s) > 255 || !utf8.ValidString(s) || s == "." || s == ".." || strings.ContainsAny(s, "/\\%") {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == '\u2028' || c == '\u2029' {
			return false
		}
	}
	return true
}

type dsmNavigation struct{ path, id string }

func (r *nativeDSMListingReader) remember(path string) string {
	if e := r.byPath[path]; e != nil {
		r.lru.MoveToFront(e)
		return e.Value.(dsmNavigation).id
	}
	if r.lru.Len() >= dsmMaxNodes {
		e := r.lru.Back()
		old := e.Value.(dsmNavigation)
		delete(r.nodes, old.id)
		delete(r.byPath, old.path)
		r.lru.Remove(e)
	}
	id := rand.Text()
	e := r.lru.PushFront(dsmNavigation{path, id})
	r.nodes[id], r.byPath[path] = e, e
	return id
}

func (r *nativeDSMListingReader) applyError(e error) error {
	switch e {
	case errNativeStatusAuth, errNativeStatusDenied, errNativeStatusBusy:
		r.clearLocked(e)
	}
	return e
}

func (r *nativeDSMListingReader) post(ctx context.Context, path string, form url.Values, out any) error {
	if path != dsmDiscovery && path != dsmListCGI {
		return errNativeRegistration
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, r.s.ep.origin+path, strings.NewReader(form.Encode()))
	if e != nil {
		return errNativeRegistration
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var env struct {
		OK    *bool           `json:"success"`
		Data  json.RawMessage `json:"data"`
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if e = r.s.readResponse(req, &env); e != nil {
		return e
	}
	if env.OK == nil {
		return errNativeStatusReply
	}
	if !*env.OK {
		if env.Error == nil || env.Error.Code == 0 {
			return errNativeStatusReply
		}
		switch env.Error.Code {
		case 102, 103, 104:
			return errNativeStatusMissing
		case 105, 403:
			return errNativeStatusDenied
		case 106, 107, 119:
			return errNativeStatusAuth
		case 408:
			return errDSMFolder
		default:
			return errNativeStatusUpstream
		}
	}
	if env.Error != nil || len(env.Data) == 0 || env.Data[0] != '{' || json.Unmarshal(env.Data, out) != nil {
		return errNativeStatusReply
	}
	return nil
}
