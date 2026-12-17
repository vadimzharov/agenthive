package apiserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Restore transfers (#1077): the restore helper pod fetches one volume at a
// time with GET /internal/transfers/{id}/volumes/{role}, served only on the
// in-cluster HTTPS port, with the transfer's one-time token. Each role is
// served once; the response is the volume's tar, written by the restore as
// it reads the uploaded file.

// volumeRequest is one GET from the helper pod, waiting for its volume.
type volumeRequest struct {
	w    http.ResponseWriter
	done chan error
}

type restoreTransfer struct {
	store    *restoreTransferStore
	id       string
	tokenHex string
	token    []byte
	// requests has a slot for each role; served marks roles already asked for.
	requests map[string]chan *volumeRequest
	served   map[string]bool
}

func (t *restoreTransfer) ID() string    { return t.id }
func (t *restoreTransfer) Token() string { return t.tokenHex }
func (t *restoreTransfer) Invalidate()   { t.store.invalidate(t.id) }

// Volume waits for the helper pod's request for role.
func (t *restoreTransfer) Volume(ctx context.Context, role string, wait time.Duration) (io.Writer, func(error), bool, error) {
	ch := t.requests[role]
	if ch == nil {
		return nil, nil, false, errors.New("restore transfer: the volume isn't part of the transfer")
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case req := <-ch:
		var once sync.Once
		finish := func(err error) { once.Do(func() { req.done <- err }) }
		return &flushWriter{w: req.w}, finish, true, nil
	case <-timer.C:
		return nil, nil, false, nil
	case <-ctx.Done():
		return nil, nil, false, ctx.Err()
	}
}

// flushWriter sends each write to the helper pod right away.
type flushWriter struct{ w http.ResponseWriter }

func (f *flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if fl, ok := f.w.(http.Flusher); ok && err == nil {
		fl.Flush()
	}
	return n, err
}

type restoreTransferStore struct {
	mu      sync.Mutex
	entries map[string]*restoreTransfer
}

func newRestoreTransferStore() *restoreTransferStore {
	return &restoreTransferStore{entries: map[string]*restoreTransfer{}}
}

// issue registers a transfer of roles under a new random ID and token.
func (s *restoreTransferStore) issue(roles []string) (*restoreTransfer, error) {
	var raw, id [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(id[:16]); err != nil {
		return nil, err
	}
	t := &restoreTransfer{
		store: s, id: hex.EncodeToString(id[:16]), tokenHex: hex.EncodeToString(raw[:]), token: raw[:],
		requests: map[string]chan *volumeRequest{}, served: map[string]bool{},
	}
	for _, role := range roles {
		t.requests[role] = make(chan *volumeRequest, 1)
	}
	s.mu.Lock()
	s.entries[t.id] = t
	s.mu.Unlock()
	return t, nil
}

// claim checks the token and takes the role's single slot.
func (s *restoreTransferStore) claim(id, role, token string) (chan *volumeRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.entries[id]
	if t == nil {
		return nil, errBackupTransferNotFound
	}
	provided, err := hex.DecodeString(token)
	if err != nil || subtle.ConstantTimeCompare(t.token, provided) != 1 {
		return nil, errBackupTransferUnauthorized
	}
	ch := t.requests[role]
	if ch == nil || t.served[role] {
		return nil, errBackupTransferNotFound
	}
	t.served[role] = true
	return ch, nil
}

func (s *restoreTransferStore) invalidate(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.entries[id]; t != nil {
		delete(s.entries, id)
		for i := range t.token {
			t.token[i] = 0
		}
	}
}

// handleRestoreTransfer serves GET /internal/transfers/{id}/volumes/{role}.
func (s *Server) handleRestoreTransfer(w http.ResponseWriter, r *http.Request, id, role string) {
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, prefix) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ch, err := s.restoreTransfers.claim(id, role, strings.TrimPrefix(auth, prefix))
	switch err {
	case nil:
	case errBackupTransferUnauthorized:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	req := &volumeRequest{w: w, done: make(chan error, 1)}
	ch <- req
	select {
	case err := <-req.done:
		if err != nil {
			// The status line is gone: only a broken connection tells
			// the helper pod's curl that the volume is incomplete.
			panic(http.ErrAbortHandler)
		}
	case <-r.Context().Done():
	}
}

// handleTransfer dispatches the in-cluster transfer routes: PUT
// /internal/transfers/{id} (a backup) and GET
// /internal/transfers/{id}/volumes/{role} (a restore).
func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/transfers/")
	if id, role, ok := strings.Cut(rest, "/volumes/"); ok {
		if r.Method != http.MethodGet || id == "" || role == "" || strings.Contains(id, "/") || strings.Contains(role, "/") || s.restoreTransfers == nil {
			http.NotFound(w, r)
			return
		}
		s.handleRestoreTransfer(w, r, id, role)
		return
	}
	s.handleBackupTransfer(w, r)
}
