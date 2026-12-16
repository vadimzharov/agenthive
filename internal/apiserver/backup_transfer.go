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
	token  []byte
	reader *io.PipeReader
	writer *io.PipeWriter
	used   bool
}

type backupTransferStore struct {
	mu      sync.Mutex
	entries map[string]*backupTransfer
}

func newBackupTransferStore() *backupTransferStore {
	return &backupTransferStore{entries: make(map[string]*backupTransfer)}
}

func (s *backupTransferStore) issue(id string) (string, io.Reader, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", nil, err
	}
	r, w := io.Pipe()
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.entries[id]; old != nil {
		_ = old.reader.CloseWithError(io.ErrClosedPipe)
		_ = old.writer.CloseWithError(io.ErrClosedPipe)
	}
	s.entries[id] = &backupTransfer{token: raw[:], reader: r, writer: w}
	return hex.EncodeToString(raw[:]), r, nil
}

// accept consumes the sole upload slot only after the token matches.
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
	for i := range entry.token {
		entry.token[i] = 0
	}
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
