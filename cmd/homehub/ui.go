package main

import (
	"embed"
	"regexp"
)

//go:embed ui/*.css ui/*.js
var interfaceAssets embed.FS

// Assemble once, before the device-specific and branding substitutions.
// The ordinary hub extracts its static script from this same template.
func assembleUI(source string) string {
	marker := regexp.MustCompile(`/\*(ui/[a-z-]+\.(?:css|js))\*/`)
	return marker.ReplaceAllStringFunc(source, func(token string) string {
		content, err := interfaceAssets.ReadFile(token[2 : len(token)-2])
		if err != nil {
			panic(err)
		}
		return string(content)
	})
}
