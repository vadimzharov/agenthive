package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup/restore"
)

func TestRestoreUploadStoresEncryptedBytesOnce(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENTHIVE_SAVED_CONFIGS_DIR", dir)
	s := &Server{}
	ctx := withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin")
	call := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/restores", strings.NewReader("encrypted bytes")).WithContext(ctx)
		w := httptest.NewRecorder()
		s.handleUploadRestore(w, r)
		return w
	}
	first := call()
	if first.Code != http.StatusCreated {
		t.Fatalf("upload status %d: %s", first.Code, first.Body.String())
	}
	st := s.restoreAPI()
	if st.upload == nil || st.upload.Size != 15 {
		t.Fatalf("upload metadata %#v", st.upload)
	}
	info, err := os.Stat(filepath.Join(dir, ".restores", st.upload.ID))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("upload mode %o", info.Mode().Perm())
	}
	if second := call(); second.Code != http.StatusConflict {
		t.Fatalf("second upload status %d", second.Code)
	}
}

func TestRestoreUploadSweepRecoversFreshAndDeletesExpired(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, ".restores")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "upload-fresh"), []byte("encrypted"), 0600); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(root, "upload-old")
	if err := os.WriteFile(old, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	ago := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(old, ago, ago); err != nil {
		t.Fatal(err)
	}
	st := &restoreAPIState{}
	if err := sweepRestoreUploads(dir, st); err != nil {
		t.Fatal(err)
	}
	if st.upload == nil || st.upload.ID != "upload-fresh" || st.upload.SHA256 == "" {
		t.Fatalf("recovered upload %#v", st.upload)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("expired upload remains: %v", err)
	}
}

func TestRestoreCallerRejectsAPIKeys(t *testing.T) {
	s := &Server{authMode: AuthModeLocal}
	ctx := withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "api-key", APIKeyScope: "full"}, "admin")
	r := httptest.NewRequest(http.MethodGet, "/api/restores/current", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	if !s.rejectRestoreCaller(w, r) || w.Code != http.StatusForbidden {
		t.Fatalf("API key rejection = %v, %d", w.Body.String(), w.Code)
	}
}

func TestRestoreCallerRequiresAdminSession(t *testing.T) {
	s := &Server{authMode: AuthModeLocal}
	ctx := withIdentity(context.Background(), Identity{Subject: "local:user", Role: "user", Via: "local"}, "user")
	r := httptest.NewRequest(http.MethodGet, "/api/restores/current", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	if !s.rejectRestoreCaller(w, r) || w.Code != http.StatusForbidden {
		t.Fatalf("non-admin rejection = %s, %d", w.Body.String(), w.Code)
	}
}

func TestRestoreStateBlocksOnlyActiveState(t *testing.T) {
	if !(&restore.State{Phase: restore.PhaseWriting}).Active() {
		t.Fatal("writing restore must be active")
	}
	if (&restore.State{Phase: restore.PhaseDone}).Active() {
		t.Fatal("done restore must be inactive")
	}
}
