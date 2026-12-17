package apiserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestRestoreCallerRejectsAPIKeys(t *testing.T) {
	s := &Server{authMode: AuthModeLocal}
	ctx := withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "api-key", APIKeyScope: "full"}, "admin")
	r := httptest.NewRequest(http.MethodGet, "/api/restores/current", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	if !s.rejectRestoreCaller(w, r) || w.Code != http.StatusForbidden {
		t.Fatalf("API key rejection = %v, %d", w.Body.String(), w.Code)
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
