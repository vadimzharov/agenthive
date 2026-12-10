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

// instanceWaitHub broadcasts only within this process. A waiter routed to a
// different replica relies on waitForRead's periodic recheck for status changes.
type instanceWaitHub struct {
	mu        sync.Mutex
	listeners map[string]map[chan struct{}]struct{}
}

func (h *instanceWaitHub) subscribe(id string) (<-chan struct{}, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listeners == nil {
		h.listeners = make(map[string]map[chan struct{}]struct{})
	}
	ch := make(chan struct{}, 1)
	if h.listeners[id] == nil {
		h.listeners[id] = make(map[chan struct{}]struct{})
	}
	h.listeners[id][ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.listeners[id], ch)
		if len(h.listeners[id]) == 0 {
			delete(h.listeners, id)
		}
	}
}
func (h *instanceWaitHub) notify(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.listeners[id] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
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
func waitForRead(ctx context.Context, seconds int, changes <-chan struct{}, read func() (bool, error)) error {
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
		case <-changes:
			terminal, err := read()
			if err != nil {
				return err
			}
			if terminal {
				return nil
			}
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
