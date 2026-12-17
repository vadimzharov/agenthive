package backup

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

// Only the saved-config store's own files go into a backup: not restore
// uploads (#995), a filesystem's lost+found, or anything else.
func TestAddSavedConfigsTakesOnlyStoreFiles(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{"abc.tar.gz": "tarball", "abc.json": "{}", ".restores/upload-1": "encrypted", ".hidden.json": "x", "lost+found/x": "x", "notes.txt": "x"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const pass = "a passphrase of sixteen+ chars"
	var buf bytes.Buffer
	w, err := archive.NewWriter(&buf, pass, archive.Manifest{Kind: archive.KindControlPlane})
	if err != nil {
		t.Fatal(err)
	}
	if err := AddSavedConfigs(w, root); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := archive.NewReader(&buf, pass)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	if len(names) != 2 || names[0] != "files/saved-configs/abc.json" || names[1] != "files/saved-configs/abc.tar.gz" {
		t.Errorf("entries = %v", names)
	}
}
