package apiserver

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestSurfaceSignedValuesArePurposeBound(t *testing.T) {
	key := []byte("surface-test-signing-key-which-is-long-enough")
	now := time.Now().Add(time.Hour).Unix()
	values := []any{
		surfaceStateClaims{Purpose: "state", Host: "one.example", Value: "state-value", Expiry: now},
		surfaceCodeClaims{Purpose: "code", Host: "one.example", InstanceID: "agent-one", Part: "terminal", Subject: "local:alice", Path: "/", StateHash: "hash", Expiry: now},
		surfaceSessionClaims{Purpose: "session", Host: "one.example", InstanceID: "agent-one", Part: "terminal", Subject: "local:alice", Role: "user", Expiry: now},
	}
	for i, value := range values {
		token, err := signSurfaceValue(key, value)
		if err != nil {
			t.Fatal(err)
		}
		for j := range values {
			if i == j {
				continue
			}
			var purpose string
			switch j {
			case 0:
				var got surfaceStateClaims
				if verifySurfaceValue(key, token, &got) == nil {
					purpose = got.Purpose
				}
			case 1:
				var got surfaceCodeClaims
				if verifySurfaceValue(key, token, &got) == nil {
					purpose = got.Purpose
				}
			case 2:
				var got surfaceSessionClaims
				if verifySurfaceValue(key, token, &got) == nil {
					purpose = got.Purpose
				}
			}
			want := []string{"state", "code", "session"}[j]
			if purpose == want {
				t.Errorf("signed value %d was accepted as purpose %q", i, want)
			}
		}
	}
}

func TestSurfaceSignedValuesRejectTabAndMainSessions(t *testing.T) {
	key := []byte("surface-test-signing-key-which-is-long-enough")
	proxyToken := MintProxyToken(key, "agent-one", "local:alice")
	mainSession := mintSession("alice", "fingerprint", key)
	for name, token := range map[string]string{"tab token": proxyToken, "main session": mainSession} {
		var claims surfaceSessionClaims
		if err := verifySurfaceValue(hmacSHA256(key, []byte("agenthive/surface-sign-in/v1")), token, &claims); err == nil {
			t.Errorf("%s was accepted as a surface session", name)
		}
	}
}

func TestValidSurfacePath(t *testing.T) {
	for _, path := range []string{"/", "/a?b=1", "/foo/bar"} {
		if !validSurfacePath(path) {
			t.Errorf("valid path rejected: %q", path)
		}
	}
	for _, path := range []string{"", "//other.example/", "/\\other", "/bad\npath", "https://other.example/"} {
		if validSurfacePath(path) {
			t.Errorf("unsafe path accepted: %q", path)
		}
	}
}

func TestMonitorSurfaceConnectionClosesAfterRevokedAccess(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	upgraded := make(chan net.Conn, 1)
	upgraded <- server
	done := make(chan struct{})
	go func() {
		monitorSurfaceConnectionWithLimits(context.Background(), upgraded, time.Millisecond, time.Second, time.Second, func(context.Context) (bool, error) { return false, nil })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not close revoked connection")
	}
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection remains open")
	}
}

func TestMonitorSurfaceConnectionToleratesTemporaryErrors(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	upgraded := make(chan net.Conn, 1)
	upgraded <- server
	checks := 0
	done := make(chan struct{})
	go func() {
		monitorSurfaceConnectionWithLimits(context.Background(), upgraded, time.Millisecond, time.Second, time.Second, func(context.Context) (bool, error) {
			checks++
			if checks == 1 {
				return false, errors.New("temporary")
			}
			return false, nil
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("monitor did not close after definitive denial")
	}
	if checks < 2 {
		t.Fatalf("checks = %d, want retry after temporary error", checks)
	}
}
