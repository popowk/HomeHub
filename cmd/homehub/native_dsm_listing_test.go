package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const dsmTestSID = "fixture-ONLY-sid"
const dsmTestToken = "csrf-fixture-ONLY"
const dsmTestInfo = `{"success":true,"data":{"SYNO.FileStation.List":{"path":"entry.cgi","minVersion":1,"maxVersion":3,"requestFormat":"JSON"}}}`
const dsmTestShares = `{"success":true,"data":{"offset":0,"total":3,"shares":[{"name":"项目 A","path":"/项目 A","isdir":true,"additional":{"real_path":"/volume1/secret-do-not-print","owner":"fixture-owner","size":405}}]}}`
const dsmTestNested = `{"success":true,"data":{"offset":0,"total":1,"files":[{"name":"图纸 & 说明","path":"/项目 A/图纸 & 说明","isdir":true}]}}`

func dsmWrite(w http.ResponseWriter, s string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	fmt.Fprint(w, s)
}
func dsmReader(t *testing.T, reg nativeStatusRegistration) *nativeDSMListingReader {
	t.Helper()
	r, e := newNativeDSMListingReader(reg, dsmTestSID, dsmTestToken, time.Now().Add(2*time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(r.Close)
	return r
}
func dsmForm(t *testing.T, r *http.Request) url.Values {
	t.Helper()
	if r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" ||
		r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Header.Get("Accept") != "application/json" || r.TLS == nil {
		t.Error("incorrect discovery/list request metadata")
	}
	if e := r.ParseForm(); e != nil {
		t.Fatal(e)
	}
	return r.PostForm
}
func TestDSMListingSharesAndChildProjection(t *testing.T) {
	var queries, shares, folders atomic.Int32
	reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		form := dsmForm(t, r)
		if r.URL.Path != dsmListCGI {
			t.Error("path was not fixed")
		}
		switch form.Get("method") {
		case "query":
			if !reflect.DeepEqual(form, url.Values{"api": {"SYNO.API.Info"}, "version": {"1"}, "method": {"query"}, "query": {dsmListAPI}}) {
				t.Error("unexpected discovery parameters")
			}
			queries.Add(1)
			dsmWrite(w, dsmTestInfo)
		case "list_share", "list":
			want := url.Values{"api": {dsmListAPI}, "version": {"2"}, "method": {form.Get("method")}, "offset": {"0"}, "limit": {"1"}, "_sid": {dsmTestSID}, "SynoToken": {dsmTestToken}}
			if form.Get("method") == "list" {
				want.Set("folder_path", `"/项目 A"`)
				want.Set("filetype", `"dir"`)
				folders.Add(1)
				dsmWrite(w, dsmTestNested)
			} else {
				shares.Add(1)
				dsmWrite(w, dsmTestShares)
			}
			if !reflect.DeepEqual(form, want) {
				t.Error("unexpected DSM form (redacted)")
			}
		default:
			t.Error("unexpected API method")
			http.NotFound(w, r)
		}
	}))
	ctx := context.Background()
	r := dsmReader(t, reg)
	a, e := r.Folders(ctx, "", 0, 1)
	if e != nil || len(a.Folders) != 1 || a.Folders[0].Name != "项目 A" || a.NextOffset == nil || *a.NextOffset != 1 {
		t.Fatalf("share read: %v", e)
	}
	id := a.Folders[0].Handle
	c, e := r.Folders(ctx, id, 0, 1)
	if e != nil || len(c.Folders) != 1 || c.Folders[0].Name != "图纸 & 说明" || c.NextOffset != nil {
		t.Fatalf("child read: %v", e)
	}
	again, e := r.Folders(ctx, "", 0, 1)
	if e != nil || again.Folders[0].Handle != id || queries.Load() != 1 || shares.Load() != 2 || folders.Load() != 1 {
		t.Fatal("discovery or handles not reused")
	}
	for _, v := range []any{a, c, r, fmt.Sprintf("%#v", r)} {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		for _, s := range []string{dsmTestSID, dsmTestToken, "fixture-owner", "/volume1", strings.TrimPrefix(dsmListCGI, "/"), "/项目", "additional", "secret-do-not-print"} {
			if strings.Contains(string(b), s) {
				t.Fatal("unprojected data exposed")
			}
		}
	}
	other := dsmReader(t, reg)
	for _, s := range []string{id, "/项目 A", "../escape", "https://elsewhere.invalid/x"} {
		if _, e := other.Folders(ctx, s, 0, 1); e != errDSMFolder {
			t.Fatalf("unauthorized navigation: %v", e)
		}
	}
	for _, p := range [][2]int{{-1, 1}, {0, 0}, {0, 51}, {1000001, 1}} {
		if _, e := other.Folders(ctx, "", p[0], p[1]); e != errDSMPage {
			t.Errorf("unbounded page: %v", e)
		}
	}
	if queries.Load() != 1 {
		t.Error("bad local input caused upstream call")
	}
	r.Close()
	if _, e := r.Folders(ctx, id, 0, 1); e != errNativeStatusAuth || len(r.nodes) != 0 || r.token != "" || r.s.credential != "" {
		t.Fatal("close failed to retire grant")
	}
}
func TestDSMListingTypedDiscoveryAndLegacyAlias(t *testing.T) {
	for _, c := range []struct {
		name, path, format string
		min, max           int
	}{
		{"absolute", "https://foreign.invalid/entry.cgi", "JSON", 1, 2},
		{"parent", "../entry.cgi", "JSON", 1, 2}, {"encoded", "%65ntry.cgi", "JSON", 1, 2},
		{"query", "entry.cgi?api=SYNO.FileStation.Delete", "JSON", 1, 2}, {"legacy-surface", "FileStation/file_share.cgi", "JSON", 1, 2},
		{"v3-only", "entry.cgi", "JSON", 3, 4}, {"too-old", "entry.cgi", "JSON", 1, 1}, {"unknown-encoding", "entry.cgi", "XML", 1, 2}, {"missing-format", "entry.cgi", "", 1, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			var calls atomic.Int32
			reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				f := dsmForm(t, r)
				if f.Get("method") != "query" || f.Has("_sid") || f.Has("SynoToken") {
					t.Fatal("invalid discovery call")
				}
				dsmWrite(w, fmt.Sprintf(`{"success":true,"data":{"SYNO.FileStation.List":{"path":%q,"minVersion":%d,"maxVersion":%d,"requestFormat":%q}}}`, c.path, c.min, c.max, c.format))
			}))
			reader := dsmReader(t, reg)
			if _, e := reader.Folders(context.Background(), "", 0, 1); e != errNativeStatusMissing {
				t.Errorf("unrecognized API: %v", e)
			}
			if calls.Load() != 1 {
				t.Fatal("followed untrusted discovery")
			}
		})
	}
	var n atomic.Int32
	reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f := dsmForm(t, r)
		switch n.Add(1) {
		case 1:
			if r.URL.Path != dsmListCGI || f.Has("_sid") {
				t.Error("primary discovery")
			}
			w.WriteHeader(404)
		case 2:
			if r.URL.Path != dsmDiscovery || f.Has("_sid") || f.Has("SynoToken") {
				t.Error("alias contains credentials")
			}
			dsmWrite(w, dsmTestInfo)
		case 3:
			if r.URL.Path != dsmListCGI || f.Get("method") != "list_share" {
				t.Error("bad list target")
			}
			dsmWrite(w, dsmTestShares)
		default:
			t.Error("extra request")
		}
	}))
	if _, e := dsmReader(t, reg).Folders(context.Background(), "", 0, 1); e != nil || n.Load() != 3 {
		t.Fatalf("known alias not used: %v", e)
	}
}
func TestDSMListingRejectsCredentialsAndUnknownDestinations(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	future := time.Now().Add(time.Hour)
	var count atomic.Int32
	reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1); dsmWrite(w, dsmTestInfo) }))
	for _, c := range []struct {
		sid, tok string
		exp      time.Time
	}{{"", dsmTestToken, future}, {"x\n", "", future}, {dsmTestSID, "x\r", future}, {strings.Repeat("a", 2049), "", future}, {dsmTestSID, "", past}} {
		if _, e := newNativeDSMListingReader(reg, c.sid, c.tok, c.exp); e != errNativeStatusAuth {
			t.Error("accepted invalid credential")
		}
	}
	public := reg
	public.Addr = netip.MustParseAddrPort("203.0.113.23:5001")
	if _, e := newNativeDSMListingReader(public, dsmTestSID, "", future); e != errNativeRegistration {
		t.Fatalf("unregistered destination accepted: %v", e)
	}
	for _, rr := range []nativeStatusRegistration{{Addr: reg.Addr, Roots: x509.NewCertPool()}, {Addr: reg.Addr, Roots: reg.Roots, TLSName: "mismatch.invalid"}} {
		if _, e := dsmReader(t, rr).Folders(context.Background(), "", 0, 1); e != errNativeStatusUpstream {
			t.Errorf("invalid TLS led to data: %v", e)
		}
	}
	r := dsmReader(t, reg)
	if r.until.After(time.Now().Add(15 * time.Minute)) {
		t.Error("local grant did not cap expiry")
	}
	r.until = past
	if _, e := r.Folders(context.Background(), "", 0, 1); e != errNativeStatusAuth {
		t.Error("expired reader accepted")
	}
	if count.Load() != 0 {
		t.Error("leaked application data before successful TLS and validity checks")
	}
}
func TestDSMListing_DenialRedirectsAndMalformedData(t *testing.T) {
	test := []struct {
		name, body, ct string
		status         int
		want           error
		terminal       bool
	}{
		{"unauth", `{"success":false,"error":{"code":119}}`, "application/json", 200, errNativeStatusAuth, true},
		{"denied", `{"success":false,"error":{"code":403}}`, "application/json", 200, errNativeStatusDenied, true},
		{"gone", `{"success":false,"error":{"code":408}}`, "application/json", 200, errDSMFolder, false},
		{"quota", "", "application/json", 429, errNativeStatusBusy, true}, {"redirect", "", "application/json", 307, errNativeStatusUpstream, false},
		{"wrong-type", "<script>", "text/html", 200, errNativeStatusReply, false},
		{"too-large", strings.Repeat(" ", nativeStatusLimit+1), "application/json", 200, errNativeStatusReply, false},
		{"success-and-error", `{"success":true,"error":{"code":105},"data":{}}`, "application/json", 200, errNativeStatusReply, false},
		{"missing-page", `{"success":true,"data":{"shares":[]}}`, "application/json", 200, errNativeStatusReply, false},
		{"mismatched-path", `{"success":true,"data":{"offset":0,"total":1,"shares":[{"name":"read","path":"/other/read","isdir":true}]}}`, "application/json", 200, errNativeStatusReply, false},
		{"private-file", `{"success":true,"data":{"offset":0,"total":1,"shares":[{"name":"file","path":"/file","isdir":false}]}}`, "application/json", 200, errNativeStatusReply, false},
		{"wrong-shape", `{"success":true,"data":{"offset":0,"total":0,"files":[],"shares":[]}}`, "application/json", 200, errNativeStatusReply, false},
		{"mismatched-offset", `{"success":true,"data":{"offset":2,"total":0,"shares":[]}}`, "application/json", 200, errNativeStatusReply, false},
		{"no-progress", `{"success":true,"data":{"offset":0,"total":2,"shares":[]}}`, "application/json", 200, errNativeStatusReply, false},
	}
	for _, c := range test {
		t.Run(c.name, func(t *testing.T) {
			var counts atomic.Int32
			reg := nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				f := dsmForm(t, r)
				counts.Add(1)
				if f.Get("method") == "query" {
					dsmWrite(w, dsmTestInfo)
					return
				}
				if r.URL.Path != dsmListCGI {
					t.Error("redirect followed")
					return
				}
				w.Header().Set("Content-Type", c.ct)
				if c.status == 307 {
					w.Header().Set("Location", "/unexpected")
				}
				w.WriteHeader(c.status)
				io.WriteString(w, c.body)
			}))
			reader := dsmReader(t, reg)
			p, e := reader.Folders(context.Background(), "", 0, 1)
			if e != c.want || len(p.Folders) > 0 || len(reader.nodes) > 0 {
				t.Fatalf("expected safe failure, got %v", e)
			}
			if c.terminal {
				if _, e = reader.Folders(context.Background(), "", 0, 1); e != c.want || reader.s.credential != "" || reader.token != "" {
					t.Error("resubmitted retired credential")
				}
			}
			if counts.Load() != 2 {
				t.Error("unexpected fallback or retry")
			}
		})
	}
}
func TestDSMListingHandleLimitAndSafeNames(t *testing.T) {
	r := dsmReader(t, nativeStatusFixture(t, http.NotFoundHandler()))
	for _, s := range []string{"..", ".", "a/b", "a\\b", "%2f", "a\u202eb", "a\x00b", strings.Repeat("a", 256)} {
		if dsmSafeName(s) {
			t.Errorf("unsafe name %q", s)
		}
	}
	for _, s := range []string{"图纸 A", "A&B", "name.com", "(sample)"} {
		if !dsmSafeName(s) {
			t.Errorf("legitimate name %q rejected", s)
		}
	}
	var first, second string
	for i := 0; i < dsmMaxNodes; i++ {
		id := r.remember(fmt.Sprintf("/fixture-%d", i))
		if i == 0 {
			first = id
		}
		if i == 1 {
			second = id
		}
	}
	if r.remember("/fixture-0") != first {
		t.Error("recent directory lost stable handle")
	}
	r.remember("/extra")
	if r.nodes[first] == nil || r.nodes[second] != nil || len(r.nodes) != dsmMaxNodes || len(r.byPath) != dsmMaxNodes {
		t.Fatal("unbounded or stale page selections")
	}
}
func TestDSMListingCloseConcurrent(t *testing.T) {
	r := dsmReader(t, nativeStatusFixture(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		f := dsmForm(t, req)
		if f.Get("method") == "query" {
			dsmWrite(w, dsmTestInfo)
		} else {
			dsmWrite(w, dsmTestShares)
		}
	})))
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := r.Folders(context.Background(), "", 0, 1)
			if e != nil && !errors.Is(e, errNativeStatusAuth) {
				t.Error(e)
			}
		}()
	}
	r.Close()
	wg.Wait()
	if _, e := r.Folders(context.Background(), "", 0, 1); e != errNativeStatusAuth {
		t.Fatal("reader reopened after close")
	}
}
