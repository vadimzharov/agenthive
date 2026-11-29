package instances

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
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

func TestSavedConfigMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := NewSavedConfigStore(dir)

	// Write a legacy config (name-based, no id/owner).
	legacyJSON := `{"name":"legacy","agentType":"claude","sourceInstance":"old","savedAt":"2024-01-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "legacy.json"), []byte(legacyJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy.tar.gz"), []byte("legacy-tarball"), 0644); err != nil {
		t.Fatal(err)
	}

	// Write a new config (with id and owner).
	newJSON := `{"id":"bcdfghjklmnp","name":"newcfg","owner":"local:alice","agentType":"opencode","sourceInstance":"inst","savedAt":"2024-06-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(dir, "bcdfghjklmnp.json"), []byte(newJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bcdfghjklmnp.tar.gz"), []byte("new-tarball"), 0644); err != nil {
		t.Fatal(err)
	}

	// Write a broken JSON file.
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{invalid"), 0644); err != nil {
		t.Fatal(err)
	}

	// Migration must not fail on the broken file.
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	// Legacy config should have been migrated with id and owner.
	legacy, err := s.GetByNameOrID(ctx, "legacy")
	if err != nil {
		t.Fatalf("GetByNameOrID(legacy): %v", err)
	}
	if legacy.ID == "" {
		t.Error("legacy config missing id after migration")
	}
	if legacy.Owner != "none:" {
		t.Errorf("legacy config owner = %q, want \"none:\"", legacy.Owner)
	}

	// New config should still be accessible.
	newCfg, err := s.GetByID(ctx, "bcdfghjklmnp")
	if err != nil {
		t.Fatalf("GetByID(bcdfghjklmnp): %v", err)
	}
	if newCfg.Name != "newcfg" || newCfg.Owner != "local:alice" {
		t.Errorf("new config changed: %+v", newCfg)
	}

	// Both should appear in list.
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("List returned %d configs, want 2", len(list))
	}

	// Idempotency: running migration again should succeed.
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("Migrate not idempotent: %v", err)
	}
	// Legacy config should still have the same id.
	legacy2, err := s.GetByNameOrID(ctx, "legacy")
	if err != nil {
		t.Fatal(err)
	}
	if legacy2.ID != legacy.ID {
		t.Errorf("id changed on second migration: %q -> %q", legacy.ID, legacy2.ID)
	}
}

