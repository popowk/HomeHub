package main

// No public handler, background job, browser, login guessing or provisioning.
// The caller allocates one reader per authorized (user, HomeHub session, device)
// and discards it on logout or credential rotation. Registered addresses, keys
// and credentials originate in trusted server-owned state, never request fields.
import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

const nativeStatusLimit = 256 << 10
const nativeStatusID = 1 // One independent HTTP request per call; batches are never sent.

var (
	errNativeStatusAuth     = errors.New("device needs an authorized session")
	errNativeStatusDenied   = errors.New("device denied status access")
	errNativeStatusMissing  = errors.New("status API is unavailable on this device")
	errNativeStatusBusy     = errors.New("device requested a pause")
	errNativeStatusUpstream = errors.New("verified device connection unavailable")
	errNativeStatusReply    = errors.New("unexpected device status response")
	nativePBHVersion        = regexp.MustCompile("^[vV]?[0-9]{1,5}([.][0-9]{1,5}){1,3}([-+][a-zA-Z0-9.+-]{1,55})?$")
)

type nativeStatusRegistration struct {
	Addr    netip.AddrPort
	TLSName string
	Roots   *x509.CertPool // nil: normal system trust; non-nil: immutable clone per endpoint.
}

// The session holds precisely one credential. Closed/rejected sessions do not
// repeatedly send an invalid credential to the device. The short, bounded
// request is serialised so a burst of polls cannot cause 10 failed PBH logins.
type nativeStatusSession struct {
	ep         *nativeRegisteredHTTPS
	mu         sync.Mutex
	credential string
	blocked    error
}

// Keep credentials out of formatted diagnostics, including %#v.
func (*nativeStatusSession) String() string     { return "device status session (redacted)" }
func (s *nativeStatusSession) GoString() string { return s.String() }

func (s *nativeStatusSession) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.credential = ""
	s.blocked = errNativeStatusAuth
	s.ep.http.CloseIdleConnections()
}
func (s *nativeStatusSession) endAttempt(err error) error {
	if errors.Is(err, errNativeStatusAuth) || errors.Is(err, errNativeStatusDenied) || errors.Is(err, errNativeStatusBusy) {
		s.blocked = err
		s.credential = ""
		s.ep.http.CloseIdleConnections()
	}
	return err
}

type nativeOpenWrtStatusReader struct{ *nativeStatusSession }
type nativePBHStatusReader struct{ *nativeStatusSession }
type nativeOpenWrtStatus struct {
	UptimeSeconds    uint64 `json:"uptimeSeconds"`
	MemoryTotalBytes uint64 `json:"memoryTotalBytes"`
	MemoryFreeBytes  uint64 `json:"memoryFreeBytes"`
}
type nativePBHStatus struct {
	UptimeSeconds uint64 `json:"uptimeSeconds"`
	Version       string `json:"version,omitempty"`
}

func newNativeOpenWrtStatusReader(r nativeStatusRegistration, sid string) (*nativeOpenWrtStatusReader, error) {
	// rpcd issues 128-bit session IDs in hex. Never use the anonymous zero SID.
	if len(sid) != 32 || strings.Trim(sid, "0") == "" {
		return nil, errNativeStatusAuth
	}
	if _, e := hex.DecodeString(sid); e != nil {
		return nil, errNativeStatusAuth
	}
	ep, e := newNativeRegisteredHTTPS(r.Addr, r.TLSName, r.Roots)
	if e != nil {
		return nil, e
	}
	return &nativeOpenWrtStatusReader{&nativeStatusSession{ep: ep, credential: sid}}, nil
}
func newNativePBHStatusReader(r nativeStatusRegistration, token string) (*nativePBHStatusReader, error) {
	// A token is opaque. Never put it in the URL; reject invalid header bytes.
	if len(token) == 0 || len(token) > 2048 {
		return nil, errNativeStatusAuth
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 0x21 || token[i] > 0x7e {
			return nil, errNativeStatusAuth
		}
	}
	ep, e := newNativeRegisteredHTTPS(r.Addr, r.TLSName, r.Roots)
	if e != nil {
		return nil, e
	}
	return &nativePBHStatusReader{&nativeStatusSession{ep: ep, credential: token}}, nil
}

// Deliberately no generic URL, RPC method, incoming headers or upstream body
// passthrough. Portal callers only ever receive the fixed DTOs below.
func (s *nativeStatusSession) readResponse(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Cache-Control", "no-store")
	resp, e := s.ep.http.Do(req)
	if e != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		return errNativeStatusUpstream
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return errNativeStatusAuth
	case http.StatusForbidden:
		return errNativeStatusDenied
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return errNativeStatusMissing
	case http.StatusTooManyRequests:
		return errNativeStatusBusy
	default:
		return errNativeStatusUpstream
	}
	mt, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	enc := resp.Header.Values("Content-Encoding")
	if e != nil || mt != "application/json" || len(resp.Header.Values("Content-Type")) != 1 || (len(enc) != 0 && (len(enc) != 1 || !strings.EqualFold(enc[0], "identity"))) || resp.ContentLength > nativeStatusLimit {
		return errNativeStatusReply
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, nativeStatusLimit+1))
	if e != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		return errNativeStatusReply
	}
	if len(b) > nativeStatusLimit || !utf8.Valid(b) || json.Unmarshal(b, out) != nil {
		return errNativeStatusReply
	}
	return nil
}

