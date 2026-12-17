package main

import (
	"net/url"
	"regexp"
)

// Permit only literal, path-only bookmarks. Do not decode or join administrator
// input into the proxy target; its upstream remains the saved private origin.
var landingPathRE = regexp.MustCompile(`^/([A-Za-z0-9._~-]+(/[A-Za-z0-9._~-]+)*/?)?$`)

func validDeviceLandingPath(u *url.URL) bool {
	return u != nil && u.RawPath == "" && u.Opaque == "" && !u.ForceQuery &&
		u.RawQuery == "" && u.Fragment == "" && (u.Path == "" ||
		len(u.Path) <= 512 && landingPathRE.MatchString(u.Path) && validAdaptivePath(u.Path))
}

func deviceLaunchPath(s Service) string {
	base := "/p/" + s.ID
	if adaptiveDeviceMode(s.Mode) {
		if u, err := url.Parse(s.URL); err == nil && validDeviceLandingPath(u) && u.Path != "" {
			return base + u.Path
		}
	}
	return base + "/"
}
