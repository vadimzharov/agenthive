package apiserver

import (
	"context"
	"net/http"
	"testing"
)

func TestNoneAuthenticator(t *testing.T) {
	a := &NoneAuthenticator{}
	id, err := a.Auth(&http.Request{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id.Subject != "none:" {
		t.Errorf("Subject = %q, want \"none:\"", id.Subject)
	}
	if id.Via != "none" {
		t.Errorf("Via = %q, want \"none\"", id.Via)
	}
}

func TestAuthenticatorChain(t *testing.T) {
	c := &AuthenticatorChain{
		authenticators: []Authenticator{
			&NoneAuthenticator{},
		},
	}
	id, err := c.Auth(&http.Request{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if id.Subject != "none:" {
		t.Errorf("Subject = %q, want \"none:\"", id.Subject)
	}
}

func TestRoleForNone(t *testing.T) {
	id := Identity{Subject: "none:", Via: "none"}
	role := roleFor(id, AuthModeNone)
	if role != "admin" {
		t.Errorf("role = %q, want \"admin\"", role)
	}
}

func TestIdentityFromContext(t *testing.T) {
	id := Identity{Subject: "test:", Email: "test@example.com", Name: "Test"}
	role := "admin"
	ctx := withIdentity(context.Background(), id, role)

	gotID := identityFromContext(ctx)
	if gotID.Subject != id.Subject {
		t.Errorf("Subject = %q, want %q", gotID.Subject, id.Subject)
	}
	if gotID.Email != id.Email {
		t.Errorf("Email = %q, want %q", gotID.Email, id.Email)
	}

	gotRole := roleFromContext(ctx)
	if gotRole != role {
		t.Errorf("role = %q, want %q", gotRole, role)
	}
}

func TestIdentityFromContextEmpty(t *testing.T) {
	id := identityFromContext(context.Background())
	if id.Subject != "" {
		t.Errorf("Subject = %q, want \"\"", id.Subject)
	}
}

func TestAccessLevelZeroValuePanic(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic for zero-value AccessLevel")
		}
	}()

	s := &Server{
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
	}
	s.route("GET /test", 0, func(w http.ResponseWriter, r *http.Request) {})
}

func TestAuthorize(t *testing.T) {
	tests := []struct {
		level AccessLevel
		role  string
		want  bool
	}{
		{public, "admin", true},
		{public, "user", true},
		{user, "admin", true},
		{user, "user", true},
		{userFiltered, "admin", true},
		{userFiltered, "user", true}, // passes middleware; handler checks ownership
		{owner, "admin", true},
		{owner, "user", true}, // passes middleware; handler checks ownership
		{admin, "admin", true},
		{admin, "user", false},
	}

	for _, tt := range tests {
		got := authorize(tt.level, tt.role)
		if got != tt.want {
			t.Errorf("authorize(%v, %q) = %v, want %v", tt.level, tt.role, got, tt.want)
		}
	}
}

func TestActorFrom(t *testing.T) {
	ctx := context.Background()
	if got := ActorFrom(ctx); got != "" {
		t.Errorf("ActorFrom(empty ctx) = %q, want \"\"", got)
	}
}
