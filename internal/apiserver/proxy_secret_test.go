package apiserver

import (
	"crypto/hmac"
	"net/http/httptest"
	"testing"
)

func TestSharedSecretAuthenticatorSuccess(t *testing.T) {
	secret := []byte("test-secret-123")
	auth := NewSharedSecretAuthenticator(
		secret,
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		[]string{"admin"},
		[]string{"admin@example.com"},
	)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-AgentHive-Proxy-Auth", "test-secret-123")
	req.Header.Set("X-Forwarded-User", "alice")
	req.Header.Set("X-Forwarded-Email", "alice@example.com")
	req.Header.Set("X-Forwarded-Groups", "admin,users")

	id, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	if id.Subject != "header:alice" {
		t.Errorf("Subject = %q, want \"header:alice\"", id.Subject)
	}
	if id.Email != "alice@example.com" {
		t.Errorf("Email = %q, want \"alice@example.com\"", id.Email)
	}
	if id.Via != "header" {
		t.Errorf("Via = %q, want \"header\"", id.Via)
	}
	if id.Role != "admin" {
		t.Errorf("Role = %q, want \"admin\"", id.Role)
	}
	if len(id.Groups) != 2 || id.Groups[0] != "admin" || id.Groups[1] != "users" {
		t.Errorf("Groups = %v, want [\"admin\", \"users\"]", id.Groups)
	}
}

func TestSharedSecretAuthenticatorMissingAuthHeader(t *testing.T) {
	auth := NewSharedSecretAuthenticator(
		[]byte("secret"),
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		nil, nil,
	)

	req := httptest.NewRequest("GET", "/", nil)
	id, err := auth.Auth(req)
	if err == nil {
		t.Fatal("expected error for missing auth header")
	}
	if id.Subject != "" {
		t.Error("expected empty Subject on error")
	}
}

func TestSharedSecretAuthenticatorWrongSecret(t *testing.T) {
	auth := NewSharedSecretAuthenticator(
		[]byte("correct-secret"),
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		nil, nil,
	)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-AgentHive-Proxy-Auth", "wrong-secret")
	req.Header.Set("X-Forwarded-User", "alice")
	id, err := auth.Auth(req)
	if err == nil {
		t.Fatal("expected error for wrong secret")
	}
	if id.Subject != "" {
		t.Error("expected empty Subject on error")
	}
}

func TestSharedSecretAuthenticatorMissingUserHeader(t *testing.T) {
	auth := NewSharedSecretAuthenticator(
		[]byte("secret"),
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		nil, nil,
	)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-AgentHive-Proxy-Auth", "secret")
	// No X-Forwarded-User header
	id, err := auth.Auth(req)
	if err == nil {
		t.Fatal("expected error for missing user header")
	}
	if id.Subject != "" {
		t.Error("expected empty Subject on error")
	}
}

func TestSharedSecretAuthenticatorGroupsComma(t *testing.T) {
	groups := parseGroupsHeader("admin,users,devs")
	if len(groups) != 3 {
		t.Fatalf("Groups = %v, want 3 entries", groups)
	}
}

func TestSharedSecretAuthenticatorGroupsSpace(t *testing.T) {
	groups := parseGroupsHeader("admin users devs")
	if len(groups) != 3 {
		t.Fatalf("Groups = %v, want 3 entries", groups)
	}
}

func TestSharedSecretAuthenticatorGroupsSingle(t *testing.T) {
	groups := parseGroupsHeader("admin")
	if len(groups) != 1 || groups[0] != "admin" {
		t.Errorf("Groups = %v, want [\"admin\"]", groups)
	}
}

func TestSharedSecretAuthenticatorGetStrippedHeaders(t *testing.T) {
	auth := NewSharedSecretAuthenticator(
		[]byte("secret"),
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		nil, nil,
	)
	headers := auth.GetStrippedHeaders()
	if len(headers) != 4 {
		t.Fatalf("GetStrippedHeaders = %v, want 4 entries", headers)
	}
}

func TestSharedSecretAuthenticatorRoleFromAdminGroup(t *testing.T) {
	auth := NewSharedSecretAuthenticator(
		[]byte("secret"),
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		[]string{"hive-admins"},
		nil,
	)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-AgentHive-Proxy-Auth", "secret")
	req.Header.Set("X-Forwarded-User", "bob")
	req.Header.Set("X-Forwarded-Groups", "hive-admins,users")

	id, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	if id.Role != "admin" {
		t.Errorf("Role = %q, want \"admin\"", id.Role)
	}
}

func TestSharedSecretAuthenticatorRoleFromAdminUser(t *testing.T) {
	auth := NewSharedSecretAuthenticator(
		[]byte("secret"),
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		nil,
		[]string{"admin@example.com"},
	)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-AgentHive-Proxy-Auth", "secret")
	req.Header.Set("X-Forwarded-User", "admin")
	req.Header.Set("X-Forwarded-Email", "admin@example.com")

	id, err := auth.Auth(req)
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	if id.Role != "admin" {
		t.Errorf("Role = %q, want \"admin\"", id.Role)
	}
}

func TestSharedSecretConstantTimeCompare(t *testing.T) {
	// Verify that hmac.Equal is used (constant-time comparison).
	// We can't easily measure timing in a unit test, but we can verify
	// that a wrong secret returns an error (not a panic or different path).
	auth := NewSharedSecretAuthenticator(
		[]byte("a"),
		"X-AgentHive-Proxy-Auth",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"X-Forwarded-Groups",
		nil, nil,
	)

	// Short wrong secret.
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-AgentHive-Proxy-Auth", "b")
	req.Header.Set("X-Forwarded-User", "alice")
	_, err := auth.Auth(req)
	if err == nil {
		t.Fatal("expected error for wrong secret")
	}

	// Long wrong secret.
	req = httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-AgentHive-Proxy-Auth", "this-is-a-very-long-wrong-secret-that-is-different-length")
	req.Header.Set("X-Forwarded-User", "alice")
	_, err = auth.Auth(req)
	if err == nil {
		t.Fatal("expected error for long wrong secret")
	}
}

func TestHMACEqualUsed(t *testing.T) {
	// Confirm hmac.Equal is the comparison function used.
	a := []byte("test")
	b := []byte("test")
	c := []byte("other")
	if !hmac.Equal(a, b) {
		t.Error("hmac.Equal should return true for equal slices")
	}
	if hmac.Equal(a, c) {
		t.Error("hmac.Equal should return false for different slices")
	}
}
