package main

// Upstream auth for one registered HTTPS OpenWrt rpcd endpoint. This only uses
// the official session login/destroy and typed system.info read operations.
// No browser credential extraction, raw RPC selector, UCI command, or password
// storage. ACL decisions remain with rpcd and are never retried with new rights.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var errNativeAuthInput = errors.New("invalid device sign-in arguments")

type nativeOpenWrtGrant struct {
	reader *nativeOpenWrtStatusReader
	sid    string
	until  time.Time
}

func (*nativeOpenWrtGrant) String() string   { return "OpenWrt session (redacted)" }
func (*nativeOpenWrtGrant) GoString() string { return "OpenWrt session (redacted)" }
func validNativeCredential(s string, cap int) bool {
	return s != "" && len(s) <= cap && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}
func newNativeOpenWrtGrant(ctx context.Context, reg nativeStatusRegistration, user, password string) (*nativeOpenWrtGrant, error) {
	if !validNativeCredential(user, 128) || !validNativeCredential(password, 1024) {
		return nil, errNativeAuthInput
	}
	ep, e := newNativeRegisteredHTTPS(reg.Addr, reg.TLSName, reg.Roots)
	if e != nil {
		return nil, e
	}
	defer ep.http.CloseIdleConnections()
	// rpcd's documented anonymous selector is used only for establishing an
	// authenticated session. The status reader rejects it for every data request.
	auth := &nativeStatusSession{ep: ep}
	raw, e := auth.openWrtOp(ctx, "login", "", &openWrtLogin{user, password})
	if e != nil {
		return nil, e
	}
	var login struct {
		SID     string `json:"ubus_rpc_session"`
		Expires uint64 `json:"expires"`
	}
	if json.Unmarshal(raw, &login) != nil || login.Expires == 0 {
		return nil, errNativeStatusReply
	}
	reader, e := newNativeOpenWrtStatusReader(reg, login.SID)
	if e != nil {
		return nil, e
	}
	return &nativeOpenWrtGrant{reader: reader, sid: login.SID, until: time.Now().Add(time.Duration(min(login.Expires, 15*60)) * time.Second)}, nil
}
func (g *nativeOpenWrtGrant) logout(ctx context.Context) {
	if g == nil {
		return
	}
	sid := g.sid
	g.sid = ""
	g.reader.Close()
	if sid != "" {
		_, _ = g.reader.openWrtOp(ctx, "destroy", sid, nil)
		g.reader.ep.http.CloseIdleConnections()
	}
}

type openWrtLogin struct {
	User     string `json:"username"`
	Password string `json:"password"`
}

// Only the three fixed calls below are available. The status reader holds
// the session lock and always supplies its own validated credential.
func (s *nativeStatusSession) openWrtOp(ctx context.Context, op, sid string, login *openWrtLogin) (json.RawMessage, error) {
	object := "session"
	var opt any = struct{}{}
	switch op {
	case "info":
		if s.credential == "" {
			return nil, errNativeStatusAuth
		}
		object, sid = "system", s.credential
	case "login":
		if login == nil {
			return nil, errNativeAuthInput
		}
		sid, opt = strings.Repeat("0", 32), login
	case "destroy":
		if sid == "" || sid == strings.Repeat("0", 32) {
			return nil, errNativeStatusAuth
		}
	default:
		return nil, errNativeAuthInput
	}
	body, e := json.Marshal(struct {
		Version string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  [4]any `json:"params"`
	}{"2.0", nativeStatusID, "call", [4]any{sid, object, op, opt}})
	if e != nil {
		return nil, errNativeAuthInput
	}
	if op != "info" {
		// Keep the HTTP reader independent of the temporary login buffer.
		data := bytes.Clone(body)
		clear(body)
		body = data
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, s.ep.origin+"/ubus", bytes.NewReader(body))
	if e != nil {
		return nil, errNativeRegistration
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
		return nil, e
	}
	if env.Version != "2.0" || env.ID == nil || *env.ID != nativeStatusID {
		return nil, errNativeStatusReply
	}
	if env.Error != nil {
		if env.Result != nil {
			return nil, errNativeStatusReply
		}
		if env.Error.Code == nil {
			if op == "info" {
				return nil, errNativeStatusReply
			}
			return nil, errNativeStatusUpstream
		}
		switch *env.Error.Code {
		case -32001:
			if op == "info" {
				return nil, errNativeStatusAuth
			}
			return nil, errNativeStatusDenied
		case -32002:
			return nil, errNativeStatusDenied
		case -32000, -32601:
			return nil, errNativeStatusMissing
		default:
			return nil, errNativeStatusUpstream
		}
	}
	var code *int
	if len(env.Result) == 0 || len(env.Result) > 2 || json.Unmarshal(env.Result[0], &code) != nil || code == nil {
		return nil, errNativeStatusReply
	}
	switch *code {
	case 0:
	case 6:
		return nil, errNativeStatusDenied
	case 3, 4:
		return nil, errNativeStatusMissing
	default:
		return nil, errNativeStatusUpstream
	}
	if op == "destroy" {
		return nil, nil
	}
	if len(env.Result) != 2 {
		return nil, errNativeStatusReply
	}
	return env.Result[1], nil
}
