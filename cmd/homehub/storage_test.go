package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteKeepsLastCompleteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := writePrivate(path, []byte("original")); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("file contains %q, want %q, err = %v", got, want, err)
		}
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 1 {
			t.Fatalf("temporary file left behind: %v, %v", files, err)
		}
		if info, err := files[0].Info(); err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatalf("private file mode: %v, %v", info, err)
		}
	}
	failed := errors.New("interrupted write")
	err := atomicWrite(path, ".test-*", func(f *os.File) error {
		if _, err := f.WriteString("partial"); err != nil {
			t.Fatal(err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("lost write error: %v", err)
	}
	check("original")
	if err := writePrivateJSON(path, ".test-*", make(chan int)); err == nil {
		t.Fatal("published unencodable JSON")
	}
	check("original")
	if err := writePrivateJSON(path, ".test-*", "complete"); err != nil {
		t.Fatal(err)
	}
	check("\"complete\"\n")
}
