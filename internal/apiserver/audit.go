package apiserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// AuditRecord is a single audit log line, written as JSON.
type AuditRecord struct {
	Time      string `json:"time"`
	Audit     bool   `json:"audit"`
	RequestID string `json:"requestId"`
	Client    string `json:"client"`

	Actor struct {
		Subject  string `json:"subject"`
		Role     string `json:"role"`
		Via      string `json:"via"`
		APIKeyID string `json:"authKeyId,omitempty"`
		Instance string `json:"instance,omitempty"`
	} `json:"actor"`

	Action    string `json:"action"`
	Status    int    `json:"status"`
	Sensitive bool   `json:"sensitive,omitempty"`
	ParentID  string `json:"parentId,omitempty"`
	Reason    string `json:"reason,omitempty"`

	Target struct {
		Kind  string `json:"kind,omitempty"`
		Name  string `json:"name,omitempty"`
		ID    string `json:"id,omitempty"`
		Owner string `json:"owner,omitempty"`
	} `json:"target,omitempty"`

	CrossUser bool `json:"crossUser,omitempty"`
}

// AuditLogger writes JSON audit lines to an io.Writer.
type AuditLogger struct {
	out io.Writer
}

// NewAuditLogger creates an AuditLogger writing to the given writer.
func NewAuditLogger(out io.Writer) *AuditLogger {
	return &AuditLogger{out: out}
}

// Log writes a single audit line. Skips if writer is nil.
func (l *AuditLogger) Log(rec AuditRecord) {
	if l.out == nil {
		return
	}
	rec.Audit = true
	rec.Time = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	fmt.Fprintln(l.out, string(data))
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
