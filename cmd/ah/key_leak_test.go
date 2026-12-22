package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const testKey = "recognizable-secret-key-test-value-xyz123"

func captureCombined(fn func()) string {
	oldOut := os.Stdout
	oldErr := os.Stderr
	rOut, wOut, _ := os.Pipe()
	rErr, wErr, _ := os.Pipe()
	os.Stdout = wOut
	os.Stderr = wErr
	fn()
	wOut.Close()
	wErr.Close()
	os.Stdout = oldOut
	os.Stderr = oldErr
	var buf bytes.Buffer
	io.Copy(&buf, rOut)
	io.Copy(&buf, rErr)
	return buf.String()
}

// TestKeyNeverLeaked runs every command with a recognizable key and asserts
// the key never appears in stdout or stderr output.
func TestKeyNeverLeaked(t *testing.T) {
	// Server that returns various responses to test all code paths
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/me":
			json.NewEncoder(w).Encode(map[string]any{"subject": "user-1", "role": "admin"})
		case "/api/instances/test-id":
			json.NewEncoder(w).Encode(map[string]any{
				"spec": map[string]any{"id": "test-id", "name": "test"},
				"phase": "Running",
			})
		case "/api/instances/check":
			json.NewEncoder(w).Encode(map[string]any{"warnings": []any{}})
		case "/api/instances":
			json.NewEncoder(w).Encode(map[string]any{"spec": map[string]any{"id": "new-123"}})
		case "/api/templates":
			w.Write([]byte("[]"))
		case "/api/credentials?attachable=true":
			w.Write([]byte("[]"))
		case "/api/instances/test-id/handoff":
			json.NewEncoder(w).Encode(map[string]any{"state": "submitted", "body": "done"})
		case "/api/instances/test-id/logs":
			w.Write([]byte("log line"))
		case "/api/instances/test-id/tasks":
			json.NewEncoder(w).Encode([]any{})
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer s.Close()

	os.Setenv("AGENTHIVE_URL", s.URL)
	os.Setenv("AGENTHIVE_API_KEY", testKey)
	defer func() {
		os.Unsetenv("AGENTHIVE_URL")
		os.Unsetenv("AGENTHIVE_API_KEY")
	}()

	cases := []struct {
		name string
		args []string
	}{
		{"me", []string{"me"}},
		{"limits", []string{"limits"}},
		{"templates", []string{"templates"}},
		{"attachable", []string{"attachable"}},
		{"get", []string{"get", "test-id"}},
		{"handoff", []string{"handoff", "test-id"}},
		{"logs", []string{"logs", "test-id"}},
		{"tasks", []string{"tasks", "test-id"}},
		{"create-check", []string{"create", "--check", "-f", "/dev/null"}},
		{"error-path", []string{"get", "nonexistent"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := captureCombined(func() {
				run(tc.args)
			})
			if strings.Contains(output, testKey) {
				t.Fatalf("key leaked in %s output: %q", tc.name, output)
			}
		})
	}
}

// TestKeyNotInErrorOutput specifically tests error paths.
func TestKeyNotInErrorOutput(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"invalid API key"}`))
	}))
	defer s.Close()

	cfg := &config{url: s.URL, key: testKey}
	c, _ := newAPIClient(cfg)

	output := captureCombined(func() {
		cmdGet(c, []string{"abc"}, false)
	})
	if strings.Contains(output, testKey) {
		t.Fatalf("key leaked in error output: %q", output)
	}
}


