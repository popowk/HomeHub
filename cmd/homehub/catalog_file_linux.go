package main

import (
	"os"
	"syscall"
)

// Atomic restores change the inode. In-place edits can preserve size and mtime,
// so also compare the kernel's change timestamp.
func sameCatalogFile(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, valid := b.Sys().(*syscall.Stat_t)
	return ok && valid && os.SameFile(a, b) && a.Size() == b.Size() &&
		a.ModTime().Equal(b.ModTime()) && x.Ctim == y.Ctim
}
