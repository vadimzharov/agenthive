package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func install(args []string, stdout io.Writer) int {
	if len(args) != 2 || args[0] != "--to" || args[1] == "" {
		return fail(fmt.Errorf("usage: ah install --to <dir>"), 2)
	}
	exe, err := os.Executable()
	if err != nil {
		return fail(err, 1)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return fail(err, 1)
	}
	dir := args[1]
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fail(err, 1)
	}
	f, err := os.CreateTemp(dir, ".ah-*tmp")
	if err != nil {
		return fail(err, 1)
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(0755)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fail(err, 1)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "ah")); err != nil {
		return fail(err, 1)
	}
	return 0
}
