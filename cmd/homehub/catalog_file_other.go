//go:build !linux

package main

import "os"

// Fall back to a content check on platforms without Linux stat timestamps.
func sameCatalogFile(_, _ os.FileInfo) bool { return false }
