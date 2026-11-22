package apikeys

import (
	"context"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"
)

func TestGenerateKeyFormat(t *testing.T) {
	value, id := GenerateKey()

	if !strings.HasPrefix(value, KeyPrefix) {
		t.Errorf("key value does not start with %q: %q", KeyPrefix, value)
	}

	rest := strings.TrimPrefix(value, KeyPrefix)
	parts := strings.SplitN(rest, "_", 2)
	if len(parts) != 2 {
		t.Fatalf("key rest does not have id_secret format: %q", rest)
	}

	if parts[0] != id {
		t.Errorf("ID mismatch: %q vs %q", parts[0], id)
	}

	// Check that ID and secret have expected decoded lengths
	_, _, ok := ParseKey(value)
	if !ok {
		t.Error("ParseKey should accept a generated key")
	}
}

func TestGenerateKeyUniqueness(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		value, id := GenerateKey()
		if seen[value] {
			t.Errorf("duplicate key value: %q", value)
		}
		if seen[id] {
			t.Errorf("duplicate key ID: %q", id)
		}
		seen[value] = true
		seen[id] = true
	}
}

func TestParseKey(t *testing.T) {
	// Valid key
	value, _ := GenerateKey()
	id, secret, ok := ParseKey(value)
	if !ok {
		t.Fatal("should parse generated key")
	}
	if id == "" || secret == "" {
		t.Fatal("id and secret should be non-empty")
	}

	// Missing prefix
	_, _, ok = ParseKey("invalid")
	if ok {
		t.Error("should reject key without ahk_ prefix")
	}

	// Missing underscore
	_, _, ok = ParseKey("ahk_noparts")
	if ok {
		t.Error("should reject key without underscore separator")
	}

	// Wrong ID length
	_, _, ok = ParseKey("ahk_ab_secret")
	if ok {
		t.Error("should reject key with wrong ID length")
	}
}

func TestHashSecret(t *testing.T) {
	value, _ := GenerateKey()
	digest := HashSecret(value)
	if digest == nil {
		t.Fatal("digest should not be nil")
	}
	if len(digest) != 32 {
		t.Errorf("digest length = %d, want 32", len(digest))
	}

	// Same secret should produce same digest
	digest2 := HashSecret(value)
	for i := range digest {
		if digest[i] != digest2[i] {
			t.Error("same secret should produce same digest")
			break
		}
	}

	// Different key should produce different digest
	value2, _ := GenerateKey()
	digest3 := HashSecret(value2)
	different := false
	for i := range digest {
		if digest[i] != digest3[i] {
			different = true
			break
		}
	}
	if !different {
		t.Error("different keys should produce different digests")
	}
}

func TestOwnerKeyLabel(t *testing.T) {
	label1 := OwnerKeyLabel("local:alice")
	label2 := OwnerKeyLabel("local:alice")
	if label1 != label2 {
		t.Error("same subject should produce same label")
	}
	label3 := OwnerKeyLabel("local:bob")
	if label1 == label3 {
		t.Error("different subjects should produce different labels")
	}
	if !strings.HasPrefix(label1, "ok") {
		t.Errorf("label should start with 'ok': %q", label1)
	}
}

func TestSecretName(t *testing.T) {
	name := SecretName("abc123")
	if name != "agenthive-key-abc123" {
		t.Errorf("SecretName = %q, want %q", name, "agenthive-key-abc123")
	}
}

func TestStoreCreateAndGet(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	now := time.Now().UTC()
	expiresAt := now.Add(30 * 24 * time.Hour)

	key, err := store.Create(ctx, "local:alice", "alice@example.com", "Alice", ScopeFull, expiresAt, "test-key")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if key.ID == "" {
		t.Error("key ID should be set")
	}
	if !strings.HasPrefix(key.Key, KeyPrefix) {
		t.Errorf("key value should start with %q: %q", KeyPrefix, key.Key)
	}
	if key.Scope != ScopeFull {
		t.Errorf("scope = %q, want %q", key.Scope, ScopeFull)
	}
	if key.Status != "active" {
		t.Errorf("status = %q, want %q", key.Status, "active")
	}

	// Get should succeed with correct secret
	_, _, ok := ParseKey(key.Key)
	if !ok {
		t.Fatal("should parse created key")
	}
	id, secret, _ := ParseKey(key.Key)
	got, err := store.Get(ctx, id, secret)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.ID != key.ID {
		t.Errorf("Get ID = %q, want %q", got.ID, key.ID)
	}
}

