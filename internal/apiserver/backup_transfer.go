package apiserver

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
)

var (
	errBackupTransferNotFound     = errors.New("backup transfer not found")
	errBackupTransferUnauthorized = errors.New("backup transfer token is invalid")
)

// backupTransfer pairs one authenticated helper upload with the browser
// download. The pipe keeps volume contents out of memory.
type backupTransfer struct {
	store     *backupTransferStore
	id        string
	tokenHex  string
	token     []byte
	reader    *io.PipeReader
	writer    *io.PipeWriter
	connected chan struct{}
	used      bool
}

func (t *backupTransfer) ID() string                 { return t.id }
func (t *backupTransfer) Token() string              { return t.tokenHex }
func (t *backupTransfer) Connected() <-chan struct{} { return t.connected }
func (t *backupTransfer) Reader() io.Reader          { return t.reader }
func (t *backupTransfer) Invalidate()                { t.store.invalidate(t.id) }

type backupTransferStore struct {
	mu      sync.Mutex
	entries map[string]*backupTransfer
}

func newBackupTransferStore() *backupTransferStore {
	return &backupTransferStore{entries: make(map[string]*backupTransfer)}
}

// issue registers a transfer under a new random ID, with a new 256-bit token.
func (s *backupTransferStore) issue() (*backupTransfer, error) {
	var raw, id [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(id[:16]); err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	t := &backupTransfer{
		store: s, id: hex.EncodeToString(id[:16]), tokenHex: hex.EncodeToString(raw[:]),
		token: raw[:], reader: r, writer: w, connected: make(chan struct{}),
	}
	s.mu.Lock()
	s.entries[t.id] = t
	s.mu.Unlock()
	return t, nil
}

// accept consumes the sole upload slot only after the token matches, then
// copies the body into the backup until it ends.
func (s *backupTransferStore) accept(id, token string, body io.Reader) error {
	s.mu.Lock()
	entry := s.entries[id]
	if entry == nil || entry.used {
		s.mu.Unlock()
		return errBackupTransferNotFound
	}
	provided, err := hex.DecodeString(token)
	if err != nil || subtle.ConstantTimeCompare(entry.token, provided) != 1 {
		s.mu.Unlock()
		return errBackupTransferUnauthorized
	}
	entry.used = true
	close(entry.connected)
	s.mu.Unlock()
	_, copyErr := io.Copy(entry.writer, body)
	_ = entry.writer.CloseWithError(copyErr)
	return copyErr
}

func (s *backupTransferStore) invalidate(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.entries[id]; entry != nil {
		delete(s.entries, id)
		for i := range entry.token {
			entry.token[i] = 0
		}
		_ = entry.reader.CloseWithError(io.ErrClosedPipe)
		_ = entry.writer.CloseWithError(io.ErrClosedPipe)
	}
}

func (s *Server) handleBackupTransfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.NotFound(w, r)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/internal/transfers/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(r.Header.Get("Authorization"), prefix) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	err := s.backupTransfers.accept(id, strings.TrimPrefix(r.Header.Get("Authorization"), prefix), r.Body)
	switch err {
	case nil:
		w.WriteHeader(http.StatusCreated)
	case errBackupTransferUnauthorized:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	case errBackupTransferNotFound:
		http.NotFound(w, r)
	default:
		http.Error(w, "transfer failed", http.StatusInternalServerError)
	}
}
