package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func backupRequest(t *testing.T, s *testServer, method, path, subject, body string) *httptest.ResponseRecorder {
	t.Helper()
	ctx := actor.With(context.Background(), subject)
	ctx = withIdentity(ctx, Identity{Subject: subject}, "")
	ctx = withResourceTargetHolder(ctx)
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	if method == http.MethodPost {
		req.SetPathValue("id", strings.Split(path, "/")[3])
		s.handleCreateBackup(rec, req)
	} else {
		req.SetPathValue("token", strings.TrimPrefix(path, "/api/instance-backups/"))
		s.handleDownloadBackup(rec, req)
	}
	return rec
}

func TestCreateBackupRefusals(t *testing.T) {
	s := newTestServer(t)
	s.backupTokens = newBackupTokenStore()
	task := instances.StoredSpec{Name: "task", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Mode: "task", AgentType: instances.AgentOpenCode, Owner: "local:alice"}
	if err := s.store.Reserve(context.Background(), task, "req1"); err != nil {
		t.Fatal(err)
	}
	path := "/api/instances/" + task.ID + "/backups"
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"short passphrase", `{"passphrase":"too short"}`, http.StatusBadRequest},
		{"unknown field", `{"passphrase":"a sufficiently long passphrase","extra":1}`, http.StatusBadRequest},
		{"task agent", `{"passphrase":"a sufficiently long passphrase"}`, http.StatusBadRequest},
	} {
		rec := backupRequest(t, s, http.MethodPost, path, "local:alice", tc.body)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
	if rec := backupRequest(t, s, http.MethodPost, path, "local:bob", `{"passphrase":"a sufficiently long passphrase"}`); rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Errorf("another user's agent: status = %d, want 403 or 404", rec.Code)
	}
}

func TestDownloadBackupToken(t *testing.T) {
	s := newTestServer(t)
	s.backupTokens = newBackupTokenStore()
	plan := &instances.BackupPlan{InstanceID: "bcdfghjklmnp", Name: "gone"}
	token, _, err := s.backupTokens.Issue("local:alice", "a sufficiently long passphrase", plan, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/instance-backups/" + token

	// Another user can't use the link, and doesn't use it up.
	if rec := backupRequest(t, s, http.MethodGet, path, "local:bob", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("other user: status = %d, want 404", rec.Code)
	}
	// The agent is gone: the error comes before the first byte, as JSON.
	rec := backupRequest(t, s, http.MethodGet, path, "local:alice", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("owner: status = %d, want 404 for the missing agent", rec.Code)
	}
	if got := rec.Header().Get("Content-Disposition"); got != "" {
		t.Errorf("error response has Content-Disposition %q", got)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
		t.Errorf("error body = %q", rec.Body.String())
	}
	// The link works once.
	rec = backupRequest(t, s, http.MethodGet, path, "local:alice", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "already used or expired") {
		t.Errorf("second use: status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestBackupResponseWriterHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	out := &backupResponseWriter{w: rec, filename: backupFilename("api dev", time.Date(2026, 12, 16, 15, 4, 0, 0, time.UTC))}
	if _, err := out.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="api-dev-2026-12-16T1504Z.agent.tar.gz.age"` {
		t.Errorf("Content-Disposition = %q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Errorf("Content-Type = %q", got)
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Error("Content-Length set on a stream of unknown size")
	}
}

func TestBackupRoutesDenyInstanceKeys(t *testing.T) {
	for _, pattern := range []string{"POST /api/instances/{id}/backups", "GET /api/instance-backups/{token}"} {
		if instanceAllowedPatterns[pattern] {
			t.Errorf("%s is allowed for agents' own keys", pattern)
		}
		if readOnlyAllowedPatterns[pattern] {
			t.Errorf("%s is allowed for read-only keys", pattern)
		}
	}
}

func TestLoggedPathHidesBackupToken(t *testing.T) {
	if got := loggedPath("/api/instance-backups/0123abcd"); got != "/api/instance-backups/<token>" {
		t.Errorf("loggedPath = %q", got)
	}
	if got := loggedPath("/api/instances/abc/backups"); got != "/api/instances/abc/backups" {
		t.Errorf("loggedPath changed another path: %q", got)
	}
	for path, want := range map[string]string{
		"/api/instances/abc/terminal/t/secret123/":        "/api/instances/abc/terminal/t/<token>/",
		"/api/instances/abc/terminal/t/secret123/ws":      "/api/instances/abc/terminal/t/<token>/ws",
		"/api/instances/abc/browser/t/secret123/vnc.html": "/api/instances/abc/browser/t/<token>/vnc.html",
		"/api/instances/abc/browser/t/secret123":          "/api/instances/abc/browser/t/<token>",
		"/api/instances/abc/terminal/":                    "/api/instances/abc/terminal/",
	} {
		if got := loggedPath(path); got != want || strings.Contains(got, "secret123") {
			t.Errorf("loggedPath(%q) = %q, want %q", path, got, want)
		}
	}
}

// A failure after the first byte must reach the client as a broken
// transfer, never as a complete response.
func TestBackupAbortAfterFirstByteBreaksTheResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := &backupResponseWriter{w: w, filename: "a.agent.tar.gz.age"}
		if _, err := out.Write(bytes.Repeat([]byte("x"), 64<<10)); err != nil {
			return
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Fatal("an aborted download read as complete")
	}
}
