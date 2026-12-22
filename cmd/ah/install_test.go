package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestInstallCopiesExecutableAtomically(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "bin")
	var stdout bytes.Buffer
	if code := install([]string{"--to", dir}, &stdout); code != 0 {
		t.Fatalf("install returned %d", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("install printed on success: %q", stdout.String())
	}
	got, err := os.ReadFile(filepath.Join(dir, "ah"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("installed file differs from current executable")
	}
	info, err := os.Stat(filepath.Join(dir, "ah"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("installed mode = %o, want 0755", info.Mode().Perm())
	}
}
