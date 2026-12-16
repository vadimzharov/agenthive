package apiserver

import (
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestBackupTokenStoreConsume(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	store := newBackupTokenStore()
	token, expiresAt, err := store.Issue("local:alice", "a long passphrase", &instances.BackupPlan{InstanceID: "abc123"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != 64 {
		t.Fatalf("token length = %d, want 64 hex characters", len(token))
	}
	if want := now.Add(time.Minute); !expiresAt.Equal(want) {
		t.Fatalf("expiresAt = %s, want %s", expiresAt, want)
	}
	if _, ok := store.Consume(token, "local:bob", now); ok {
		t.Fatal("token was accepted for another subject")
	}
	entry, ok := store.Consume(token, "local:alice", now)
	if !ok || entry.passphrase != "a long passphrase" || entry.plan.InstanceID != "abc123" {
		t.Fatalf("Consume() = (%+v, %t), want the passphrase and plan", entry, ok)
	}
	if _, ok := store.Consume(token, "local:alice", now); ok {
		t.Fatal("token was accepted more than once")
	}
}

func TestBackupTokenStoreExpires(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	store := newBackupTokenStore()
	token, _, err := store.Issue("local:alice", "a long passphrase", &instances.BackupPlan{InstanceID: "abc123"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Consume(token, "local:alice", now.Add(time.Minute)); ok {
		t.Fatal("expired token was accepted")
	}
	if len(store.tokens) != 0 {
		t.Fatalf("expired token remains in store")
	}
}
