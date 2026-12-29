package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/ahcliversion"
)

const ahVersionLockPath = "ah-version.lock"

var updateAHVersionLock = flag.Bool("update-ah-version-lock", false, "rewrite the checked-in ah source version lock")

func TestAHVersionLock(t *testing.T) {
	lock := fmt.Sprintf("version=%s\nsource-sha256=%s\n", ahcliversion.Version, hashAHCommandSources(t))
	if *updateAHVersionLock {
		if err := os.WriteFile(ahVersionLockPath, []byte(lock), 0644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(ahVersionLockPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != lock {
		t.Fatal("ah command sources or version changed without updating the lock; raise Version in internal/ahcliversion/version.go when ah behavior changes, then run `go test ./cmd/ah -run '^TestAHVersionLock$' -args -update-ah-version-lock`")
	}
}

func hashAHCommandSources(t *testing.T) string {
	t.Helper()
	var paths []string
	if err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			paths = append(paths, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		data = []byte(strings.ReplaceAll(string(data), "\r\n", "\n"))
		_, _ = h.Write([]byte(filepath.ToSlash(path)))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
