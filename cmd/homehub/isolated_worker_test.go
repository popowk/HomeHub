package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIsolatedIPCDeviceAndOwnerBinding(t *testing.T) {
	c := &isolatedChild{kind: "q", secret: "fixture-guardian", adapter: &nativePortal{q: &qbitRODevice{}}, owners: make(map[string]*nativePortalSession)}
	actor := (&isolatedWorker{secret: "fixture-a"}).scope("synthetic-session")
	other := (&isolatedWorker{secret: "fixture-b"}).scope("synthetic-session")
	if actor == other {
		t.Fatal("worker aliases linked")
	}
	ctx := context.Background()
	call := func(op, k string) int { return c.run(ctx, isolatedCall{Op: op, Owner: k}).Status }
	if call("q.open", actor) != 409 || call("bind", actor) != 200 || call("q.open", actor) != 200 {
		t.Fatal("bind gate")
	}
	for _, x := range []struct {
		op, k    string
		expected int
	}{{"j.open", actor, 400}, {"q.open", other, 409}, {"q.unknown", actor, 400}, {"q.open", "malformed", 400}, {"q.read", other, 409}} {
		if got := call(x.op, x.k); got != x.expected {
			t.Errorf("%s: %d", x.op, got)
		}
	}
	if call("drop", actor) != 200 || call("q.open", actor) != 409 {
		t.Fatal("owner survived logout")
	}
	// The public HTTPS API has no field for owner, upstream addressing or worker control.
	if nativePortalFields(map[string][]string{"op": {"bind"}, "csrf": {""}}) || nativePortalFields(map[string][]string{"op": {"q.open"}, "csrf": {""}, "Owner": {actor}}) {
		t.Fatal("server-owned binding exposed")
	}
	// Reaching the private socket path alone is insufficient to register a client.
	r := httptest.NewRequest("POST", "/", strings.NewReader("{}"))
	r.Host = "worker.invalid"
	out := httptest.NewRecorder()
	c.ServeHTTP(out, r)
	if out.Code != 404 {
		t.Fatal(out.Code)
	}
}
