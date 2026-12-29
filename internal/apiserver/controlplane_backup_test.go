package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestControlPlaneBackupTokenStore(t *testing.T) {
	store := newControlPlaneBackupTokenStore()
	now := time.Now()
	token, expires, err := store.Issue("local:admin", "passphrase-that-is-long-enough", true, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(now.Add(time.Minute)) {
		t.Fatalf("expiresAt = %s", expires)
	}
	if _, ok := store.Consume(token, "local:other", now); ok {
		t.Fatal("token accepted for another subject")
	}
	entry, ok := store.Consume(token, "local:admin", now)
	if !ok || entry.passphrase != "passphrase-that-is-long-enough" || !entry.includeSecrets || entry.includeSaved {
		t.Fatalf("consumed entry = %#v, %v", entry, ok)
	}
	if !entry.includeChat == false {
		t.Fatal("chat inclusion default should be false")
	}
	if _, ok := store.Consume(token, "local:admin", now); ok {
		t.Fatal("token was reusable")
	}
	other, _, err := store.Issue("local:admin", "passphrase-that-is-long-enough", false, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Consume(other, "local:admin", now.Add(time.Minute)); ok {
		t.Fatal("expired token was accepted")
	}
}

func TestControlPlaneBackupCallerRules(t *testing.T) {
	s := &Server{authMode: AuthModeLocal, controlPlaneBackupTokens: newControlPlaneBackupTokenStore()}
	call := func(id Identity, role string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/backups", strings.NewReader(`{"passphrase":"sixteen characters minimum"}`))
		r = r.WithContext(withIdentity(context.Background(), id, role))
		w := httptest.NewRecorder()
		s.handleCreateControlPlaneBackup(w, r)
		return w.Code
	}
	if got := call(Identity{Subject: "local:user", Via: "local"}, "user"); got != http.StatusForbidden {
		t.Fatalf("user status = %d", got)
	}
	if got := call(Identity{Subject: "local:admin", Role: "admin", Via: "api-key"}, "admin"); got != http.StatusForbidden {
		t.Fatalf("API key status = %d", got)
	}
	if got := call(Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"); got != http.StatusCreated {
		t.Fatalf("admin status = %d", got)
	}

	s.authMode = AuthModeNone
	if got := call(Identity{Subject: "none:", Via: "none"}, "admin"); got != http.StatusCreated {
		t.Fatalf("no-auth backup status = %d", got)
	}
}

func TestLoggedPathHidesControlPlaneBackupID(t *testing.T) {
	got := loggedPath("/api/backups/0123456789abcdef/download")
	if got != "/api/backups/<id>/download" {
		t.Fatalf("loggedPath = %q", got)
	}
}

func TestControlPlaneBackupAbortsAfterStreamingFailure(t *testing.T) {
	recorder := httptest.NewRecorder()
	out := &controlPlaneBackupResponseWriter{w: recorder, filename: "backup.tar.gz.age"}
	if _, err := out.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if got := recover(); got != http.ErrAbortHandler {
			t.Fatalf("panic = %v, want ErrAbortHandler", got)
		}
	}()
	controlPlaneBackupStreamError(recorder, out, context.DeadlineExceeded)
}

// Secret values are refused through the API without sign-in or when the
// chart turns them off; the command isn't affected.
func TestControlPlaneBackupRefusesSecretValues(t *testing.T) {
	s := &Server{authMode: AuthModeLocal, controlPlaneBackupTokens: newControlPlaneBackupTokenStore()}
	call := func() int {
		r := httptest.NewRequest(http.MethodPost, "/api/backups", strings.NewReader(`{"passphrase":"sixteen characters minimum","includeSecretValues":true}`))
		r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
		w := httptest.NewRecorder()
		s.handleCreateControlPlaneBackup(w, r)
		return w.Code
	}
	if got := call(); got != http.StatusCreated {
		t.Fatalf("signed-in admin = %d", got)
	}
	t.Setenv("AGENTHIVE_BACKUP_UI_SECRET_VALUES", "false")
	if got := call(); got != http.StatusBadRequest {
		t.Errorf("chart value false = %d", got)
	}
	t.Setenv("AGENTHIVE_BACKUP_UI_SECRET_VALUES", "true")
	s.authMode = AuthModeNone
	if got := call(); got != http.StatusBadRequest {
		t.Errorf("auth.mode none = %d", got)
	}
}

func TestBackupOptions(t *testing.T) {
	s := &Server{authMode: AuthModeLocal}
	call := func() (int, string) {
		r := httptest.NewRequest(http.MethodGet, "/api/backups/options", nil)
		r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
		w := httptest.NewRecorder()
		s.handleBackupOptions(w, r)
		return w.Code, w.Body.String()
	}
	// Admin, signed in: secret values allowed
	code, body := call()
	if code != http.StatusOK || !strings.Contains(body, `"secretValues":true`) {
		t.Fatalf("signed-in admin = %d %s", code, body)
	}
	// auth.mode none: refused with reason
	s.authMode = AuthModeNone
	code, body = call()
	if code != http.StatusOK || !strings.Contains(body, `"secretValues":false`) || !strings.Contains(body, `authModeNone`) {
		t.Fatalf("auth.mode none = %d %s", code, body)
	}
	// Chart value false: refused with reason
	s.authMode = AuthModeLocal
	t.Setenv("AGENTHIVE_BACKUP_UI_SECRET_VALUES", "false")
	code, body = call()
	if code != http.StatusOK || !strings.Contains(body, `"secretValues":false`) || !strings.Contains(body, `turnedOffByChart`) {
		t.Fatalf("chart value false = %d %s", code, body)
	}
}

func TestBackupOptionsCallerRules(t *testing.T) {
	s := &Server{authMode: AuthModeLocal}
	call := func(id Identity, role string) int {
		r := httptest.NewRequest(http.MethodGet, "/api/backups/options", nil)
		r = r.WithContext(withIdentity(context.Background(), id, role))
		w := httptest.NewRecorder()
		s.handleBackupOptions(w, r)
		return w.Code
	}
	if got := call(Identity{Subject: "local:user", Via: "local"}, "user"); got != http.StatusForbidden {
		t.Fatalf("user = %d", got)
	}
	if got := call(Identity{Subject: "local:admin", Role: "admin", Via: "api-key"}, "admin"); got != http.StatusForbidden {
		t.Fatalf("API key = %d", got)
	}
	if got := call(Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"); got != http.StatusOK {
		t.Fatalf("admin = %d", got)
	}
}

func TestControlPlaneBackupTokenKeepsChatOption(t *testing.T) {
	store := newControlPlaneBackupTokenStore()
	now := time.Now()
	token, _, err := store.IssueWithChat("local:admin", "long enough passphrase", false, false, true, now)
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := store.Consume(token, "local:admin", now)
	if !ok || !entry.includeChat {
		t.Fatalf("entry=%+v ok=%v", entry, ok)
	}
}