func TestSavedConfigClaims(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := NewSavedConfigStore(dir)

	// Save two configs with the same name but different owners.
	cfg1, err := s.Save(ctx, "myconfig", AgentClaude, "inst1", "local:alice", strings.NewReader("data1"))
	if err != nil {
		t.Fatal(err)
	}
	cfg2, err := s.Save(ctx, "myconfig", AgentClaude, "inst2", "local:bob", strings.NewReader("data2"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg1.ID == cfg2.ID {
		t.Error("same-name configs got the same ID")
	}

	// Same owner, same name should fail.
	_, err = s.Save(ctx, "myconfig", AgentClaude, "inst3", "local:alice", strings.NewReader("data3"))
	if !errors.Is(err, ErrSavedConfigAlreadyExists) {
		t.Errorf("duplicate name same owner: got %v, want ErrSavedConfigAlreadyExists", err)
	}

	// Delete one, the other should still exist.
	if err := s.DeleteByID(ctx, cfg1.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.GetByID(ctx, cfg2.ID)
	if err != nil {
		t.Errorf("cfg2 should still exist after cfg1 deleted: %v", err)
	}

	// After deleting cfg1, alice can save with the same name again.
	cfg3, err := s.Save(ctx, "myconfig", AgentClaude, "inst4", "local:alice", strings.NewReader("data3"))
	if err != nil {
		t.Fatalf("Save after delete: %v", err)
	}
	if cfg3.ID == cfg1.ID {
		t.Error("re-saved config got the same ID as deleted one")
	}
}

func TestSavedConfigResolveForCreate(t *testing.T) {
	dir := t.TempDir()
	s := NewSavedConfigStore(dir)

	// Save configs for different owners.
	aliceCfg, err := s.Save(context.Background(), "alice-cfg", AgentClaude, "inst", "local:alice", strings.NewReader("alice"))
	if err != nil {
		t.Fatal(err)
	}
	bobCfg, err := s.Save(context.Background(), "bob-cfg", AgentClaude, "inst", "local:bob", strings.NewReader("bob"))
	if err != nil {
		t.Fatal(err)
	}
	noneCfg, err := s.Save(context.Background(), "unowned", AgentClaude, "inst", "none:", strings.NewReader("none"))
	if err != nil {
		t.Fatal(err)
	}

	provisioner := &Provisioner{
		savedConfigs: s,
	}

	// Alice can resolve her own config by ID.
	aliceCtx := WithActor(context.Background(), "local:alice")
	id, name, _, err := provisioner.resolveSavedConfigForCreate(aliceCtx, "", aliceCfg.ID)
	if err != nil {
		t.Fatalf("resolve own ID: %v", err)
	}
	if id != aliceCfg.ID || name != aliceCfg.Name {
		t.Errorf("resolved = (%q, %q), want (%q, %q)", id, name, aliceCfg.ID, aliceCfg.Name)
	}

	// Alice cannot resolve bob's config by ID.
	_, _, _, err = provisioner.resolveSavedConfigForCreate(aliceCtx, "", bobCfg.ID)
	if err == nil {
		t.Error("resolve foreign ID: want error")
	}

	// Alice cannot resolve unknown config by ID.
	_, _, _, err = provisioner.resolveSavedConfigForCreate(aliceCtx, "", "zzzzzzzzzzzz")
	if err == nil {
		t.Error("resolve unknown ID: want error")
	}

	// Admin can resolve none: config by ID.
	adminCtx := WithActor(context.Background(), "local:admin")
	adminCtx = actor.WithRole(adminCtx, "admin")
	id, name, _, err = provisioner.resolveSavedConfigForCreate(adminCtx, "", noneCfg.ID)
	if err != nil {
		t.Fatalf("admin resolve none: ID: %v", err)
	}
	if id != noneCfg.ID {
		t.Errorf("resolved ID = %q, want %q", id, noneCfg.ID)
	}

	// Resolve by name (alice's own).
	id, name, _, err = provisioner.resolveSavedConfigForCreate(aliceCtx, "alice-cfg", "")
	if err != nil {
		t.Fatalf("resolve own name: %v", err)
	}
	if id != aliceCfg.ID {
		t.Errorf("resolved ID = %q, want %q", id, aliceCfg.ID)
	}

	// Alice cannot resolve bob's config by name.
	_, _, _, err = provisioner.resolveSavedConfigForCreate(aliceCtx, "bob-cfg", "")
	if err == nil {
		t.Error("resolve foreign name: want error")
	}
}

func TestResolveSavedConfigForCreateAdminAnyOwner(t *testing.T) {
	dir := t.TempDir()
	s := NewSavedConfigStore(dir)

	// Bob saves a config.
	bobCfg, err := s.Save(context.Background(), "bob-cfg", AgentClaude, "inst", "local:bob", strings.NewReader("bob"))
	if err != nil {
		t.Fatal(err)
	}

	provisioner := &Provisioner{
		savedConfigs: s,
	}

	// Admin can resolve bob's config by ID.
	adminCtx := WithActor(context.Background(), "local:admin")
	adminCtx = actor.WithRole(adminCtx, "admin")
	id, name, owner, err := provisioner.resolveSavedConfigForCreate(adminCtx, "", bobCfg.ID)
	if err != nil {
		t.Fatalf("admin resolve foreign ID: %v", err)
	}
	if id != bobCfg.ID || name != bobCfg.Name || owner != bobCfg.Owner {
		t.Errorf("resolved = (%q, %q, %q), want (%q, %q, %q)", id, name, owner, bobCfg.ID, bobCfg.Name, bobCfg.Owner)
	}

	// Admin name lookup remains scoped to the admin's own config. A shared
	// name must not become ambiguous just because the caller is an admin.
	adminCfg, err := s.Save(context.Background(), "default", AgentClaude, "inst", "local:admin", strings.NewReader("admin"))
	if err != nil {
		t.Fatal(err)
	}
	bobDefaultCfg, err := s.Save(context.Background(), "default", AgentClaude, "inst", "local:bob", strings.NewReader("bob"))
	if err != nil {
		t.Fatal(err)
	}
	id, name, owner, err = provisioner.resolveSavedConfigForCreate(adminCtx, "default", "")
	if err != nil {
		t.Fatalf("admin resolve own name with foreign duplicate: %v", err)
	}
	if id != adminCfg.ID || name != adminCfg.Name || owner != adminCfg.Owner {
		t.Errorf("resolved = (%q, %q, %q), want (%q, %q, %q)", id, name, owner, adminCfg.ID, adminCfg.Name, adminCfg.Owner)
	}
	if id == bobDefaultCfg.ID {
		t.Fatalf("resolved foreign config ID %q instead of admin's own", id)
	}

	// Non-admin cannot resolve bob's config.
	aliceCtx := WithActor(context.Background(), "local:alice")
	_, _, _, err = provisioner.resolveSavedConfigForCreate(aliceCtx, "", bobCfg.ID)
	if err == nil {
		t.Error("non-admin resolve foreign ID: want error")
	}

	// Admin can resolve own config by ID.
	adminIDCfg, err := s.Save(context.Background(), "admin-cfg", AgentClaude, "inst", "local:admin", strings.NewReader("admin"))
	if err != nil {
		t.Fatal(err)
	}
	id, name, owner, err = provisioner.resolveSavedConfigForCreate(adminCtx, "", adminIDCfg.ID)
	if err != nil {
		t.Fatalf("admin resolve own ID: %v", err)
	}
	if id != adminIDCfg.ID || owner != adminIDCfg.Owner {
		t.Errorf("resolved = (%q, %q), want (%q, %q)", id, owner, adminIDCfg.ID, adminIDCfg.Owner)
	}
}

func TestSavedConfigStoreGetByNameOrID(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := NewSavedConfigStore(dir)

	cfg, err := s.Save(ctx, "myconfig", AgentClaude, "inst", "local:alice", strings.NewReader("data"))
	if err != nil {
		t.Fatal(err)
	}

	// Get by ID.
	got, err := s.GetByNameOrID(ctx, cfg.ID)
	if err != nil {
		t.Fatalf("GetByNameOrID(ID): %v", err)
	}
	if got.ID != cfg.ID {
		t.Errorf("ID = %q, want %q", got.ID, cfg.ID)
	}

	// Get by unknown.
	_, err = s.GetByNameOrID(ctx, "unknown")
	if !errors.Is(err, ErrSavedConfigNotFound) {
		t.Errorf("GetByNameOrID(unknown): got %v, want ErrSavedConfigNotFound", err)
	}
}

func TestSavedConfigDeleteByID(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := NewSavedConfigStore(dir)

	cfg, err := s.Save(ctx, "myconfig", AgentClaude, "inst", "local:alice", strings.NewReader("data"))
	if err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteByID(ctx, cfg.ID); err != nil {
		t.Fatalf("DeleteByID: %v", err)
	}

	_, err = s.GetByID(ctx, cfg.ID)
	if !errors.Is(err, ErrSavedConfigNotFound) {
		t.Errorf("GetByID after delete: got %v, want ErrSavedConfigNotFound", err)
	}

	// Files should be gone.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("expected no files after delete, got %d", len(entries))
	}
}

func TestSavedConfigRestoreNilStore(t *testing.T) {
	ctx := context.Background()
	provisioner := &Provisioner{}

	// With nil store, resolve should pass through the name/ID as-is.
	id, name, _, err := provisioner.resolveSavedConfigForCreate(ctx, "myconfig", "")
	if err != nil {
		t.Fatalf("resolve with nil store: %v", err)
	}
	if name != "myconfig" {
		t.Errorf("resolved name = %q, want \"myconfig\"", name)
	}

	id, name, _, err = provisioner.resolveSavedConfigForCreate(ctx, "", "bcdfghjklmnp")
	if err != nil {
		t.Fatalf("resolve by ID with nil store: %v", err)
	}
	if id != "bcdfghjklmnp" {
		t.Errorf("resolved ID = %q, want \"bcdfghjklmnp\"", id)
	}
}

// A pre-#227 config keeps its <name>.* files after the startup migration
// gives it an ID. Open (restore), Overwrite (edit-session save) and
// DeleteByID must act on those files, not on <id>.* paths that don't exist.
func TestMigratedLegacySavedConfigFileOperations(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	legacyJSON := `{"name":"old-cfg","agentType":"claude","sourceInstance":"src","sizeBytes":14}`
	if err := os.WriteFile(filepath.Join(dir, "old-cfg.json"), []byte(legacyJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "old-cfg.tar.gz"), []byte("legacy-tarball"), 0644); err != nil {
		t.Fatal(err)
	}
	store := NewSavedConfigStore(dir)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 1 || list[0].ID == "" {
		t.Fatalf("after migration List = %#v, %v; want one config with an ID", list, err)
	}
	id := list[0].ID

	rc, err := store.Open(ctx, id)
	if err != nil {
		t.Fatalf("Open(%s) on migrated legacy config: %v", id, err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "legacy-tarball" {
		t.Fatalf("Open returned %q, want the legacy tarball", got)
	}

	if _, err := store.Overwrite(ctx, id, strings.NewReader("edited-tarball")); err != nil {
		t.Fatalf("Overwrite: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "old-cfg.tar.gz")); string(b) != "edited-tarball" {
		t.Fatalf("Overwrite didn't update old-cfg.tar.gz (got %q)", b)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".tar.gz")); !os.IsNotExist(err) {
		t.Fatalf("Overwrite wrote a stray %s.tar.gz (stat err %v)", id, err)
	}

	if err := store.DeleteByID(ctx, id); err != nil {
		t.Fatalf("DeleteByID: %v", err)
	}
	for _, f := range []string{"old-cfg.json", "old-cfg.tar.gz"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after DeleteByID (stat err %v)", f, err)
		}
	}
	if list, _ := store.List(ctx); len(list) != 0 {
		t.Fatalf("List after delete = %#v, want empty", list)
	}
}
