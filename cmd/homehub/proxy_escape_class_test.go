package main

import "testing"

func TestEscapedServiceRouteClass(t *testing.T) {
	for _, tt := range []struct{ id, path, want string }{
		{"ikuai", "/Action/login", "device_login"},
		{"ikuai", "/Action/login/extra", "other"},
		{"peerbanhelper", "/api/metadata/manifest", "device_manifest"},
		{"peerbanhelper", "/api/auth/login", "device_login"},
		{"jellyfin", "/users/authenticatebyname", "device_login"},
		{"openwrt", "/luci-static/theme/pattern.svg", "device_theme"},
		{"nas", "/favicon.ico", "browser_asset"},
		{"nas", "/api/private-id", "other"},
	} {
		if got := escapedServiceRouteClass(tt.id, tt.path); got != tt.want {
			t.Errorf("class: got %s want %s", got, tt.want)
		}
	}
}