func TestStoreGetWrongSecret(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	key, err := store.Create(ctx, "local:alice", "", "", ScopeFull, time.Now().UTC().Add(30*24*time.Hour), "test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	_, err = store.Get(ctx, key.ID, "wrong-secret")
	if err == nil {
		t.Error("Get should fail with wrong secret")
	}
}

func TestStoreGetNotFound(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	_, err := store.Get(ctx, "nonexistent", "secret")
	if err == nil {
		t.Error("Get should fail for nonexistent key")
	}
}

func TestStoreList(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	now := time.Now().UTC()

	// Create keys for two owners
	_, err := store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(30*24*time.Hour), "alice-key")
	if err != nil {
		t.Fatalf("Create alice: %v", err)
	}
	_, err = store.Create(ctx, "local:alice", "", "", ScopeReadOnly, now.Add(30*24*time.Hour), "alice-key2")
	if err != nil {
		t.Fatalf("Create alice2: %v", err)
	}
	_, err = store.Create(ctx, "local:bob", "", "", ScopeFull, now.Add(30*24*time.Hour), "bob-key")
	if err != nil {
		t.Fatalf("Create bob: %v", err)
	}

	// List alice's keys
	keys, err := store.List(ctx, "local:alice")
	if err != nil {
		t.Fatalf("List alice: %v", err)
	}
	if len(keys) != 2 {
		t.Errorf("alice should have 2 keys, got %d", len(keys))
	}

	// List bob's keys
	keys, err = store.List(ctx, "local:bob")
	if err != nil {
		t.Fatalf("List bob: %v", err)
	}
	if len(keys) != 1 {
		t.Errorf("bob should have 1 key, got %d", len(keys))
	}

	// Admin list (empty owner) should see all
	keys, err = store.List(ctx, "")
	if err != nil {
		t.Fatalf("List all: %v", err)
	}
	if len(keys) != 3 {
		t.Errorf("admin should see 3 keys, got %d", len(keys))
	}
}

func TestStoreDelete(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	key, err := store.Create(ctx, "local:alice", "", "", ScopeFull, time.Now().UTC().Add(30*24*time.Hour), "test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	err = store.Delete(ctx, key.ID)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Key should be gone
	keys, err := store.List(ctx, "local:alice")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(keys) != 0 {
		t.Errorf("should have 0 keys after delete, got %d", len(keys))
	}
}

func TestStoreCountActive(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	now := time.Now().UTC()

	// Create active keys
	_, err := store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(30*24*time.Hour), "k1")
	if err != nil {
		t.Fatalf("Create k1: %v", err)
	}
	_, err = store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(30*24*time.Hour), "k2")
	if err != nil {
		t.Fatalf("Create k2: %v", err)
	}

	// Create expired key
	_, err = store.Create(ctx, "local:alice", "", "", ScopeFull, now.Add(-1*24*time.Hour), "k3-expired")
	if err != nil {
		t.Fatalf("Create k3: %v", err)
	}

	count, err := store.CountActive(ctx, "local:alice")
	if err != nil {
		t.Fatalf("CountActive: %v", err)
	}
	if count != 2 {
		t.Errorf("active count = %d, want 2", count)
	}
}

func TestStoreGetExpired(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, "test-ns")

	ctx := context.Background()
	key, err := store.Create(ctx, "local:alice", "", "", ScopeFull, time.Now().UTC().Add(-1*24*time.Hour), "expired")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	_, _, ok := ParseKey(key.Key)
	if !ok {
		t.Fatal("should parse key")
	}
	id, secret, _ := ParseKey(key.Key)
	_, err = store.Get(ctx, id, secret)
	if err == nil {
		t.Error("Get should fail for expired key")
	}
}
