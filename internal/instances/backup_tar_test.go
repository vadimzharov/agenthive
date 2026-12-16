package instances

import (
	"archive/tar"
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

func TestCopyBackupVolumeRewritesEntries(t *testing.T) {
	var source bytes.Buffer
	tw := tar.NewWriter(&source)
	entries := []*tar.Header{
		{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(1, 0)},
		{Name: "./dir/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Unix(1, 0)},
		{Name: "./dir/file", Typeflag: tar.TypeReg, Mode: 0o600, Size: 3, ModTime: time.Unix(1, 0)},
		{Name: "./dir/hard", Typeflag: tar.TypeLink, Linkname: "./dir/file", Mode: 0o600, ModTime: time.Unix(1, 0)},
		{Name: "./dir/sym", Typeflag: tar.TypeSymlink, Linkname: "file", Mode: 0o777, ModTime: time.Unix(1, 0)},
		{Name: "./dir/fifo", Typeflag: tar.TypeFifo, Mode: 0o644, ModTime: time.Unix(1, 0)},
	}
	for _, header := range entries {
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Name == "./dir/file" {
			if _, err := tw.Write([]byte("abc")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	w, err := archive.NewWriter(&output, "a sufficiently long passphrase", archive.Manifest{Kind: archive.KindAgent})
	if err != nil {
		t.Fatal(err)
	}
	if err := copyBackupVolume(w, "data", &source); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := archive.NewReader(&output, "a sufficiently long passphrase")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	var hardLink, symlink string
	for {
		header, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
		if header.Typeflag == tar.TypeLink {
			hardLink = header.Linkname
		}
		if header.Typeflag == tar.TypeSymlink {
			symlink = header.Linkname
		}
		if _, err := io.Copy(io.Discard, r); err != nil {
			t.Fatal(err)
		}
	}
	if r.Manifest().Kind != archive.KindAgent {
		t.Errorf("manifest kind = %q", r.Manifest().Kind)
	}
	want := []string{"volumes/data/dir/", "volumes/data/dir/file", "volumes/data/dir/hard", "volumes/data/dir/sym"}
	if len(names) != len(want) {
		t.Fatalf("entry names = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, names[i], want[i])
		}
	}
	if hardLink != "volumes/data/dir/file" {
		t.Errorf("hard link target = %q", hardLink)
	}
	if symlink != "file" {
		t.Errorf("symlink target = %q", symlink)
	}
}

func TestCopyBackupVolumeRefusesEscapingNames(t *testing.T) {
	for _, name := range []string{"../escape", "./a/../../b", "/abs"} {
		var source bytes.Buffer
		tw := tar.NewWriter(&source)
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600, ModTime: time.Unix(1, 0)}); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		w, err := archive.NewWriter(io.Discard, "a sufficiently long passphrase", archive.Manifest{Kind: archive.KindAgent})
		if err != nil {
			t.Fatal(err)
		}
		if err := copyBackupVolume(w, "data", &source); err == nil {
			t.Errorf("copyBackupVolume accepted %q", name)
		}
	}
}
