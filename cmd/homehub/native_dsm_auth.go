package main

// Minimal Synology File Station official API authorization. This is a worker
// building block, not an HTTP handler or a generic DSM client.
// Source: Synology DSM Login Web API Guide (April 2023), pp. 4, 13–18.
import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	dsmAuthAPI      = "SYNO.API.Auth"
	dsmWorkspaceTTL = 15 * time.Minute
)

var (
	errDSMOTPRequired = errors.New("File Station login requires the current verification code")
	errDSMOTPRejected = errors.New("File Station did not accept the verification code")
)

type nativeDSMAuth struct {
	reg nativeStatusRegistration
	ep  *nativeRegisteredHTTPS
}

type nativeDSMSession struct {
	client *nativeDSMAuth
	reader *nativeDSMListingReader
	mu     sync.Mutex
	timer  *time.Timer
}

func newNativeDSMAuth(reg nativeStatusRegistration) (*nativeDSMAuth, error) {
	ep, e := newNativeRegisteredHTTPS(reg.Addr, reg.TLSName, reg.Roots)
	if e != nil {
		return nil, e
	}
	return &nativeDSMAuth{reg, ep}, nil
}
func (*nativeDSMSession) String() string     { return "File Station session (redacted)" }
func (s *nativeDSMSession) GoString() string { return s.String() }

func (a *nativeDSMAuth) Login(ctx context.Context, user, password, otp string) (*nativeDSMSession, error) {
	credentialOK := func(x string, max int) bool {
		return x != "" && len(x) <= max && utf8.ValidString(x) && strings.IndexFunc(x, unicode.IsControl) == -1
	}
	if !credentialOK(user, 512) || !credentialOK(password, 4096) {
		return nil, errNativeStatusAuth
	}
	if otp != "" && (len(otp) != 6 || strings.Trim(otp, "0123456789") != "") {
		return nil, errDSMOTPRejected
	}
	// Verify both APIs' exact documented shape before sending account details.
	query := url.Values{"api": {"SYNO.API.Info"}, "version": {"1"}, "method": {"query"}, "query": {dsmAuthAPI + "," + dsmListAPI}}
	var apis map[string]struct {
		Path   string
		Min    int    `json:"minVersion"`
		Max    int    `json:"maxVersion"`
		Format string `json:"requestFormat"`
	}
	e := a.post(ctx, dsmListCGI, query, &apis)
	if errors.Is(e, errNativeStatusMissing) {
		e = a.post(ctx, dsmDiscovery, query, &apis)
	}
	if e != nil {
		return nil, e
	}
	auth, list := apis[dsmAuthAPI], apis[dsmListAPI]
	if auth.Path != "entry.cgi" || auth.Min < 1 || auth.Min > 6 || auth.Max < 6 || auth.Format != "" ||
		list.Path != "entry.cgi" || list.Min < 1 || list.Min > 2 || list.Max < 2 || list.Format != "JSON" {
		return nil, errNativeStatusMissing
	}
	form := url.Values{"api": {dsmAuthAPI}, "version": {"6"}, "method": {"login"}, "session": {"FileStation"},
		"format": {"sid"}, "enable_syno_token": {"yes"}, "account": {user}, "passwd": {password}}
	if otp != "" {
		form.Set("otp_code", otp)
	}
	var data struct {
		SID   string
		Token string `json:"synotoken"`
	}
	e = a.post(ctx, dsmListCGI, form, &data)
	clear(form)
	if e != nil {
		return nil, e
	}
	if data.Token == "" {
		// Refuse a degraded session when DSM does not provide the requested token.
		if data.SID != "" {
			stop, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = a.logout(stop, data.SID, "")
			cancel()
		}
		return nil, errNativeStatusReply
	}
	r, e := newNativeDSMListingReader(a.reg, data.SID, data.Token, time.Now().Add(dsmWorkspaceTTL))
	if e != nil {
		return nil, e
	}
	r.discovered = true // Validated File Station v2 before login using the same registered target.
	session := &nativeDSMSession{client: a, reader: r}
	session.mu.Lock()
	session.timer = time.AfterFunc(time.Until(r.until), func() { _ = session.Close(context.Background()) })
	session.mu.Unlock()
	return session, nil
}

func (s *nativeDSMSession) Folders(ctx context.Context, handle string, offset, limit int) (nativeDSMPage, error) {
	return s.reader.Folders(ctx, handle, offset, limit)
}

func (s *nativeDSMSession) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.mu.Unlock()
	r := s.reader
	r.s.mu.Lock()
	sid, token := r.s.credential, r.token
	r.clearLocked(errNativeStatusAuth) // local logout is unconditional and idempotent
	r.s.mu.Unlock()
	if sid == "" {
		return nil
	}
	closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return s.client.logout(closeCtx, sid, token)
}
func (a *nativeDSMAuth) logout(ctx context.Context, sid, token string) error {
	form := url.Values{"api": {dsmAuthAPI}, "version": {"6"}, "method": {"logout"}, "session": {"FileStation"}, "_sid": {sid}}
	if token != "" {
		form.Set("SynoToken", token)
	}
	e := a.post(ctx, dsmListCGI, form, nil)
	clear(form)
	return e
}
func (a *nativeDSMAuth) post(ctx context.Context, path string, form url.Values, out any) error {
	if path != dsmListCGI && path != dsmDiscovery {
		return errNativeRegistration
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, a.ep.origin+path, strings.NewReader(form.Encode()))
	if e != nil {
		return errNativeRegistration
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", a.ep.origin)
	var env struct {
		OK    *bool `json:"success"`
		Data  json.RawMessage
		Error *struct{ Code int }
	}
	s := nativeStatusSession{ep: a.ep}
	if e = s.readResponse(req, &env); e != nil {
		return e
	}
	if env.OK == nil {
		return errNativeStatusReply
	}
	if !*env.OK {
		if env.Error == nil {
			return errNativeStatusReply
		}
		switch env.Error.Code {
		case 102, 103, 104:
			return errNativeStatusMissing
		case 403, 406:
			return errDSMOTPRequired
		case 404:
			return errDSMOTPRejected
		case 105, 401, 402, 407:
			return errNativeStatusDenied
		case 106, 107, 119, 400, 408, 409, 410:
			return errNativeStatusAuth
		default:
			return errNativeStatusUpstream
		}
	}
	if env.Error != nil {
		return errNativeStatusReply
	}
	if out == nil {
		return nil
	}
	if len(env.Data) == 0 || env.Data[0] != '{' || json.Unmarshal(env.Data, out) != nil {
		return errNativeStatusReply
	}
	return nil
}
