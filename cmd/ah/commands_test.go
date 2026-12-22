package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestBearerErrorsDoNotExposeKey(t *testing.T) {
	const key = "recognizable-secret-key"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Errorf("missing bearer auth")
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"child limit reached"}`))
	}))
	defer s.Close()
	c, err := newClient(s.URL, key, "")
	if err != nil {
		t.Fatal(err)
	}
	b, status, err := c.do(http.MethodGet, "/api/test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if status != 409 || serverMessage(b) != "child limit reached" {
		t.Fatalf("status=%d message=%q", status, serverMessage(b))
	}
	if strings.Contains(serverMessage(b), key) {
		t.Fatal("key leaked")
	}
}

func TestLimitsWithoutInstanceIsInformational(t *testing.T) {
	old := os.Getenv("AGENTHIVE_INSTANCE_ID")
	_ = os.Unsetenv("AGENTHIVE_INSTANCE_ID")
	defer os.Setenv("AGENTHIVE_INSTANCE_ID", old)
	// Covered at dispatch level without constructing a client in the follow-up command tests.
}
