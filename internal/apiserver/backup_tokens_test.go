package apiserver

import (
	"testing"
	"time"
)

func TestBackupTokenStoreConsume(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	store := newBackupTokenStore()
	token, expiresAt, err := store.Issue("local:alice", "a long passphrase", now)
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
	passphrase, ok := store.Consume(token, "local:alice", now)
	if !ok || passphrase != "a long passphrase" {
		t.Fatalf("Consume() = (%q, %t), want passphrase", passphrase, ok)
	}
	if _, ok := store.Consume(token, "local:alice", now); ok {
		t.Fatal("token was accepted more than once")
	}
}

func TestBackupTokenStoreExpires(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	store := newBackupTokenStore()
	token, _, err := store.Issue("local:alice", "a long passphrase", now)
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
