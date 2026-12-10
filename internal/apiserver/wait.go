package apiserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxReadWaitSeconds = 300

var errWaitLimit = errors.New("too many concurrent waits for this identity (limit 5)")

// waitLimiter bounds long-poll requests by authenticated identity.
type waitLimiter struct {
	mu     sync.Mutex
	active map[string]int
}

func (s *Server) waitIdentity(r *http.Request) (func(), bool) {
	id := identityFromContext(r.Context())
	key := "user:" + id.Subject
	if id.APIKeyID != "" {
		key = "key:" + id.APIKeyID
	}
	return s.readWaits.acquire(key)
}

// waitForRead re-reads the resource at a coarse interval, so a client
// disconnect cancels promptly and timeout responses contain the latest body.
func waitForRead(ctx context.Context, seconds int, read func() (bool, error)) error {
	if seconds == 0 {
		return nil
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case <-ticker.C:
			terminal, err := read()
			if err != nil {
				return err
			}
			if terminal {
				return nil
			}
		}
	}
}

func (l *waitLimiter) acquire(key string) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil {
		l.active = make(map[string]int)
	}
	if l.active[key] >= 5 {
		return nil, false
	}
	l.active[key]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.active[key]--
		if l.active[key] == 0 {
			delete(l.active, key)
		}
	}, true
}

func parseReadWait(r *http.Request) (int, error) {
	values, ok := r.URL.Query()["wait"]
	if !ok {
		return 0, nil
	}
	if len(values) != 1 || strings.TrimSpace(values[0]) != values[0] {
		return 0, errors.New("wait must be an integer from 0 to 300 seconds")
	}
	v, err := strconv.Atoi(values[0])
	if err != nil || v < 0 || v > maxReadWaitSeconds {
		return 0, errors.New("wait must be an integer from 0 to 300 seconds")
	}
	return v, nil
}
