//go:build !linux

package main

func readLANDefaultRoutes() ([]lanDefaultRoute, bool) {
	return nil, false
}
