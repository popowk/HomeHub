package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const nativeStatusFakeSID = "1234567890abcdef1234567890abcdef"
const nativeStatusFakeToken = "fixture-PBH-token"
const nativeStatusOWOK = `{"jsonrpc":"2.0","id":1,"result":[0,{"uptime":125,"memory":{"total":1024,"free":512,"cached":19},"localtime":100,"other_private":"DO-NOT-EXPORT"}]}`
const nativeStatusPBHOK = `{"success":true,"message":"DO-NOT-EXPORT","data":{"jvm":{"args":["private"]},"system":{"client_ip":"private"},"peerbanhelper":{"version":"8.3.1-beta.1","uptime":0,"data_dir":"/private/place","commit_id":"secret"}}}`

func nativeStatusFixture(t *testing.T, h http.Handler) nativeStatusRegistration {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	ap, e := netip.ParseAddrPort(srv.Listener.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	return nativeStatusRegistration{Addr: ap, Roots: roots}
}
func TestNativeStatusFixedCallsAndProjection(t *testing.T) {
	var n atomic.Int32
	reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if r.TLS == nil || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Accept") != "application/json" {
			t.Error("unregistered request metadata")
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.URL.Path {
		case "/ubus":
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "" {
				t.Error("wrong ubus method/headers")
			}
			b, _ := io.ReadAll(r.Body)
			var actual, expected any
			if json.Unmarshal(b, &actual) != nil {
				t.Error("not JSON")
				return
			}
			_ = json.Unmarshal([]byte(`{"jsonrpc":"2.0","id":1,"method":"call","params":["`+nativeStatusFakeSID+`","system","info",{}]}`), &expected)
			if !reflect.DeepEqual(expected, actual) {
				t.Error("unexpected RPC object/method/body")
			}
			_, _ = io.WriteString(w, nativeStatusOWOK)
		case "/api/general/status":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+nativeStatusFakeToken || r.ContentLength != 0 {
				t.Error("wrong PBH method, body or authorization")
			}
			_, _ = io.WriteString(w, nativeStatusPBHOK)
		default:
			t.Error("unexpected route")
			http.NotFound(w, r)
		}
	}))
	o, e := newNativeOpenWrtStatusReader(reg, nativeStatusFakeSID)
	if e != nil {
		t.Fatal(e)
	}
	defer o.Close()
	p, e := newNativePBHStatusReader(reg, nativeStatusFakeToken)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	ow, e := o.Status(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if ow != (nativeOpenWrtStatus{125, 1024, 512}) {
		t.Fatal(ow)
	}
	ps, e := p.Status(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if ps != (nativePBHStatus{0, "8.3.1-beta.1"}) {
		t.Fatal(ps)
	}
	a, _ := json.Marshal(ow)
	b, _ := json.Marshal(ps)
	if string(a) != `{"uptimeSeconds":125,"memoryTotalBytes":1024,"memoryFreeBytes":512}` || string(b) != `{"uptimeSeconds":0,"version":"8.3.1-beta.1"}` || n.Load() != 2 {
		t.Fatal("non-projected DTO or extra request")
	}
	for _, v := range []any{o, p} {
		printed := fmt.Sprintf("%v %+v %#v", v, v, v)
		if strings.Contains(printed, nativeStatusFakeSID) || strings.Contains(printed, nativeStatusFakeToken) {
			t.Fatal("credential in diagnostics")
		}
		b, e := json.Marshal(v)
		if e != nil || string(b) != "{}" {
			t.Fatal("reader secrets are serializable")
		}
	}
}
func TestNativeStatusReplyValidation(t *testing.T) {
	cases := []struct {
		name, body string
		pbh        bool
		want       error
	}{
		{"ubus wrong id", strings.Replace(nativeStatusOWOK, `"id":1`, `"id":2`, 1), false, errNativeStatusReply},
		{"ubus null id", strings.Replace(nativeStatusOWOK, `"id":1`, `"id":null`, 1), false, errNativeStatusReply},
		{"ubus string id", strings.Replace(nativeStatusOWOK, `"id":1`, `"id":"1"`, 1), false, errNativeStatusReply},
		{"ubus bad protocol", strings.Replace(nativeStatusOWOK, "2.0", "1.0", 1), false, errNativeStatusReply},
		{"ubus null status", strings.Replace(nativeStatusOWOK, "[0,", "[null,", 1), false, errNativeStatusReply},
		{"ubus no data", `{"jsonrpc":"2.0","id":1,"result":[0]}`, false, errNativeStatusReply},
		{"ubus denied code", `{"jsonrpc":"2.0","id":1,"result":[6]}`, false, errNativeStatusDenied},
		{"ubus unknown method", `{"jsonrpc":"2.0","id":1,"result":[3]}`, false, errNativeStatusMissing},
		{"ubus expired JSON-RPC", `{"jsonrpc":"2.0","id":1,"error":{"code":-32001,"message":"PRIVATE"}}`, false, errNativeStatusAuth},
		{"ubus ACL JSON-RPC", `{"jsonrpc":"2.0","id":1,"error":{"code":-32002,"message":"PRIVATE"}}`, false, errNativeStatusDenied},
		{"ubus ambiguous envelope", strings.Replace(nativeStatusOWOK, `"result":`, `"error":{"code":-32002},"result":`, 1), false, errNativeStatusReply},
		{"ubus missing memory", `{"jsonrpc":"2.0","id":1,"result":[0,{"uptime":3,"memory":{}}]}`, false, errNativeStatusReply},
		{"ubus impossible free", strings.Replace(nativeStatusOWOK, "512", "1025", 1), false, errNativeStatusReply},
		{"ubus negative uptime", strings.Replace(nativeStatusOWOK, "125", "-5", 1), false, errNativeStatusReply},
		{"pbh missing success", strings.Replace(nativeStatusPBHOK, "success", "absent", 1), true, errNativeStatusReply},
		{"pbh upstream error", `{"success":false,"message":"PRIVATE!"}`, true, errNativeStatusUpstream},
		{"pbh malformed shape", `{"success":true,"data":null}`, true, errNativeStatusReply},
		{"pbh absent uptime", `{"success":true,"data":{"peerbanhelper":{"version":"1.23.4"}}}`, true, errNativeStatusReply},
		{"pbh injected version omitted", strings.Replace(nativeStatusPBHOK, "8.3.1-beta.1", "<private>/secret", 1), true, nil},
		{"pbh trailing data", nativeStatusPBHOK + "{}", true, errNativeStatusReply},
		{"pbh negative", strings.Replace(nativeStatusPBHOK, `"uptime":0`, `"uptime":-9`, 1), true, errNativeStatusReply},
		{"wrong protocol fixture", nativeStatusOWOK, true, errNativeStatusReply},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			var e error
			if tc.pbh {
				p, err := newNativePBHStatusReader(reg, nativeStatusFakeToken)
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				var v nativePBHStatus
				v, e = p.Status(t.Context())
				if e == nil && v.Version != "" {
					t.Fatal("unsafe version copied")
				}
				if e != nil && v != (nativePBHStatus{}) {
					t.Fatal("partial data on failure")
				}
			} else {
				o, err := newNativeOpenWrtStatusReader(reg, nativeStatusFakeSID)
				if err != nil {
					t.Fatal(err)
				}
				defer o.Close()
				var v nativeOpenWrtStatus
				v, e = o.Status(t.Context())
				if e != nil && v != (nativeOpenWrtStatus{}) {
					t.Fatal("partial data")
				}
			}
			if !errors.Is(e, tc.want) {
				t.Fatalf("got %v ; want %v", e, tc.want)
			}
		})
	}
}

