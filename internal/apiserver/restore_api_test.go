package apiserver

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/backup/restore"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

const restoreTestPass = "restore-test-passphrase-0123456789"

type noSecretMetadata struct{}

func (noSecretMetadata) ListSecretMetadata(context.Context, string) (*metav1.PartialObjectMetadataList, error) {
	return &metav1.PartialObjectMetadataList{}, nil
}

func restoreListKinds() map[schema.GroupVersionResource]string {
	kinds := map[schema.GroupVersionResource]string{}
	for _, r := range []string{"AgentInstance", "AgentDefinition", "AgentWebhook", "AgentCapability", "AgentTemplate", "EgressPreset", "Team"} {
		res := strings.ToLower(r) + "s"
		if r == "AgentCapability" {
			res = "agentcapabilities"
		}
		kinds[schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: res}] = r + "List"
	}
	return kinds
}

// restoreTestBackup is a backup of an install with one credential and one
// saved config, made with Collect as the backup routes do.
func restoreTestBackup(t *testing.T) []byte {
	t.Helper()
	ctx := context.Background()
	kube := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "credential-c1", Namespace: apiKeyE2ENamespace}, Data: map[string]string{"name": "github"}})
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), restoreListKinds())
	collection, err := backup.Collect(ctx, kube, dyn, noSecretMetadata{}, backup.CollectOptions{Namespace: apiKeyE2ENamespace})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, err := archive.NewWriter(&out, restoreTestPass, archive.Manifest{Kind: archive.KindControlPlane, Namespace: apiKeyE2ENamespace, Service: "agenthive", AuthMode: "none", Counts: collection.Counts, Includes: &archive.Includes{SavedConfigs: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, obj := range collection.Objects {
		if err := w.AddJSON("objects/"+obj.GetKind()+"/"+obj.GetName()+".json", obj.Object); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"cfg1.json": `{"id":"cfg1"}`, "cfg1.tar.gz": "tarball", "cfg2.json": `{"id":"cfg2"}`} {
		if err := w.AddFile(&tar.Header{Name: "files/saved-configs/" + name, Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg}, strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

type restoreTestEnv struct {
	server   *Server
	kube     *fake.Clientset
	savedDir string
	exited   chan int
	logs     *bytes.Buffer
	bodies   []string
}

func newRestoreTestEnv(t *testing.T, existing ...runtime.Object) *restoreTestEnv {
	t.Helper()
	savedDir := t.TempDir()
	t.Setenv("AGENTHIVE_SAVED_CONFIGS_DIR", savedDir)
	kube := fake.NewSimpleClientset(existing...)
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), restoreListKinds())
	logs := &bytes.Buffer{}
	server := newAPIKeyE2EServer(t, kube, dyn, nil, NewAuditLogger(logs))
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	env := &restoreTestEnv{server: server, kube: kube, savedDir: savedDir, exited: make(chan int, 1), logs: logs}
	st := server.restoreAPI()
	st.exit = func(code int) { env.exited <- code }
	st.restartDelay = 0
	return env
}

func (e *restoreTestEnv) do(t *testing.T, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	switch {
	case method == http.MethodPost && path == "/api/restores":
		req.Header.Set("Content-Type", "application/octet-stream")
	case method != http.MethodGet:
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rec, req)
	e.bodies = append(e.bodies, rec.Body.String())
	return rec
}

// deliver calls the webhook receiver directly: it answers 404 to
// everything in auth.mode none.
func (e *restoreTestEnv) deliver(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/hooks/some-hook", strings.NewReader("{}"))
	req.SetPathValue("id", "some-hook")
	rec := httptest.NewRecorder()
	e.server.handleWebhookDelivery(rec, req)
	return rec
}

func (e *restoreTestEnv) jsonBody(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (e *restoreTestEnv) upload(t *testing.T, file []byte) restoreUpload {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/restores", file)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var u restoreUpload
	if err := json.Unmarshal(rec.Body.Bytes(), &u); err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *restoreTestEnv) preview(t *testing.T, id string) restorePreviewResponse {
	t.Helper()
	rec := e.do(t, http.MethodPost, "/api/restores/"+id+"/preview", e.jsonBody(t, map[string]any{"passphrase": restoreTestPass}))
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var p restorePreviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *restoreTestEnv) setState(t *testing.T, state restore.State) {
	t.Helper()
	raw, _ := json.Marshal(state)
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: restore.StateConfigMap, Namespace: apiKeyE2ENamespace}, Data: map[string]string{"state.json": string(raw)}}
	cms := e.kube.CoreV1().ConfigMaps(apiKeyE2ENamespace)
	if _, err := cms.Update(context.Background(), cm, metav1.UpdateOptions{}); err != nil {
		if _, err := cms.Create(context.Background(), cm, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	e.server.restoreAPI().invalidateCache()
}

// assertNoPassphrase: the passphrase never appears in a response, the
// audit log or the server log.
func (e *restoreTestEnv) assertNoPassphrase(t *testing.T) {
	t.Helper()
	if strings.Contains(e.logs.String(), restoreTestPass) {
		t.Error("the passphrase is in the logs")
	}
	for _, body := range e.bodies {
		if strings.Contains(body, restoreTestPass) {
			t.Errorf("the passphrase is in a response: %s", body)
		}
	}
}

// Only admins, signed in, may use the restore routes: users, personal API
// keys of any scope and agent keys are refused.
func TestRestoreAPICallerRules(t *testing.T) {
	env := newRestoreTestEnv(t)
	env.server.authMode = AuthModeLocal
	handlers := map[string]http.HandlerFunc{
		"upload": env.server.handleUploadRestore, "preview": env.server.handleRestorePreview,
		"apply": env.server.handleRestoreApply, "get": env.server.handleGetRestore,
		"current": env.server.handleGetCurrentRestore, "delete": env.server.handleDeleteRestore,
	}
	callers := map[string]Identity{
		"user":              {Subject: "local:user", Role: "user", Via: "local"},
		"personal full key": {Subject: "local:admin", Role: "admin", Via: "api-key", APIKeyScope: "full"},
		"read-only key":     {Subject: "local:admin", Role: "admin", Via: "api-key", APIKeyScope: "read-only"},
		"agent key":         {Subject: "local:admin", Role: "admin", Via: "api-key", Instance: "abc123"},
	}
	for route, h := range handlers {
		for who, id := range callers {
			r := httptest.NewRequest(http.MethodPost, "/api/restores", strings.NewReader("{}"))
			r = r.WithContext(withIdentity(context.Background(), id, id.Role))
			w := httptest.NewRecorder()
			h(w, r)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s by %s = %d, want 403", route, who, w.Code)
			}
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/restores/current", nil)
	r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	w := httptest.NewRecorder()
	env.server.handleGetCurrentRestore(w, r)
	if w.Code != http.StatusOK {
		t.Errorf("signed-in admin = %d %s", w.Code, w.Body.String())
	}
}

// An upload survives a restart; uploads older than 24 hours are deleted.
func TestRestoreUploadSweep(t *testing.T) {
	env := newRestoreTestEnv(t)
	dir := filepath.Join(env.savedDir, ".restores")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "upload-fresh"), []byte("encrypted"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "upload-old")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	ago := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(old, ago, ago); err != nil {
		t.Fatal(err)
	}
	st := env.server.restoreAPI()
	if err := sweepRestoreUploads(st, time.Now()); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("encrypted"))
	if st.upload == nil || st.upload.ID != "upload-fresh" || st.upload.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("recovered upload = %+v", st.upload)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("expired upload remains: %v", err)
	}
	// A day later the recovered one expires too.
	if err := sweepRestoreUploads(st, time.Now().Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if st.upload != nil {
		t.Errorf("expired upload still offered: %+v", st.upload)
	}
	// Discarding an upload frees the slot.
	u := env.upload(t, []byte("encrypted"))
	if rec := env.do(t, http.MethodDelete, "/api/restores/"+u.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("discard = %d", rec.Code)
	}
	env.upload(t, []byte("encrypted again"))
}

func TestRestoreStatusCallerRules(t *testing.T) {
	env := newRestoreTestEnv(t)
	call := func(id Identity, via string) int {
		r := httptest.NewRequest(http.MethodGet, "/api/restore-status", nil)
		r = r.WithContext(withIdentity(context.Background(), id, via))
		w := httptest.NewRecorder()
		env.server.handleRestoreStatus(w, r)
		return w.Code
	}
	// Signed-in user: allowed
	if got := call(Identity{Subject: "local:user", Via: "local"}, "local"); got != http.StatusOK {
		t.Fatalf("user = %d", got)
	}
	// Admin: allowed
	if got := call(Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "local"); got != http.StatusOK {
		t.Fatalf("admin = %d", got)
	}
	// Agent key (instance-scoped API key): refused by the route layer
	// (GET /api/restore-status is not in instanceAllowedPatterns).
	if got := call(Identity{Subject: "local:user", Via: "api-key", APIKeyScope: "instance", Instance: "abc123"}, "user"); got != http.StatusForbidden {
		t.Fatalf("instance key = %d", got)
	}
}

func TestRestoreStatusNoRestore(t *testing.T) {
	env := newRestoreTestEnv(t)
	r := httptest.NewRequest(http.MethodGet, "/api/restore-status", nil)
	r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	w := httptest.NewRecorder()
	env.server.handleRestoreStatus(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	var body map[string]any
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["active"] != false {
		t.Fatalf("active = %v", body["active"])
	}
}

// When applying is true but the state ConfigMap hasn't been written yet,
// handleRestoreStatus must not panic on a nil state.
func TestRestoreStatusApplyingNoState(t *testing.T) {
	env := newRestoreTestEnv(t)
	st := env.server.restoreAPI()
	st.mu.Lock()
	st.applying = true
	st.mu.Unlock()
	r := httptest.NewRequest(http.MethodGet, "/api/restore-status", nil)
	r = r.WithContext(withIdentity(context.Background(), Identity{Subject: "local:admin", Role: "admin", Via: "local"}, "admin"))
	w := httptest.NewRecorder()
	env.server.handleRestoreStatus(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	var body map[string]any
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["active"] != true {
		t.Fatalf("active = %v, want true", body["active"])
	}
	if _, ok := body["phase"]; ok {
		t.Error("phase should not be set when state is nil")
	}
	if _, ok := body["startedAt"]; ok {
		t.Error("startedAt should not be set when state is nil")
	}
}

func TestRestoreCounts(t *testing.T) {
	state := &restore.State{
		Counts: map[string]map[string]int{
			"AgentInstance": {"created": 5, "failed": 2, "skipped": 1},
			"Secret":        {"replaced": 3, "unchanged": 1},
		},
	}
	written, total := restoreCounts(state)
	if total != 12 {
		t.Errorf("total = %d, want 12", total)
	}
	if written != 9 {
		t.Errorf("written = %d, want 9", written)
	}
	// Nil state
	w2, t2 := restoreCounts(nil)
	if w2 != 0 || t2 != 0 {
		t.Errorf("nil = %d, %d", w2, t2)
	}
}
