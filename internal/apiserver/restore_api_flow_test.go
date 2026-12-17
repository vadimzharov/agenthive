package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup/restore"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Upload, preview and apply into an empty install: the objects and saved
// configs are written, the upload is deleted and AgentHive exits.
func TestRestoreAPIUploadPreviewApply(t *testing.T) {
	env := newRestoreTestEnv(t)
	ctx := context.Background()
	// A saved config of the new install with a name from the backup stays.
	if err := os.WriteFile(filepath.Join(env.savedDir, "cfg2.json"), []byte("local"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := restoreTestBackup(t)
	u := env.upload(t, file)
	sum := sha256.Sum256(file)
	if u.SHA256 != hex.EncodeToString(sum[:]) || u.Size != int64(len(file)) {
		t.Fatalf("upload = %+v", u)
	}
	info, err := os.Stat(filepath.Join(env.savedDir, ".restores", u.ID))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("stored upload: %v, %v", info, err)
	}
	if rec := env.do(t, http.MethodPost, "/api/restores", file); rec.Code != http.StatusConflict {
		t.Errorf("second upload = %d, want 409", rec.Code)
	}
	wrong := env.do(t, http.MethodPost, "/api/restores/"+u.ID+"/preview", env.jsonBody(t, map[string]any{"passphrase": "a wrong passphrase, long enough"}))
	if wrong.Code != http.StatusBadRequest {
		t.Errorf("wrong passphrase = %d, want 400", wrong.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/restores/upload-unknown/preview", env.jsonBody(t, map[string]any{"passphrase": restoreTestPass})); rec.Code != http.StatusNotFound {
		t.Errorf("unknown upload = %d, want 404", rec.Code)
	}
	p := env.preview(t, u.ID)
	if !p.Plan.Empty || len(p.SavedConfigs) != 3 {
		t.Fatalf("plan: empty=%v found=%v saved=%v", p.Plan.Empty, p.Plan.Found, p.SavedConfigs)
	}
	time.Sleep(1100 * time.Millisecond) // a second preview later gives the same checksum
	if again := env.preview(t, u.ID); again.PlanChecksum != p.PlanChecksum {
		t.Fatal("the plan checksum changed between previews")
	}

	bad := env.do(t, http.MethodPost, "/api/restores/"+u.ID+"/apply", env.jsonBody(t, map[string]any{"passphrase": restoreTestPass, "planChecksum": strings.Repeat("0", 64)}))
	if bad.Code != http.StatusConflict {
		t.Errorf("stale checksum = %d, want 409", bad.Code)
	}
	rec := env.do(t, http.MethodPost, "/api/restores/"+u.ID+"/apply", env.jsonBody(t, map[string]any{"passphrase": restoreTestPass, "planChecksum": p.PlanChecksum}))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	select {
	case code := <-env.exited:
		if code != 0 {
			t.Errorf("exit code %d", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("AgentHive didn't exit after the restore; logs:\n%s", env.logs.String())
	}

	if _, err := env.kube.CoreV1().ConfigMaps(apiKeyE2ENamespace).Get(ctx, "credential-c1", metav1.GetOptions{}); err != nil {
		t.Errorf("restored credential: %v", err)
	}
	state, err := restore.ReadState(ctx, env.kube, apiKeyE2ENamespace)
	if err != nil || state == nil || state.Phase != restore.PhaseRestart {
		t.Fatalf("state = %+v, %v", state, err)
	}
	kept := false
	for _, e := range state.Entries {
		if e.Kind == "SavedConfig" && e.Name == "cfg2.json" && e.Result == restore.ResultSkipped {
			kept = true
		}
	}
	if !kept {
		t.Errorf("the kept saved config isn't in the report: %+v", state.Entries)
	}
	for name, want := range map[string]string{"cfg1.json": `{"id":"cfg1"}`, "cfg1.tar.gz": "tarball", "cfg2.json": "local"} {
		if got, _ := os.ReadFile(filepath.Join(env.savedDir, name)); string(got) != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(env.savedDir, ".restores", u.ID)); !os.IsNotExist(err) {
		t.Errorf("the upload wasn't deleted after the restore: %v", err)
	}
	cur := env.do(t, http.MethodGet, "/api/restores/current", nil)
	var status restoreStatusResponse
	if err := json.Unmarshal(cur.Body.Bytes(), &status); err != nil || status.Upload != nil || status.Restore == nil || status.Restore.Phase != restore.PhaseRestart {
		t.Errorf("current = %d %s", cur.Code, cur.Body.String())
	}
	env.assertNoPassphrase(t)
}

// An install that isn't empty is refused at apply, with the list.
func TestRestoreAPIRefusesNonEmptyInstall(t *testing.T) {
	env := newRestoreTestEnv(t, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "credential-local", Namespace: apiKeyE2ENamespace}})
	u := env.upload(t, restoreTestBackup(t))
	p := env.preview(t, u.ID)
	if p.Plan.Empty || len(p.Plan.Found) == 0 {
		t.Fatalf("plan = %+v", p.Plan)
	}
	rec := env.do(t, http.MethodPost, "/api/restores/"+u.ID+"/apply", env.jsonBody(t, map[string]any{"passphrase": restoreTestPass, "planChecksum": p.PlanChecksum}))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "credential-local") {
		t.Errorf("apply = %d %s", rec.Code, rec.Body.String())
	}
	if st := env.server.restoreAPI(); st.applying {
		t.Error("a refused apply left the applying flag set")
	}
}

// Changing requests and webhook deliveries get 503 while a restore is
// active; reads, sign-in and the restore routes don't. A finished report
// can be dismissed, an active one can't.
func TestRestoreAPIBlocksChangesWhileActive(t *testing.T) {
	env := newRestoreTestEnv(t)
	env.setState(t, restore.State{Phase: restore.PhaseIncomplete, Checksum: "x", Error: "boom"})

	rec := env.do(t, http.MethodPost, "/api/credentials", []byte(`{}`))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" {
		t.Errorf("changing request = %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := env.do(t, http.MethodGet, "/api/credentials", nil); rec.Code == http.StatusServiceUnavailable {
		t.Errorf("a read got 503")
	}
	if rec := env.do(t, http.MethodPost, "/api/auth/logout", nil); rec.Code == http.StatusServiceUnavailable {
		t.Errorf("sign-out got 503")
	}
	if rec := env.do(t, http.MethodPost, "/api/restores", []byte("encrypted")); rec.Code != http.StatusCreated {
		t.Errorf("upload during an incomplete restore = %d", rec.Code)
	}
	hook := env.deliver(t)
	if hook.Code != http.StatusServiceUnavailable || hook.Header().Get("Retry-After") != "30" {
		t.Errorf("webhook delivery = %d, Retry-After %q", hook.Code, hook.Header().Get("Retry-After"))
	}
	if rec := env.do(t, http.MethodDelete, "/api/restores/current", nil); rec.Code != http.StatusConflict {
		t.Errorf("dismissing an active restore = %d, want 409", rec.Code)
	}

	env.setState(t, restore.State{Phase: restore.PhaseDone, Checksum: "x"})
	if rec := env.do(t, http.MethodPost, "/api/credentials", []byte(`{}`)); rec.Code == http.StatusServiceUnavailable {
		t.Errorf("changing request after the restore = 503 %s", rec.Body.String())
	}
	if hook := env.deliver(t); hook.Header().Get("Retry-After") != "" {
		t.Errorf("webhook delivery still refused after the restore: %d %s", hook.Code, hook.Body.String())
	}
	if rec := env.do(t, http.MethodDelete, "/api/restores/current", nil); rec.Code != http.StatusNoContent {
		t.Errorf("dismissing a finished report = %d", rec.Code)
	}
	if state, _ := restore.ReadState(context.Background(), env.kube, apiKeyE2ENamespace); state != nil {
		t.Errorf("the report is still there: %+v", state)
	}
}