func TestNativeStatusTransportAndScope(t *testing.T) {
	var hits atomic.Int32
	reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, nativeStatusPBHOK)
	}))
	for _, reg := range []nativeStatusRegistration{{Addr: netip.MustParseAddrPort("203.0.113.4:443")}, {Addr: netip.MustParseAddrPort("127.0.0.1:0")}, {Addr: reg.Addr, TLSName: "http://other.test"}, {Addr: reg.Addr, TLSName: "192.168.4.2"}, {Addr: reg.Addr, TLSName: "bad/path"}} {
		_, e := newNativePBHStatusReader(reg, "fixture")
		if !errors.Is(e, errNativeRegistration) {
			t.Fatal("unsafe registration accepted", reg.Addr, e)
		}
	}
	for _, v := range []string{"", strings.Repeat("0", 32), strings.Repeat("f", 31), strings.Repeat("z", 32), nativeStatusFakeSID + "!"} {
		if _, e := newNativeOpenWrtStatusReader(reg, v); !errors.Is(e, errNativeStatusAuth) {
			t.Error("accepted invalid SID")
		}
	}
	for _, v := range []string{"", "a\r\nb", "a b", "a\t", "\x00", strings.Repeat("x", 2049)} {
		if _, e := newNativePBHStatusReader(reg, v); !errors.Is(e, errNativeStatusAuth) {
			t.Error("accepted invalid token")
		}
	}
	for _, cfg := range []nativeStatusRegistration{{Addr: reg.Addr, Roots: x509.NewCertPool()}, {Addr: reg.Addr, TLSName: "fixture.invalid", Roots: reg.Roots}} {
		r, e := newNativePBHStatusReader(cfg, nativeStatusFakeToken)
		if e != nil {
			t.Fatal(e)
		}
		_, e = r.Status(t.Context())
		r.Close()
		if !errors.Is(e, errNativeStatusUpstream) {
			t.Fatal("untrusted certificate/name accepted")
		}
	}
	if hits.Load() != 0 {
		t.Error("credential sent before verifying TLS")
	}
	p, e := newNativePBHStatusReader(reg, nativeStatusFakeToken)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e = p.Status(ctx); !errors.Is(e, context.Canceled) {
		t.Fatal("ignored cancellation", e)
	}
	p.Close()
	p.Close()
	if _, e = p.Status(t.Context()); !errors.Is(e, errNativeStatusAuth) || hits.Load() != 0 {
		t.Fatal("closed reader allowed a request")
	}
}
func TestNativeStatusHTTPBoundary(t *testing.T) {
	cases := []struct {
		name                    string
		status                  int
		content, encoding, body string
		want                    error
	}{
		{"redirect", 307, "text/html", "", "PRIVATE", errNativeStatusUpstream}, {"unauthorized", 401, "application/json", "", "PRIVATE", errNativeStatusAuth},
		{"forbidden", 403, "application/json", "", "PRIVATE", errNativeStatusDenied}, {"missing", 404, "text/html", "", "PRIVATE", errNativeStatusMissing}, {"backoff", 429, "text/plain", "", "PRIVATE", errNativeStatusBusy},
		{"HTML login", 200, "text/html", "", nativeStatusPBHOK, errNativeStatusReply}, {"compressed", 200, "application/json", "gzip", nativeStatusPBHOK, errNativeStatusReply},
		{"large chunked", 200, "application/json", "", strings.Repeat(" ", nativeStatusLimit+1), errNativeStatusReply}, {"invalid UTF8", 200, "application/json", "", nativeStatusPBHOK + "\xff", errNativeStatusReply},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.URL.Path != "/api/general/status" {
					t.Error("redirect followed")
					return
				}
				w.Header().Set("Content-Type", tc.content)
				if tc.encoding != "" {
					w.Header().Set("Content-Encoding", tc.encoding)
				}
				if tc.status == 307 {
					w.Header().Set("Location", "/do-not-follow")
				}
				w.WriteHeader(tc.status)
				w.(http.Flusher).Flush()
				_, _ = io.WriteString(w, tc.body)
			}))
			p, e := newNativePBHStatusReader(reg, nativeStatusFakeToken)
			if e != nil {
				t.Fatal(e)
			}
			defer p.Close()
			v, e := p.Status(t.Context())
			if !errors.Is(e, tc.want) || v != (nativePBHStatus{}) || hits.Load() != 1 {
				t.Fatal(v, e, hits.Load())
			}
		})
	}
}
func TestNativeStatusDoNotRepeatFailedPBHAuth(t *testing.T) {
	var hits atomic.Int32
	reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); http.Error(w, "private", 401) }))
	p, e := newNativePBHStatusReader(reg, nativeStatusFakeToken)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	var group sync.WaitGroup
	for range 15 {
		group.Go(func() {
			_, e := p.Status(t.Context())
			if !errors.Is(e, errNativeStatusAuth) {
				t.Error(e)
			}
		})
	}
	group.Wait()
	if hits.Load() != 1 {
		t.Fatalf("%d failed auth attempts", hits.Load())
	}
}
func TestNativeStatusIndependentCredentials(t *testing.T) {
	var hits [2]atomic.Int32
	for i := 0; i < 2; i++ {
		token := fmt.Sprintf("private-device-%d", i)
		reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits[i].Add(1)
			if r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("credential crossed devices")
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, nativeStatusPBHOK)
		}))
		p, e := newNativePBHStatusReader(reg, token)
		if e != nil {
			t.Fatal(e)
		}
		defer p.Close()
		if _, e = p.Status(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	if hits[0].Load() != 1 || hits[1].Load() != 1 {
		t.Fatal("wrong device")
	}
}
