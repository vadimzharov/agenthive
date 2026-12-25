package apiserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/backup/archive"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestRestoreCreateRequestPreservesCustomLabels(t *testing.T) {
	want := map[string]string{"team": "payments"}
	req, err := restoreCreateRequestFromStored(instances.StoredSpec{AgentType: instances.AgentClaude, Labels: want})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(req.Labels, want) {
		t.Fatalf("labels = %#v, want %#v", req.Labels, want)
	}
}

const agentRestorePass = "an agent backup passphrase"

func TestRestoreTransferServesEachVolumeOnce(t *testing.T) {
	s := &Server{backupTransfers: newBackupTransferStore(), restoreTransfers: newRestoreTransferStore(), mux: http.NewServeMux()}
	server := httptest.NewTLSServer(s.InternalTLSHandler())
	defer server.Close()
	client := server.Client()
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // test server

	transfer, err := s.restoreTransfers.issue([]string{"config", "workspace"})
	if err != nil {
		t.Fatal(err)
	}
	get := func(role, token string) (*http.Response, error) {
		req, _ := http.NewRequest(http.MethodGet, server.URL+"/internal/transfers/"+transfer.ID()+"/volumes/"+role, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		return client.Do(req)
	}
	status := func(role, token string) int {
		resp, err := get(role, token)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := status("config", strings.Repeat("ab", 32)); code != http.StatusUnauthorized {
		t.Fatalf("forged token: %d", code)
	}
	if code := status("data", transfer.Token()); code != http.StatusNotFound {
		t.Fatalf("volume outside the transfer: %d", code)
	}

	type result struct {
		body []byte
		err  error
	}
	got := make(chan result, 1)
	go func() {
		resp, err := get("config", transfer.Token())
		if err != nil {
			got <- result{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		got <- result{body, err}
	}()
	w, finish, ok, err := transfer.Volume(context.Background(), "config", 10*time.Second)
	if err != nil || !ok {
		t.Fatalf("Volume: ok=%v err=%v", ok, err)
	}
	payload := bytes.Repeat([]byte("tar data "), 50000)
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	finish(nil)
	r := <-got
	if r.err != nil || !bytes.Equal(r.body, payload) {
		t.Fatalf("received %d bytes, err %v", len(r.body), r.err)
	}
	if code := status("config", transfer.Token()); code != http.StatusNotFound {
		t.Fatalf("a volume asked for twice: %d", code)
	}

	// A failed volume breaks the connection: curl sees an incomplete body.
	go func() {
		resp, err := get("workspace", transfer.Token())
		if err != nil {
			got <- result{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		got <- result{body, err}
	}()
	w, finish, ok, _ = transfer.Volume(context.Background(), "workspace", 10*time.Second)
	if !ok {
		t.Fatal("no request for workspace")
	}
	_, _ = w.Write([]byte("partial"))
	finish(errors.New("the file is damaged"))
	if r := <-got; r.err == nil {
		t.Fatal("an aborted volume read as complete")
	}

	transfer.Invalidate()
	other, _ := s.restoreTransfers.issue([]string{"config"})
	other.Invalidate()
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/internal/transfers/"+other.ID()+"/volumes/config", nil)
	req.Header.Set("Authorization", "Bearer "+other.Token())
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("after Invalidate: %d", resp.StatusCode)
	}
}

func TestRestoreTransferVolumeTimesOut(t *testing.T) {
	store := newRestoreTransferStore()
	transfer, _ := store.issue([]string{"config"})
	if _, _, ok, err := transfer.Volume(context.Background(), "config", time.Millisecond); ok || err != nil {
		t.Fatalf("ok=%v err=%v, want a timeout", ok, err)
	}
}

func TestRestoreTransferRouteOnlyOnTLSHandler(t *testing.T) {
	s := &Server{backupTransfers: newBackupTransferStore(), restoreTransfers: newRestoreTransferStore(), mux: http.NewServeMux()}
	transfer, _ := s.restoreTransfers.issue([]string{"config"})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/internal/transfers/"+transfer.ID()+"/volumes/config", nil)
	req.Header.Set("Authorization", "Bearer "+transfer.Token())
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("public listener: %d", rec.Code)
	}
	if got := loggedPath("/internal/transfers/" + transfer.ID() + "/volumes/config"); strings.Contains(got, transfer.ID()) {
		t.Fatalf("loggedPath = %q", got)
	}
}

// agentBackupFile is a small agent backup made with archive.Writer.
func agentBackupFile(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	m := archive.Manifest{Kind: archive.KindAgent, Agent: &archive.AgentRef{ID: "abc123def456", Name: "api-dev", AgentType: "opencode"},
		Volumes: map[string]archive.VolumeInfo{"workspace": {UsedBytes: 4096, Size: "1Gi"}}}
	w, err := archive.NewWriter(&out, agentRestorePass, m)
	if err != nil {
		t.Fatal(err)
	}
	record := map[string]any{"apiVersion": "agenthive.io/v1alpha1", "kind": "AgentInstance", "metadata": map[string]any{"name": "abc123def456"},
		"spec": map[string]any{"name": "api-dev", "id": "abc123def456", "agentType": "opencode", "owner": "none:"}}
	if err := w.AddJSON("objects/AgentInstance/abc123def456.json", record); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func multipartRestore(t *testing.T, options any, file []byte) (string, *bytes.Buffer) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormField("options")
	raw, _ := json.Marshal(options)
	_, _ = part.Write(raw)
	fw, _ := mw.CreateFormFile("file", "agent.tar.gz.age")
	_, _ = fw.Write(file)
	_ = mw.Close()
	return mw.FormDataContentType(), &body
}

func TestPreviewAgentRestoreAPI(t *testing.T) {
	k8s, dyn, keys := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, keys, nil)
	file := agentBackupFile(t)
	post := func(options any, data []byte, withHeader bool) *httptest.ResponseRecorder {
		ct, body := multipartRestore(t, options, data)
		h := http.Header{"Content-Type": {ct}}
		if withHeader {
			h.Set(uploadHeader, "1")
		}
		return apiKeyE2ERequest(t, server, http.MethodPost, "/api/instance-restores/preview", body.String(), h)
	}
	if rec := post(map[string]string{"passphrase": agentRestorePass}, file, false); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("multipart without %s: %d %s", uploadHeader, rec.Code, rec.Body.String())
	}
	rec := post(map[string]string{"passphrase": agentRestorePass}, file, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var plan struct {
		Name          string `json:"name"`
		NameAvailable bool   `json:"nameAvailable"`
		Checksum      string `json:"checksum"`
		Volumes       []struct {
			Role     string `json:"role"`
			Restored bool   `json:"restored"`
		} `json:"volumes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Name != "api-dev" || !plan.NameAvailable || len(plan.Checksum) != 64 || len(plan.Volumes) != 1 || !plan.Volumes[0].Restored {
		t.Fatalf("plan = %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), agentRestorePass) {
		t.Fatal("the passphrase is in the response")
	}
	if rec := post(map[string]string{"passphrase": "a wrong but long passphrase"}, file, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong passphrase: %d", rec.Code)
	}
	if rec := post(map[string]string{"passphrase": "short"}, file, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("short passphrase: %d", rec.Code)
	}
	if rec := post(map[string]string{"passphrase": agentRestorePass}, file[:100], true); rec.Code != http.StatusBadRequest {
		t.Fatalf("cut-off file: %d", rec.Code)
	}
	if rec := post(map[string]string{"passphrase": agentRestorePass}, restoreTestBackupWith(t, agentRestorePass), true); rec.Code != http.StatusBadRequest {
		t.Fatalf("control-plane backup: %d %s", rec.Code, rec.Body.String())
	}
	// The options part must come first.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "agent.tar.gz.age")
	_, _ = fw.Write(file)
	_ = mw.Close()
	rec = apiKeyE2ERequest(t, server, http.MethodPost, "/api/instance-restores/preview", body.String(), http.Header{"Content-Type": {mw.FormDataContentType()}, uploadHeader: {"1"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("file first: %d", rec.Code)
	}
}

func TestRestoreNewAgentRefusesChangedPlan(t *testing.T) {
	k8s, dyn, keys := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, keys, nil)
	ct, body := multipartRestore(t, map[string]string{"passphrase": agentRestorePass, "planChecksum": strings.Repeat("0", 64)}, agentBackupFile(t))
	rec := apiKeyE2ERequest(t, server, http.MethodPost, "/api/instances/restore", body.String(), http.Header{"Content-Type": {ct}, uploadHeader: {"1"}})
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	list := apiKeyE2ERequest(t, server, http.MethodGet, "/api/instances", "", nil)
	if strings.Contains(list.Body.String(), "api-dev") {
		t.Fatal("a refused restore created an agent")
	}
}

// restoreTestBackupWith is a control-plane backup with passphrase.
func restoreTestBackupWith(t *testing.T, passphrase string) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := archive.NewWriter(&out, passphrase, archive.Manifest{Kind: archive.KindControlPlane})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestWriteAgentRestoreErrorTakenNameIsConflict(t *testing.T) {
	err := fmt.Errorf("%w: %w", instances.ErrRestoreRefused, instances.ErrAlreadyExists)
	w := httptest.NewRecorder()
	writeAgentRestoreError(w, err)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
}
