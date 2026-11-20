package apiserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// AuditRecord is a single audit log line, written as JSON to stdout.
type AuditRecord struct {
	// Always present
	Timestamp string `json:"timestamp"`
	Audit     bool   `json:"audit"`
	RequestID string `json:"requestId"`
	Client    string `json:"client"`

	// Actor
	Actor struct {
		Subject string `json:"subject"`
		Role    string `json:"role"`
		Via     string `json:"via"`
	} `json:"actor"`

	// Action
	Action    string `json:"action"` // "METHOD /path"
	Status    int    `json:"status"`
	Sensitive bool   `json:"sensitive,omitempty"`

	// Target (derived from route pattern + PathValue)
	Target struct {
		Kind string `json:"kind,omitempty"`
		Name string `json:"name,omitempty"`
		ID   string `json:"id,omitempty"`
	} `json:"target,omitempty"`
}

// AuditLogger writes JSON audit lines to os.Stdout.
type AuditLogger struct{}

// Log writes a single audit line to stdout.
func (l *AuditLogger) Log(rec AuditRecord) {
	rec.Audit = true
	rec.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	fmt.Fprintln(os.Stdout, string(data))
}

// generateRequestID returns a 16-byte random hex string.
func generateRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type requestIDKey struct{}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func requestIDFromContext(ctx context.Context) string {
	if id, ok := ctx.Value(requestIDKey{}).(string); ok {
		return id
	}
	return ""
}
