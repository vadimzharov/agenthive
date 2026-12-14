package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func webhookTestServer(t *testing.T) *ownershipTestServer {
	t.Helper()
	s := newOwnershipTestServer(t)
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	s.SetTemplateClient(fake.NewClientBuilder().WithScheme(scheme).Build(), ownershipTestNS)
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Role: "user", Via: "local"}}
	return s
}

func TestWebhookSecretIsWriteOnlyAndTestDoesNotPersist(t *testing.T) {
	s := webhookTestServer(t)
	s.addInstance(t, "existing", "bcdfghjklmnp", "local:alice")
	var logs bytes.Buffer
	s.auditLogger = NewAuditLogger(&logs)
	const pasted = "sentinel-webhook-secret"
	body := `{"name":"issue-agent","enabled":true,"auth":{"type":"token","header":"X-Token"},"filters":[{"path":"action","in":["labeled"]}],"prompt":"Handle issue #{{issue}}","variables":{"issue":{"path":"issue.number","type":"number"}},"target":{"agent":{"id":"bcdfghjklmnp"}},"secret":"` + pasted + `"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), pasted) {
		t.Fatal("pasted secret was returned")
	}
	var result webhookSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	secret := &corev1.Secret{}
	if err := s.templateClient.Get(context.Background(), clientKey(result.ID), secret); err != nil {
		t.Fatal(err)
	}
	if string(secret.Data["secret"]) != pasted {
		t.Fatal("secret not stored")
	}
	if strings.Contains(logs.String(), pasted) {
		t.Fatal("secret appeared in audit output")
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/webhooks/"+result.ID+"/rotate-secret", strings.NewReader(`{"generateSecret":true}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate status=%d body=%s", rec.Code, rec.Body.String())
	}
	var rotated map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	var generated string
	if err := json.Unmarshal(rotated["secret"], &generated); err != nil || generated == "" {
		t.Fatalf("generated secret absent from rotation response")
	}
	if strings.Contains(logs.String(), generated) {
		t.Fatal("generated secret appeared in audit output")
	}
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/webhooks/"+result.ID, nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), generated) {
		t.Fatal("generated secret was returned after rotation")
	}
	testBody := `{"headers":{},"payload":{"action":"labeled","issue":{"number":42}}}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/webhooks/"+result.ID+"/test", strings.NewReader(testBody))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "This task was started by a webhook") || strings.Contains(rec.Body.String(), pasted) {
		t.Fatalf("dry-run response status=%d body=%s", rec.Code, rec.Body.String())
	}
	obj := &v1alpha1.AgentWebhook{}
	if err := s.templateClient.Get(context.Background(), clientKey(result.ID), obj); err != nil {
		t.Fatal(err)
	}
	if len(obj.Status.History) != 0 || obj.Status.Started != 0 {
		t.Fatalf("dry-run persisted history/counters: %+v", obj.Status)
	}
}

func TestWebhookRoutesAreHiddenWhenAuthDisabled(t *testing.T) {
	s := newOwnershipTestServer(t)
	for _, tc := range []struct{ method, path string }{{"GET", "/api/webhooks"}, {"POST", "/api/webhooks"}, {"GET", "/api/webhooks/id"}, {"PUT", "/api/webhooks/id"}, {"DELETE", "/api/webhooks/id"}, {"POST", "/api/webhooks/id/test"}, {"POST", "/api/webhooks/id/rotate-secret"}} {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status=%d want 404", tc.method, tc.path, rec.Code)
		}
	}
}

func clientKey(id string) types.NamespacedName {
	return types.NamespacedName{Name: "wh-" + id, Namespace: ownershipTestNS}
}
