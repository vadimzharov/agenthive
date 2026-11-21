package instances

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSavedConfigOverwrite(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := NewSavedConfigStore(dir)

	if _, err := s.Overwrite(ctx, "bcdfghjklmnp", strings.NewReader("x")); !errors.Is(err, ErrSavedConfigNotFound) {
		t.Fatalf("Overwrite of a missing config: got %v, want ErrSavedConfigNotFound", err)
	}

	orig, err := s.Save(ctx, "cfg", AgentClaude, "src-instance", "local:testuser", strings.NewReader("original"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Overwrite(ctx, orig.ID, strings.NewReader("")); err == nil {
		t.Fatal("Overwrite with an empty tarball: want error")
	}

	got, err := s.Overwrite(ctx, orig.ID, strings.NewReader("edited contents"))
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentType != AgentClaude || got.SourceInstance != "src-instance" {
		t.Errorf("metadata not carried over: %+v", got)
	}
	if got.SizeBytes != int64(len("edited contents")) || !got.SavedAt.After(orig.SavedAt) {
		t.Errorf("size/savedAt not updated: %+v (was %+v)", got, orig)
	}
	if meta, _ := s.GetByID(ctx, orig.ID); meta.SizeBytes != got.SizeBytes || !meta.SavedAt.Equal(got.SavedAt) || meta.SourceInstance != got.SourceInstance {
		t.Errorf("stored metadata %+v != returned %+v", meta, got)
	}
	r, err := s.Open(ctx, orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if data, _ := io.ReadAll(r); string(data) != "edited contents" {
		t.Errorf("tarball = %q", data)
	}

	// No temp files left behind by either the failed or the successful write.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Errorf("leftover temp file %s", filepath.Join(dir, e.Name()))
		}
	}
}
