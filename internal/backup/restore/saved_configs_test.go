package restore

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// A saved config's tarball is often well above the 1 MiB object limit: it
// loads (names and sizes only) and is streamed to disk by a second pass.
func TestSavedConfigsRoundTripLargeTarball(t *testing.T) {
	big := bytes.Repeat([]byte("session-history "), 3<<20/16)
	data := makeRawBackup(t, archive.Manifest{}, []rawEntry{
		{"files/saved-configs/abc123.tar.gz", big},
		{"files/saved-configs/abc123.json", []byte(`{"id":"abc123"}`)},
	})
	b, err := Load(bytes.NewReader(data), restorePass, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.SavedConfigs) != 2 || b.SavedConfigs[0] != (SavedConfig{Name: "abc123.tar.gz", Size: int64(len(big))}) {
		t.Fatalf("saved configs = %#v", b.SavedConfigs)
	}
	dir := t.TempDir()
	skipped, err := WriteSavedConfigs(bytes.NewReader(data), restorePass, dir)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("write: skipped=%v err=%v", skipped, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "abc123.tar.gz"))
	if err != nil || !bytes.Equal(got, big) {
		t.Fatalf("tarball: %d bytes, err=%v", len(got), err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("directory has %d entries, want 2 (no temporary files left)", len(entries))
	}
}

// An existing file is kept, never replaced, and reported.
func TestWriteSavedConfigsKeepsExistingFiles(t *testing.T) {
	data := makeRawBackup(t, archive.Manifest{}, []rawEntry{
		{"files/saved-configs/a.json", []byte("from the backup")},
		{"files/saved-configs/b.json", []byte("new")},
	})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	skipped, err := WriteSavedConfigs(bytes.NewReader(data), restorePass, dir)
	if err != nil || len(skipped) != 1 || skipped[0] != "a.json" {
		t.Fatalf("skipped=%v err=%v", skipped, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.json")); string(got) != "local" {
		t.Errorf("a.json = %q, want the local file kept", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "b.json")); string(got) != "new" {
		t.Errorf("b.json = %q", got)
	}
}

func TestLoadRefusesUnsafeSavedConfigEntries(t *testing.T) {
	entries := map[string]*tar.Header{}
	for _, name := range []string{"../x.json", "a/b.json", ".restores/upload-1", ".hidden.json", "notes.txt", "x.json/"} {
		entries[name] = &tar.Header{Name: "files/saved-configs/" + name, Mode: 0o600, Size: 2, Typeflag: tar.TypeReg}
	}
	entries["symlink"] = &tar.Header{Name: "files/saved-configs/link.json", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}
	for name, hdr := range entries {
		// The archive writer refuses some of these already; any that it
		// writes must be refused by Load.
		var out bytes.Buffer
		w, err := archive.NewWriter(&out, restorePass, archive.Manifest{Kind: archive.KindControlPlane, Namespace: "agenthive"})
		if err != nil {
			t.Fatal(err)
		}
		body := "{}"
		if hdr.Typeflag != tar.TypeReg {
			body = ""
		}
		if err := w.AddFile(hdr, strings.NewReader(body)); err != nil {
			continue
		}
		if err := w.Close(); err != nil {
			continue
		}
		if _, err := Load(bytes.NewReader(out.Bytes()), restorePass, Limits{}); err == nil {
			t.Errorf("entry %q accepted", name)
		}
	}
}

func TestLoadSavedConfigSizeLimits(t *testing.T) {
	data := makeRawBackup(t, archive.Manifest{}, []rawEntry{{"files/saved-configs/a.json", bytes.Repeat([]byte("x"), maxSavedConfigMetadata+1)}})
	if _, err := Load(bytes.NewReader(data), restorePass, Limits{}); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Errorf("oversized metadata: %v", err)
	}
	data = makeRawBackup(t, archive.Manifest{}, []rawEntry{
		{"files/saved-configs/a.tar.gz", []byte("12345")},
		{"files/saved-configs/b.tar.gz", []byte("12345")},
	})
	if _, err := Load(bytes.NewReader(data), restorePass, Limits{SavedConfigBytes: 8}); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Errorf("total limit: %v", err)
	}
}

// An install whose chart names its own local-users Secret: Load accepts it
// under the name the manifest records, and Write puts it where the new
// install reads its accounts from.
func TestLocalUsersSecretWithAnotherName(t *testing.T) {
	users := `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"my-users","namespace":"agenthive"},"data":{"htpasswd":"YWRtaW46eA=="}}`
	data := makeRawBackup(t, archive.Manifest{LocalUsersSecret: "my-users", Includes: &archive.Includes{SecretValues: true}}, []rawEntry{{"objects/Secret/my-users.json", []byte(users)}})
	b, err := Load(bytes.NewReader(data), restorePass, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	without := makeRawBackup(t, archive.Manifest{Includes: &archive.Includes{SecretValues: true}}, []rawEntry{{"objects/Secret/my-users.json", []byte(users)}})
	if _, err := Load(bytes.NewReader(without), restorePass, Limits{}); err == nil {
		t.Error("an unknown Secret was accepted without the manifest naming it")
	}
	ctx := context.Background()
	c := freshInstall()
	c.LocalUsersSecret = "other-users"
	if _, err := b.Write(ctx, c, writeOpts()); err != nil {
		t.Fatal(err)
	}
	got, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "other-users", metav1.GetOptions{})
	if err != nil || string(got.Data["htpasswd"]) != "admin:x" {
		t.Fatalf("users Secret under the new install's name: %v %v", got, err)
	}
	if _, err := c.Kubernetes.CoreV1().Secrets("agenthive").Get(ctx, "my-users", metav1.GetOptions{}); err == nil {
		t.Error("the users Secret was also written under the backup's name")
	}
}
