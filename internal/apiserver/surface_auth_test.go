package apiserver

import (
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