// Status is the only OpenWrt operation: POST /ubus means a JSON-RPC read,
// not a mutation. rpcd's dedicated account needs only read.ubus.system=["info"].
func (s *nativeOpenWrtStatusReader) Status(ctx context.Context) (nativeOpenWrtStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero nativeOpenWrtStatus
	if s.blocked != nil {
		return zero, s.blocked
	}
	if e := ctx.Err(); e != nil {
		return zero, e
	}
	// Limits and SID format were checked at construction. No parameters come from the client.
	body, _ := json.Marshal(struct {
		Version string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  [4]any `json:"params"`
	}{"2.0", nativeStatusID, "call", [4]any{s.credential, "system", "info", struct{}{}}})
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, s.ep.origin+"/ubus", bytes.NewReader(body))
	if e != nil {
		return zero, errNativeRegistration
	}
	req.Header.Set("Content-Type", "application/json")
	var env struct {
		Version string            `json:"jsonrpc"`
		ID      *int              `json:"id"`
		Result  []json.RawMessage `json:"result"`
		Error   *struct {
			Code *int `json:"code"`
		} `json:"error"`
	}
	if e = s.readResponse(req, &env); e != nil {
		return zero, s.endAttempt(e)
	}
	if env.Version != "2.0" || env.ID == nil || *env.ID != nativeStatusID {
		return zero, errNativeStatusReply
	}
	if env.Error != nil {
		if env.Error.Code == nil || env.Result != nil {
			return zero, errNativeStatusReply
		}
		switch *env.Error.Code {
		case -32001:
			return zero, s.endAttempt(errNativeStatusAuth)
		case -32002:
			return zero, s.endAttempt(errNativeStatusDenied)
		case -32000, -32601:
			return zero, errNativeStatusMissing
		default:
			return zero, errNativeStatusUpstream
		}
	}
	var code *int
	if len(env.Result) < 1 || len(env.Result) > 2 || json.Unmarshal(env.Result[0], &code) != nil || code == nil {
		return zero, errNativeStatusReply
	}
	switch *code {
	case 0:
	case 6:
		return zero, s.endAttempt(errNativeStatusDenied)
	case 3, 4:
		return zero, errNativeStatusMissing
	default:
		return zero, errNativeStatusUpstream
	}
	var info struct {
		Uptime *uint64 `json:"uptime"`
		Memory *struct {
			Total *uint64 `json:"total"`
			Free  *uint64 `json:"free"`
		} `json:"memory"`
	}
	if len(env.Result) != 2 || json.Unmarshal(env.Result[1], &info) != nil || info.Uptime == nil || info.Memory == nil || info.Memory.Total == nil || *info.Memory.Total == 0 || info.Memory.Free == nil || *info.Memory.Free > *info.Memory.Total {
		return zero, errNativeStatusReply
	}
	return nativeOpenWrtStatus{*info.Uptime, *info.Memory.Total, *info.Memory.Free}, nil
}

// Status is PBH's documented USER_READ endpoint only. A WebUI token may have
// additional rights upstream; this reader cannot exercise them or return them.
func (s *nativePBHStatusReader) Status(ctx context.Context) (nativePBHStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero nativePBHStatus
	if s.blocked != nil {
		return zero, s.blocked
	}
	if e := ctx.Err(); e != nil {
		return zero, e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, s.ep.origin+"/api/general/status", nil)
	if e != nil {
		return zero, errNativeRegistration
	}
	req.Header.Set("Authorization", "Bearer "+s.credential)
	var msg struct {
		Success *bool `json:"success"`
		Data    *struct {
			PBH *struct {
				Uptime  *uint64 `json:"uptime"`
				Version string  `json:"version"`
			} `json:"peerbanhelper"`
		} `json:"data"`
	}
	if e = s.readResponse(req, &msg); e != nil {
		return zero, s.endAttempt(e)
	}
	if msg.Success == nil {
		return zero, errNativeStatusReply
	}
	if !*msg.Success {
		return zero, errNativeStatusUpstream
	}
	if msg.Data == nil || msg.Data.PBH == nil || msg.Data.PBH.Uptime == nil {
		return zero, errNativeStatusReply
	}
	out := nativePBHStatus{UptimeSeconds: *msg.Data.PBH.Uptime}
	if nativePBHVersion.MatchString(msg.Data.PBH.Version) {
		out.Version = msg.Data.PBH.Version
	}
	return out, nil
}
