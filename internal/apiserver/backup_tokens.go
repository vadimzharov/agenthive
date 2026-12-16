package apiserver

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/instances"
)

const backupTokenLifetime = time.Minute

// backupToken is a short-lived, single-use capability to download one backup.
type backupToken struct {
	subject    string
	passphrase string
	plan       *instances.BackupPlan
	expiresAt  time.Time
}

// backupTokenStore keeps download capabilities in process memory only.
type backupTokenStore struct {
	mu     sync.Mutex
	tokens map[string]backupToken
}

// newBackupTokenStore creates an empty in-memory download token store.
func newBackupTokenStore() *backupTokenStore {
	return &backupTokenStore{tokens: make(map[string]backupToken)}
}

// Issue creates a cryptographically random token bound to subject for one
// minute. The passphrase and the plan stay in memory only until the token
// is consumed or expires.
func (s *backupTokenStore) Issue(subject, passphrase string, plan *instances.BackupPlan, now time.Time) (string, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	token := hex.EncodeToString(raw[:])
	expiresAt := now.Add(backupTokenLifetime)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
	s.tokens[token] = backupToken{subject: subject, passphrase: passphrase, plan: plan, expiresAt: expiresAt}
	return token, expiresAt, nil
}

// Consume removes and returns a token only for its bound subject before
// expiry. A token presented by another subject stays valid for its own.
func (s *backupTokenStore) Consume(token, subject string, now time.Time) (backupToken, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(now)
	entry, ok := s.tokens[token]
	if !ok || entry.subject != subject {
		return backupToken{}, false
	}
	delete(s.tokens, token)
	return entry, true
}

func (s *backupTokenStore) expireLocked(now time.Time) {
	for token, entry := range s.tokens {
		if !now.Before(entry.expiresAt) {
			delete(s.tokens, token)
		}
	}
}
