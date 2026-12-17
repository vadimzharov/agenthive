package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/instances"
)

const rollbackPass = "a sufficiently long passphrase"

func rollbackBackupFile(t *testing.T, agentType instances.AgentType) []byte {
	t.Helper()
	id := "bcdfghjklmnp"
	var out bytes.Buffer
	m := archive.Manifest{Kind: archive.KindAgent, Agent: &archive.AgentRef{ID: id, Name: "roll-me", AgentType: string(agentType)},
		Volumes: map[string]archive.VolumeInfo{"config": {UsedBytes: 2048, Size: "1Gi"}}}
	w, err := archive.NewWriter(&out, rollbackPass, m)
	if err != nil {
		t.Fatal(err)
	}
	record := map[string]any{"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentInstance", "metadata": map[string]any{"name": id},
		"spec": map[string]any{"name": "roll-me", "id": id, "agentType": string(agentType), "owner": "local:alice"}}
	if err := w.AddJSON("objects/AgentInstance/"+id+".json", record); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func multipartRollback(t *testing.T, options any, file []byte) (string, []byte) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormField("options")
	raw, _ := json.Marshal(options)
	_, _ = part.Write(raw)
	fw, _ := mw.CreateFormFile("file", "agent.tar.gz.age")
	_, _ = fw.Write(file)
	_ = mw.Close()
	return mw.FormDataContentType(), body.Bytes()
}

func rollbackPreviewReq(t *testing.T, s *testServer, path, subject string, ct string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	ctx := actor.With(context.Background(), subject)
	ctx = withIdentity(ctx, Identity{Subject: subject}, "")
	ctx = withResourceTargetHolder(ctx)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body)).WithContext(ctx)
	req.SetPathValue("id", strings.Split(path, "/")[3])
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	s.handlePreviewRollback(rec, req)
	return rec
}

func rollbackApplyReq(t *testing.T, s *testServer, path, subject string, ct string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	ctx := actor.With(context.Background(), subject)
	ctx = withIdentity(ctx, Identity{Subject: subject}, "")
	ctx = withResourceTargetHolder(ctx)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body)).WithContext(ctx)
	req.SetPathValue("id", strings.Split(path, "/")[3])
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	s.handleRollback(rec, req)
	return rec
}

func TestRollbackPreviewRefusals(t *testing.T) {
	s := newTestServer(t)
	s.restoreTransfers = newRestoreTransferStore()
	spec := instances.StoredSpec{Name: "roll-me", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: instances.AgentOpenCode, Owner: "local:alice", ObservedRequest: "req1", RequestID: "req1"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	file := rollbackBackupFile(t, instances.AgentOpenCode)
	path := "/api/instances/bcdfghjklmnp/restore/preview"

	// Wrong passphrase
	ct, body := multipartRollback(t, map[string]string{"passphrase": "a wrong but long passphrase"}, file)
	rec := rollbackPreviewReq(t, s, path, "local:alice", ct, body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong passphrase: %d %s", rec.Code, rec.Body.String())
	}

	// Short passphrase
	ct, body = multipartRollback(t, map[string]string{"passphrase": "short"}, file)
	rec = rollbackPreviewReq(t, s, path, "local:alice", ct, body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("short passphrase: %d %s", rec.Code, rec.Body.String())
	}

	// Task agent
	taskSpec := instances.StoredSpec{Name: "task-agent", ID: "bcdfghjklmqr", Namespace: "hive-bcdfghjklmqr",
		Mode: "task", AgentType: instances.AgentOpenCode, Owner: "local:alice", ObservedRequest: "req2", RequestID: "req2"}
	if err := s.store.Reserve(context.Background(), taskSpec, "req2"); err != nil {
		t.Fatal(err)
	}
	ct, body = multipartRollback(t, map[string]string{"passphrase": rollbackPass}, file)
	taskRec := rollbackPreviewReq(t, s, "/api/instances/bcdfghjklmqr/restore/preview", "local:alice", ct, body)
	if taskRec.Code != http.StatusBadRequest {
		t.Fatalf("task agent preview: %d %s", taskRec.Code, taskRec.Body.String())
	}

	// Agent type mismatch
	oppFile := rollbackBackupFile(t, instances.AgentClaude)
	ct, body = multipartRollback(t, map[string]string{"passphrase": rollbackPass}, oppFile)
	rec = rollbackPreviewReq(t, s, path, "local:alice", ct, body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("type mismatch: %d %s", rec.Code, rec.Body.String())
	}

	// Wrong user (non-owner)
	ct, body = multipartRollback(t, map[string]string{"passphrase": rollbackPass}, file)
	rec = rollbackPreviewReq(t, s, path, "local:bob", ct, body)
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
		t.Fatalf("non-owner: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRollbackPreviewSuccess(t *testing.T) {
	s := newTestServer(t)
	s.restoreTransfers = newRestoreTransferStore()
	spec := instances.StoredSpec{Name: "roll-me", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: instances.AgentOpenCode, Owner: "local:alice", ObservedRequest: "req1", RequestID: "req1"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	file := rollbackBackupFile(t, instances.AgentOpenCode)
	ct, body := multipartRollback(t, map[string]string{"passphrase": rollbackPass}, file)
	rec := rollbackPreviewReq(t, s, "/api/instances/bcdfghjklmnp/restore/preview", "local:alice", ct, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var plan instances.AgentRollbackPlan
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Checksum == "" || len(plan.Checksum) != 64 {
		t.Fatalf("checksum = %q", plan.Checksum)
	}
	if plan.RestorePlan == nil {
		t.Fatal("nil RestorePlan")
	}
}

func TestRollbackApplyRefusesChangedPlan(t *testing.T) {
	s := newTestServer(t)
	s.restoreTransfers = newRestoreTransferStore()
	spec := instances.StoredSpec{Name: "roll-me", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: instances.AgentOpenCode, Owner: "local:alice", ObservedRequest: "req1", RequestID: "req1"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	file := rollbackBackupFile(t, instances.AgentOpenCode)
	ct, body := multipartRollback(t, map[string]string{"passphrase": rollbackPass, "planChecksum": strings.Repeat("0", 64)}, file)
	rec := rollbackApplyReq(t, s, "/api/instances/bcdfghjklmnp/restore", "local:alice", ct, body)
	if rec.Code != http.StatusConflict {
		t.Fatalf("changed plan: %d %s", rec.Code, rec.Body.String())
	}
}

func TestWriteRollbackError(t *testing.T) {
	t.Run("plan changed is 409", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeRollbackError(w, instances.ErrRestorePlanChanged)
		if w.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", w.Code)
		}
	})
	t.Run("backup conflict is 409", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeRollbackError(w, instances.ErrBackupConflict)
		if w.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", w.Code)
		}
	})
	t.Run("quota is 409", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeRollbackError(w, instances.ErrRollbackQuota)
		if w.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409", w.Code)
		}
	})
	t.Run("refused is 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeRollbackError(w, instances.ErrRestoreRefused)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", w.Code)
		}
	})
	t.Run("wrong passphrase is 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeRollbackError(w, archive.ErrWrongPassphrase)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", w.Code)
		}
	})
}
