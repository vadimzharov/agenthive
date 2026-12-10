package apiserver

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const maxReadWaitSeconds = 300

var errWaitLimit = errors.New("too many concurrent waits for this identity (limit 5)")

// waitLimiter bounds long-poll requests by authenticated identity.
type waitLimiter struct {
	mu sync.Mutex
	active map[string]int
}

func (l *waitLimiter) acquire(key string) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil { l.active = make(map[string]int) }
	if l.active[key] >= 5 { return nil, false }
	l.active[key]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.active[key]--
		if l.active[key] == 0 { delete(l.active, key) }
	}, true
}

func parseReadWait(r *http.Request) (int, error) {
	values, ok := r.URL.Query()["wait"]
	if !ok { return 0, nil }
	if len(values) != 1 || strings.TrimSpace(values[0]) != values[0] { return 0, errors.New("wait must be an integer from 0 to 300 seconds") }
	v, err := strconv.Atoi(values[0])
	if err != nil || v < 0 || v > maxReadWaitSeconds { return 0, errors.New("wait must be an integer from 0 to 300 seconds") }
	return v, nil
}
