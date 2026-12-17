package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestLANHTTPSubnetAcceptsOnlyEntirePrivateIPv4Range(t *testing.T) {
	for _, raw := range []string{"", "  "} {
		subnet, err := parseLANHTTPSubnet(raw)
		if err != nil || subnet.IsValid() {
			t.Fatalf("empty subnet must stay disabled: %v", err)
		}
	}
	for _, raw := range []string{
		"192.168.2.2/24", "192.168.2.0/24,192.168.3.0/24", "::ffff:192.168.2.0/120",
		"0.0.0.0/0", "192.168.0.0/15", "172.0.0.0/8", "10.0.0.0/7", "127.0.0.0/8",
		"100.64.0.0/10", "198.51.100.0/24", "fd00::/8",
	} {
		subnet, err := parseLANHTTPSubnet(raw)
		if err == nil || subnet.IsValid() {
			t.Fatalf("must fail closed for %q", raw)
		}
	}
	for _, raw := range []string{"192.168.2.0/24", "10.20.0.0/16", "172.18.4.0/23"} {
		subnet, err := parseLANHTTPSubnet(raw)
		if err != nil || !subnet.IsValid() || subnet.String() != raw {
			t.Fatalf("valid subnet %q not parsed: %v", raw, err)
		}
	}
}

func TestLANHTTPSubnetAllowsDirectAuthenticatedPortalLAN(t *testing.T) {
	var reached atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		if _, err := r.Cookie(cookieName); err == nil {
			t.Error("unexpected HomeHub cookie at device")
		}
		w.Write([]byte("fixture"))
	}))
	defer upstream.Close()
	const home = "192.168.2.1:8098"
	for _, c := range []struct {
		name, subnet, host, socketPeer, originHeader, proxyHeader string
		signedIn                                                  bool
		code                                                      int
	}{
		{"first LAN client", "192.168.2.0/24", home, "192.168.2.10:50853", "", "", true, 200},
		{"second LAN client without individual opt-in", "192.168.2.0/24", home, "192.168.2.110:50853", "", "", true, 200},
		{"adjacent LAN", "192.168.2.0/24", home, "192.168.3.10:50853", "", "", true, 403},
		{"subnet excludes portal", "192.168.3.0/24", home, "192.168.3.10:50853", "", "", true, 403},
		{"public peer", "192.168.2.0/24", home, "198.51.100.21:50853", "", "", true, 403},
		{"portal's own address", "192.168.2.0/24", home, "192.168.2.1:50853", "", "", true, 403},
		{"no password session", "192.168.2.0/24", home, "192.168.2.25:50853", "", "", false, 401},
		{"wrong request host", "192.168.2.0/24", "192.168.2.2:8098", "192.168.2.25:50853", "", "", true, 403},
		{"wrong browser origin", "192.168.2.0/24", home, "192.168.2.25:50853", "http://192.168.2.2:8098", "", true, 403},
		{"forwarded inside LAN", "192.168.2.0/24", home, "192.168.2.25:50853", "", "X-Forwarded-For", true, 403},
		{"invalid network disabled", "192.168.2.1/24", home, "192.168.2.25:50853", "", "", true, 403},
	} {
		t.Run(c.name, func(t *testing.T) {
			subnet, _ := parseLANHTTPSubnet(c.subnet)
			a := &App{services: []Service{{ID: "nas", Name: "Fixture", URL: upstream.URL, Mode: adaptiveMode}}, key: []byte("fixture"), origin: "http://" + home, lanHTTPAdaptSubnet: subnet}
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			a.addSession("fixture", until)
			token := until.Format(time.RFC3339) + ".fixture"
			req := httptest.NewRequest("GET", "http://"+c.host+"/p/nas/", nil)
			req.RemoteAddr = c.socketPeer
			if c.signedIn {
				req.AddCookie(&http.Cookie{Name: cookieName, Value: token + "." + a.sign(token)})
			}
			if c.originHeader != "" {
				req.Header.Set("Origin", c.originHeader)
			}
			if c.proxyHeader != "" {
				req.Header.Set(c.proxyHeader, "fixture forwarding metadata")
			}
			before := reached.Load()
			result := httptest.NewRecorder()
			a.ServeHTTP(result, req)
			if result.Code != c.code || (reached.Load() != before) != (c.code == 200) {
				t.Fatalf("unexpected result: %d %s", result.Code, result.Body.String())
			}
			if c.code == 200 && a.adaptiveProxyStatus(req) != "lan_http_ready" {
				t.Fatal("readiness does not agree with route")
			}
		})
	}
}
