package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Only count complete ranges. A retry may leave holes between cached blocks.
func downloadPercent(dir string) int {
	raw, err := os.ReadFile(filepath.Join(dir, "size"))
	if err != nil {
		return 0
	}
	total, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || total < 1 || total > 50<<20 {
		return 0
	}
	const chunk = 512 << 10
	var done int64
	for off := int64(0); off < total; off += chunk {
		st, err := os.Lstat(filepath.Join(dir, "p"+strconv.FormatInt(off, 10)))
		if err == nil && st.Mode().IsRegular() && st.Size() == min(int64(chunk), total-off) {
			done += st.Size()
		}
	}
	return int(done * 100 / total)
}
