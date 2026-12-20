package main

// Exercise the same subprocess and Unix-socket boundary as the registered
// workspace, with explicitly trusted loopback fixtures. None of these tests
// discover devices, contact an existing installation, or log credentials.
// The upstream contract is GET /api/general/status with Authorization: Bearer:
// https://peerbanhelper.apifox.cn/api-224747807
import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	pbhWorkerToken = "unit-PBH-only-local"
	pbhOtherToken  = "unit-PBH-only-other"
	pbhPrivateNote = "unit-upstream-field-not-for-display"
)

// The fixture accepts exactly one request shape. An unexpected destination,
// method, or attempt to obtain a second session immediately fails the test.
func pbhFixtureWorker(t *testing.T, token string, status int, data string) (*isolatedWorker, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.TLS == nil || r.Method != http.MethodGet || r.URL.RequestURI() != "/api/general/status" || r.ContentLength != 0 ||
			r.Header.Get("Accept") != "application/json" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" ||
			r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("not the registered, read-only status request")
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if status == http.StatusSeeOther {
			w.Header().Set("Location", "/init")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, data)
	}))
	t.Cleanup(srv.Close)
	addr := netip.MustParseAddrPort(srv.Listener.Addr().String())
	boot := isolatedBoot{Address: addr.String(), Name: addr.Addr().String(), Trust: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})}
	d, err := os.MkdirTemp("/tmp", "hh-workspace-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Remove(filepath.Join(d, "pbh.sock"))
		_ = os.Remove(d)
	})
	worker, err := startIsolatedWorker(d, "pbh", boot)
	if err != nil {
		t.Fatalf("could not start PBH fixture worker: %v", err)
	}
	t.Cleanup(worker.close)
	return worker, &calls
}

func pbhFixtureCall(t *testing.T, w *isolatedWorker, in isolatedCall, status int, state string) isolatedResult {
	t.Helper()
	r, err := w.call(t.Context(), in)
	if err != nil || r.Status != status || r.State != state {
		t.Fatalf("%s returned code %d, state %q, failure=%t; want %d, %q", in.Op, r.Status, r.State, err != nil, status, state)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{pbhWorkerToken, pbhOtherToken, pbhPrivateNote, w.secret, "unit-fixture-data-dir"} {
		if strings.Contains(string(b), private) {
			t.Fatalf("%s exposed private fixture data in a worker response", in.Op)
		}
	}
	return r
}

func TestNativePBHWorkerReadAndIsolation(t *testing.T) {
	const data = `{"success":true,"message":"unit-upstream-field-not-for-display","data":{"system":{"client_ip":"unit-upstream-field-not-for-display"},"peerbanhelper":{"version":"8.3.1-beta.1","uptime":413,"data_dir":"unit-fixture-data-dir","commit_id":"unit-upstream-field-not-for-display"}}}`
	a, aHits := pbhFixtureWorker(t, pbhWorkerToken, 200, data)
	b, bHits := pbhFixtureWorker(t, pbhOtherToken, 200, data)
	ownerA, ownerB := a.scope("owner-session-a"), b.scope("owner-session-a")
	guest := a.scope("owner-session-b")
	if ownerA == ownerB || ownerA == guest {
		t.Fatal("the fixture received a shared worker/session binding")
	}
	for _, id := range []string{ownerA, guest} {
		pbhFixtureCall(t, a, isolatedCall{Op: "bind", Owner: id}, 200, "")
	}
	pbhFixtureCall(t, b, isolatedCall{Op: "bind", Owner: ownerB}, 200, "")
	pbhFixtureCall(t, a, isolatedCall{Op: "pbh.open", Owner: ownerA}, 200, "auth_required")
	pbhFixtureCall(t, b, isolatedCall{Op: "pbh.open", Owner: ownerA}, 409, "")
	pbhFixtureCall(t, a, isolatedCall{Op: "j.open", Owner: ownerA}, 400, "")
	if aHits.Load()+bHits.Load() != 0 {
		t.Fatal("opening before authorization contacted an upstream")
	}

	for _, in := range []isolatedCall{{Op: "pbh.login", Owner: ownerA, Token: pbhWorkerToken}, {Op: "pbh.open", Owner: ownerA}} {
		v := pbhFixtureCall(t, a, in, 200, "ready")
		if v.Overview == nil || v.Overview.Kind != "pbh" || len(v.Overview.Sections) != 1 {
			t.Fatal("missing type-specific status section")
		}
		fields := v.Overview.Sections[0].Fields
		if len(fields) != 2 || fields[0].Value != "413 秒" || fields[1].Value != "8.3.1-beta.1" {
			t.Fatal("projection must contain just uptime and version")
		}
	}
	pbhFixtureCall(t, a, isolatedCall{Op: "pbh.open", Owner: guest}, 200, "auth_required")
	pbhFixtureCall(t, b, isolatedCall{Op: "pbh.open", Owner: ownerB}, 200, "auth_required")
	pbhFixtureCall(t, a, isolatedCall{Op: "pbh.logout", Owner: ownerA}, 200, "auth_required")
	pbhFixtureCall(t, a, isolatedCall{Op: "pbh.open", Owner: ownerA}, 200, "auth_required")
	if aHits.Load() != 2 || bHits.Load() != 0 {
		t.Fatal("another owner/device inherited the token or logout sent it upstream")
	}
}

func TestNativePBHWorkerFailures(t *testing.T) {
	for _, tc := range []struct {
		name             string
		upstream, result int
		state            string
	}{
		{"auth", 401, 409, "auth_required"},
		{"denied", 403, 403, "auth_required"},
		{"missing", 404, 409, "unsupported"},
		{"pause", 429, 429, "auth_required"},
		{"invalid_structure", 200, 502, "unreachable"},
		{"setup_redirect", 303, 502, "unreachable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, hits := pbhFixtureWorker(t, pbhWorkerToken, tc.upstream, fmt.Sprintf(`{"message":"%s"}`, pbhPrivateNote))
			id := w.scope("fixture")
			pbhFixtureCall(t, w, isolatedCall{Op: "bind", Owner: id}, 200, "")
			v := pbhFixtureCall(t, w, isolatedCall{Op: "pbh.login", Owner: id, Token: pbhWorkerToken}, tc.result, tc.state)
			if v.Overview != nil {
				t.Fatal("failed connection produced a device overview")
			}
			pbhFixtureCall(t, w, isolatedCall{Op: "pbh.open", Owner: id}, 200, "auth_required")
			if hits.Load() != 1 {
				t.Fatal("worker retried failed authorization or followed a redirect")
			}
		})
	}
}

func TestNativePBHWorkerMissingInput(t *testing.T) {
	w, hits := pbhFixtureWorker(t, pbhWorkerToken, 200, "{}")
	id := w.scope("fixture")
	pbhFixtureCall(t, w, isolatedCall{Op: "bind", Owner: id}, 200, "")
	pbhFixtureCall(t, w, isolatedCall{Op: "pbh.open", Owner: id, Token: pbhWorkerToken}, 400, "")
	pbhFixtureCall(t, w, isolatedCall{Op: "pbh.login", Owner: id}, 409, "auth_required")
	pbhFixtureCall(t, w, isolatedCall{Op: "pbh.open", Owner: id}, 200, "auth_required")
	if hits.Load() != 0 {
		t.Fatal("missing or misplaced token caused an upstream request")
	}
}
