package main

import "testing"

func TestHTTPBindingDefaultsAndLoopbackMode(t *testing.T) {
	if got := httpListenAddr(false); got != ":8080" {
		t.Fatalf("default HTTP listener changed: %s", got)
	}
	if got := httpListenAddr(true); got != "127.0.0.1:8080" {
		t.Fatalf("reverse-proxy-only listener escaped loopback: %s", got)
	}
}
