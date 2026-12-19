package main

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeDSMWorkerScopedOTPAndFolders(t *testing.T) {
	const sid = "fixture-file-station-sid"
	const token = "fixture-file-station-token"
	const password = "fixture-file-station-password"
	const otp = "214365"
	var auths, reads, logouts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/webapi/entry.cgi" || r.URL.RawQuery != "" || r.ParseForm() != nil {
			t.Error("unexpected fixture HTTP request")
			http.NotFound(w, r)
			return
		}
		f := r.PostForm
		w.Header().Set("Content-Type", "application/json")
		switch f.Get("api") + ":" + f.Get("method") {
		case "SYNO.API.Info:query":
			if f.Get("query") != "SYNO.API.Auth,SYNO.FileStation.List" || f.Get("account") != "" || f.Get("_sid") != "" {
				t.Error("discovery leaked credentials or selected unexpected API")
			}
			fmt.Fprint(w, `{"success":true,"data":{"SYNO.API.Auth":{"path":"entry.cgi","minVersion":3,"maxVersion":7},"SYNO.FileStation.List":{"path":"entry.cgi","minVersion":1,"maxVersion":2,"requestFormat":"JSON"}}}`)
		case "SYNO.API.Auth:login":
			auths.Add(1)
			if f.Get("session") != "FileStation" || f.Get("version") != "6" || f.Get("account") != "fixture-user" || f.Get("passwd") != password ||
				f.Get("format") != "sid" || f.Get("enable_syno_token") != "yes" || f.Get("enable_device_token") != "" {
				t.Error("unscoped DSM authorization")
			}
			if f.Get("otp_code") != otp {
				fmt.Fprint(w, `{"success":false,"error":{"code":403}}`)
				return
			}
			fmt.Fprintf(w, `{"success":true,"data":{"sid":%q,"synotoken":%q}}`, sid, token)
		case "SYNO.FileStation.List:list_share":
			reads.Add(1)
			if f.Get("_sid") != sid || f.Get("SynoToken") != token || f.Get("version") != "2" {
				t.Error("invalid authenticated listing")
			}
			fmt.Fprint(w, `{"success":true,"data":{"total":1,"offset":0,"shares":[{"path":"/fixture-display-share","name":"fixture-display-share","isdir":true}]}}`)
		case "SYNO.API.Auth:logout":
			logouts.Add(1)
			if f.Get("_sid") != sid || f.Get("SynoToken") != token || f.Get("session") != "FileStation" {
				t.Error("logout not scoped")
			}
			fmt.Fprint(w, `{"success":true}`)
		default:
			t.Error("unexpected DSM operation")
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir, e := os.MkdirTemp("/tmp", "hh-workspace-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	w, e := startIsolatedWorker(dir, "dsm", isolatedBoot{Address: srv.Listener.Addr().String(), Name: "127.0.0.1", Trust: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})})
	if e != nil {
		t.Fatal(e)
	}
	defer w.close()
	main := w.scope("fixture-owner-1")
	other := w.scope("fixture-owner-2")
	run := func(r isolatedCall, code int, state string) isolatedResult {
		t.Helper()
		out, e := w.call(t.Context(), r)
		if e != nil || out.Status != code || state != "" && out.State != state {
			t.Fatalf("%s expected %d/%s got %d/%s (%v)", r.Op, code, state, out.Status, out.State, e)
		}
		b, _ := json.Marshal(out)
		for _, secret := range []string{sid, token, password, otp, "/fixture-display-share"} {
			if strings.Contains(string(b), secret) {
				t.Fatal("response output exposed a credential, code or absolute share path")
			}
		}
		return out
	}
	run(isolatedCall{Op: "bind", Owner: main}, 200, "")
	run(isolatedCall{Op: "bind", Owner: other}, 200, "")
	run(isolatedCall{Op: "dsm.open", Owner: main}, 200, "auth_required")
	if auths.Load()+reads.Load() != 0 {
		t.Fatal("automatic first open did device authentication")
	}
	run(isolatedCall{Op: "dsm.login", Owner: main, User: "fixture-user", Password: password}, 409, "otp_required")
	if reads.Load() != 0 {
		t.Fatal("OTP requirement did not gate listing")
	}
	// Worker throttle deliberately blocks repeated attempts; wait for a single
	// user-provided fixture OTP instead of attempting any retry loop.
	select {
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	case <-time.After(4100 * time.Millisecond):
	}
	run(isolatedCall{Op: "dsm.login", Owner: main, User: "fixture-user", Password: password, OTP: otp}, 200, "ready")
	run(isolatedCall{Op: "dsm.open", Owner: other}, 200, "auth_required")
	out := run(isolatedCall{Op: "dsm.folders", Owner: main, Offset: "0"}, 200, "ready")
	if out.Folders == nil || len(out.Folders.Folders) != 1 || out.Folders.Folders[0].Name != "fixture-display-share" || out.Folders.Folders[0].Handle == "" {
		t.Fatal("no usable opaque listing")
	}
	run(isolatedCall{Op: "dsm.logout", Owner: main}, 200, "auth_required")
	run(isolatedCall{Op: "dsm.folders", Owner: main, Offset: "0"}, 200, "auth_required")
	if auths.Load() != 2 || reads.Load() != 2 || logouts.Load() != 1 {
		t.Fatalf("unexpected wire counts: auth=%d list=%d logout=%d", auths.Load(), reads.Load(), logouts.Load())
	}
}
