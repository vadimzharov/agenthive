package backup

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
)

// Hidden entries in the saved-configs directory are AgentHive's own
// working files (restore uploads, #995) and never go into a backup.
func TestAddSavedConfigsSkipsHiddenEntries(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{"cfg1/opencode.json": "{}", ".restores/upload1": "encrypted", ".hidden": "x"} {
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
	if len(names) != 1 || names[0] != "files/saved-configs/cfg1/opencode.json" {
		t.Errorf("entries = %v", names)
	}
}
