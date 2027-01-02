package apiserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestMutatingHandlerTimeoutExceedsHelmHookTimeout(t *testing.T) {
	if mutatingHandlerTimeout <= 15*time.Minute {
		t.Fatalf("mutating handler timeout %s must exceed the 15m Helm hook timeout", mutatingHandlerTimeout)
	}
}

func TestRejectChildPodLabelsForAgentHiveAccess(t *testing.T) {
	labels := instances.CreateRequest{Labels: map[string]string{"team": "payments"}}
	allowed := httptest.NewRecorder()
	if !rejectChildPodLabels(allowed, Identity{APIKeyScope: "user"}, labels) {
		t.Fatal("user API key unexpectedly rejected labels")
	}
	rejected := httptest.NewRecorder()
	if rejectChildPodLabels(rejected, Identity{APIKeyScope: "instance"}, labels) || rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "not supported") {
		t.Fatalf("AgentHive access labels response status=%d body=%s", rejected.Code, rejected.Body.String())
	}
}

func TestRejectDuplicateEnvKeys(t *testing.T) {
	if err := rejectDuplicateEnvKeys([]byte(`{"envValues":{"TOKEN":"one","TOKEN":"two"}}`)); err == nil {
		t.Fatal("duplicate env key accepted")
	}
	if err := rejectDuplicateEnvKeys([]byte(`{"envValues":{"TOKEN":"one=two"}}`)); err != nil {
		t.Fatalf("valid env body rejected: %v", err)
	}
}

func TestCreatePendingStatusMapping(t *testing.T) {
	if got := createPendingStatus(nil); got != http.StatusInternalServerError {
		t.Fatalf("post-record non-timeout status = %d, want 500", got)
	}
	if got := createPendingStatus(&instances.CreatePendingError{Timeout: true}); got != http.StatusGatewayTimeout {
		t.Fatalf("post-record timeout status = %d, want 504", got)
	}
}

func TestListTagFiltersNormalizeORAndComposeWithExistingFilters(t *testing.T) {
	ts := newTestServer(t)
	parent := instances.StoredSpec{Name: "parent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: instances.AgentClaude, Mode: "persistent", Owner: "local:alice", Tags: []string{"team:payments"}}
	child := instances.StoredSpec{Name: "child", ID: "qrstvwxz2456", Namespace: "hive-qrstvwxz2456", AgentType: instances.AgentClaude, Mode: "persistent", Owner: "local:alice", ParentID: parent.ID, Tags: []string{"experimental"}}
	other := instances.StoredSpec{Name: "other", ID: "vwxz24567890", Namespace: "hive-vwxz24567890", AgentType: instances.AgentClaude, Mode: "persistent", Owner: "local:bob", Tags: []string{"team:search"}}
	for i, spec := range []instances.StoredSpec{parent, child, other} {
		if err := ts.store.Reserve(context.Background(), spec, fmt.Sprintf("request-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	call := func(rawURL string, identity Identity, role string) []instances.Instance {
		t.Helper()
		ctx := withIdentity(context.Background(), identity, role)
		req := httptest.NewRequest(http.MethodGet, rawURL, nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		ts.handleList(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d: %s", rawURL, rec.Code, rec.Body.String())
		}
		var got []instances.Instance
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	admin := Identity{Subject: "local:admin"}
	got := call("/api/instances?tag=%20TEAM%3APAYMENTS%20&tag=TYPE%3ACLAUDE", admin, "admin")
	if len(got) != 3 {
		t.Fatalf("OR normalized system/user tags returned %d instances, want 3", len(got))
	}
	got = call("/api/instances?parent="+parent.ID+"&tag=EXPERIMENTAL", Identity{Subject: "local:alice"}, "user")
	if len(got) != 1 || got[0].Spec.ID != child.ID {
		t.Fatalf("parent AND tag filters = %#v", got)
	}
	got = call("/api/instances?owner=local%3Aalice&tag=TEAM%3APAYMENTS", admin, "admin")
	if len(got) != 1 || got[0].Spec.ID != parent.ID {
		t.Fatalf("owner AND tag filters = %#v", got)
	}
	got = call("/api/instances?tag=owner%3Alocal%3Aalice", Identity{Subject: "local:alice"}, "user")
	if len(got) != 0 {
		t.Fatalf("non-admin owner tag matched %#v", got)
	}
}

func TestNetworkPolicySettingsHandlerRequiredFieldsAndApplied(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	settings := instances.NewAgentSettingsStore(k8s, testNS)
	cfg := instances.DefaultConfig()
	cfg.AuthMode, cfg.AgentHiveNamespace = "local", testNS
	prov := instances.NewProvisioner(k8s, dyn, nil, nil, instances.NewStore(k8s, dyn, testNS), nil, settings, nil, cfg, nil)
	s := &Server{provisioner: prov, authMode: AuthModeLocal}

	missing := httptest.NewRecorder()
	s.handleSetNetworkPolicySettings(missing, httptest.NewRequest(http.MethodPut, "/api/settings/network-policy", strings.NewReader(`{"mode":"open"}`)))
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing ingressFrom status=%d body=%s", missing.Code, missing.Body.String())
	}

	good := httptest.NewRecorder()
	s.handleSetNetworkPolicySettings(good, httptest.NewRequest(http.MethodPut, "/api/settings/network-policy", strings.NewReader(`{"mode":"restricted","ingressFrom":[]}`)))
	if good.Code != http.StatusOK {
		t.Fatalf("save status=%d body=%s", good.Code, good.Body.String())
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(good.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if _, ok := response["applied"]; !ok {
		t.Fatalf("successful response lacks applied block: %s", good.Body.String())
	}
	proxyUnavailable := httptest.NewRecorder()
	s.handleSetNetworkPolicySettings(proxyUnavailable, httptest.NewRequest(http.MethodPut, "/api/settings/network-policy", strings.NewReader(`{"mode":"restricted","ingressFrom":[],"agentEgress":"open","egressProxyMode":"optional"}`)))
	if proxyUnavailable.Code != http.StatusUnprocessableEntity {
		t.Fatalf("uninstalled proxy status=%d body=%s, want 422", proxyUnavailable.Code, proxyUnavailable.Body.String())
	}
}

func TestNetworkPolicySettingHandlersFailWhenCurrentSettingsCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		handler func(*Server, http.ResponseWriter, *http.Request)
	}{
		{"network-policy", `{"mode":"restricted","ingressFrom":[]}`, (*Server).handleSetNetworkPolicySettings},
		{"network", `{"mode":"restricted","ingressFrom":[],"agentEgress":"open","attach":{}}`, (*Server).handleSetNetworkSettings},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k8s := fake.NewSimpleClientset()
			k8s.PrependReactor("get", "configmaps", func(ktesting.Action) (bool, runtime.Object, error) {
				return true, nil, fmt.Errorf("settings read failed")
			})
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
			cfg := instances.DefaultConfig()
			cfg.AuthMode, cfg.AgentHiveNamespace = "local", testNS
			prov := instances.NewProvisioner(k8s, dyn, nil, nil, instances.NewStore(k8s, dyn, testNS), nil, instances.NewAgentSettingsStore(k8s, testNS), nil, cfg, nil)
			s := &Server{provisioner: prov, authMode: AuthModeLocal}
			w := httptest.NewRecorder()
			tc.handler(s, w, httptest.NewRequest(http.MethodPut, "/api/settings/network-policy", strings.NewReader(tc.body)))
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status=%d body=%s, want 500", w.Code, w.Body.String())
			}
			if actions := k8s.Actions(); len(actions) != 1 || actions[0].GetVerb() != "get" {
				t.Fatalf("settings were written after failed read: %#v", actions)
			}
		})
	}
}

type fixedAuthenticator struct{ identity Identity }

func (a fixedAuthenticator) Auth(*http.Request) (Identity, error) { return a.identity, nil }

func TestNetworkPolicySettingsAdminOnly(t *testing.T) {
	s := &Server{authMode: AuthModeLocal, authenticator: fixedAuthenticator{identity: Identity{Subject: "local:user", Role: "user"}}}
	h := s.makeMiddleware("PUT /api/settings/network-policy", admin, false, false, false, func(http.ResponseWriter, *http.Request) { t.Fatal("non-admin reached handler") })
	r := httptest.NewRequest(http.MethodPut, "/api/settings/network-policy", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestEgressProxyAgentCountsExcludeDeletedAndFinishedTasks(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	requestedOn, requestedOff := true, false
	for _, spec := range []instances.StoredSpec{
		{ID: "usingagent123", Name: "using", Namespace: "hive-usingagent123", Mode: "persistent", EgressProxyApplied: true},
		{ID: "pendingagent12", Name: "pending", Namespace: "hive-pendingagent12", Mode: "persistent", EgressProxy: &requestedOn},
		{ID: "normalagent123", Name: "normal", Namespace: "hive-normalagent123", Mode: "persistent", EgressProxy: &requestedOff},
		{ID: "deletedagent12", Name: "deleted", Namespace: "hive-deletedagent12", Mode: "persistent"},
		{ID: "finishedtask12", Name: "finished", Namespace: "hive-finishedtask12", Mode: "task", TaskStatus: "Succeeded"},
	} {
		if err := ts.store.Reserve(ctx, spec, "request"); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := ts.store.GetCR(ctx, "deletedagent12")
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.store.RequestDelete(ctx, deleted, "delete-request"); err != nil {
		t.Fatal(err)
	}
	got, err := ts.egressProxyAgents(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 3 || got.Using != 1 || len(got.Pending) != 1 || got.Pending[0].ID != "pendingagent12" {
		t.Fatalf("egress proxy agent counts = %+v", got)
	}
}

func TestNetworkPolicySettingsAuthNoneReportsEffectiveOpen(t *testing.T) {
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	settings := instances.NewAgentSettingsStore(k8s, testNS)
	if err := settings.SetNetworkPolicySetting(context.Background(), instances.NetworkPolicySetting{Mode: "restricted"}); err != nil {
		t.Fatal(err)
	}
	cfg := instances.DefaultConfig()
	cfg.AuthMode, cfg.AgentHiveNamespace = "none", testNS
	prov := instances.NewProvisioner(k8s, dyn, nil, nil, instances.NewStore(k8s, dyn, testNS), nil, settings, nil, cfg, nil)
	s := &Server{provisioner: prov, authMode: AuthModeNone}
	w := httptest.NewRecorder()
	s.handleGetNetworkPolicySettings(w, httptest.NewRequest(http.MethodGet, "/api/settings/network-policy", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var got networkPolicySettingsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "restricted" || got.EffectiveMode != "open" || !got.AuthModeIgnoresRestriction {
		t.Fatalf("unexpected auth-none response: %+v", got)
	}
	k8s.PrependReactor("get", "deployments", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("status read unavailable")
	})
	s.SetEgressProxyStatusClient(k8s, testNS)
	w = httptest.NewRecorder()
	s.handleGetNetworkPolicySettings(w, httptest.NewRequest(http.MethodGet, "/api/settings/network-policy", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("proxy status read changed network settings response status to %d", w.Code)
	}
	var degraded networkPolicySettingsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &degraded); err != nil {
		t.Fatal(err)
	}
	if degraded.EgressProxy != nil {
		t.Fatalf("unavailable proxy status should be omitted: %+v", degraded.EgressProxy)
	}
	w = httptest.NewRecorder()
	s.handleSetNetworkPolicySettings(w, httptest.NewRequest(http.MethodPut, "/api/settings/network-policy", strings.NewReader(`{"mode":"open","ingressFrom":[],"agentEgress":"open"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("proxy status read changed saved network settings response status to %d: %s", w.Code, w.Body.String())
	}
}

func TestCredentialListExposesNeedsValueWithoutReturningSecretValues(t *testing.T) {
	ts := newTestServer(t)
	ts.creds = credentials.NewManager(ts.k8s, testNS)
	ctx := withIdentity(actor.With(context.Background(), "local:alice"), Identity{Subject: "local:alice"}, "user")
	credential, err := ts.creds.Create(ctx, credentials.CreateRequest{Name: "restored-env", Kind: credentials.KindEnv, EnvValues: map[string]string{"TOKEN": "temporary-value"}})
	if err != nil {
		t.Fatal(err)
	}
	cmName := "credential-" + credential.ID
	cm, err := ts.k8s.CoreV1().ConfigMaps(testNS).Get(ctx, cmName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Annotations = map[string]string{"agenthive.io/needs-value": "true"}
	if _, err := ts.k8s.CoreV1().ConfigMaps(testNS).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	ts.handleListCredentials(w, httptest.NewRequest(http.MethodGet, "/api/credentials", nil).WithContext(ctx))
	if w.Code != http.StatusOK {
		t.Fatalf("list status %d: %s", w.Code, w.Body.String())
	}
	var rows []credentialResponse
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == credential.ID {
			if !row.NeedsValue {
				t.Fatal("needsValue is false")
			}
			if strings.Contains(w.Body.String(), "temporary-value") {
				t.Fatal("list response contains credential value")
			}
			return
		}
	}
	t.Fatalf("credential %q missing from response: %s", credential.ID, w.Body.String())
}

func TestCredentialHandlersNeverReturnSecretValues(t *testing.T) {
	ts := newTestServer(t)
	ts.creds = credentials.NewManager(ts.k8s, testNS)
	ctx := withIdentity(actor.With(context.Background(), "local:alice"), Identity{Subject: "local:alice"}, "user")
	const sentinel = "unique-secret-sentinel-370"
	create := httptest.NewRequest(http.MethodPost, "/api/credentials", strings.NewReader(`{"name":"edit-me","kind":"env","envValues":{"TOKEN":"`+sentinel+`"}}`)).WithContext(ctx)
	created := httptest.NewRecorder()
	ts.handleCreateCredential(created, create)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status %d: %s", created.Code, created.Body.String())
	}
	var meta credentials.Credential
	if err := json.Unmarshal(created.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	check := func(label, body string) {
		t.Helper()
		if strings.Contains(body, sentinel) {
			t.Errorf("%s response contains secret sentinel", label)
		}
	}
	check("create", created.Body.String())
	listReq := httptest.NewRequest(http.MethodGet, "/api/credentials", nil).WithContext(ctx)
	list := httptest.NewRecorder()
	ts.handleListCredentials(list, listReq)
	if list.Code != http.StatusOK {
		t.Fatalf("list status %d: %s", list.Code, list.Body.String())
	}
	check("list", list.Body.String())
	update := httptest.NewRequest(http.MethodPut, "/api/credentials/"+meta.ID, strings.NewReader(`{"envValues":{"TOKEN":"replacement"}}`)).WithContext(ctx)
	update.SetPathValue("id", meta.ID)
	updated := httptest.NewRecorder()
	ts.handleUpdateCredential(updated, update)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status %d: %s", updated.Code, updated.Body.String())
	}
	check("update", updated.Body.String())
}

func TestCredentialDescriptionsForEveryKind(t *testing.T) {
	ts := newTestServer(t)
	ts.creds = credentials.NewManager(ts.k8s, testNS)
	ts.provisioner = instances.NewProvisioner(ts.k8s, ts.dyn, nil, nil, ts.store, ts.creds, nil, nil, instances.ProvisionerConfig{}, nil)
	ctx := withIdentity(actor.With(context.Background(), "local:alice"), Identity{Subject: "local:alice"}, "user")
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	sshKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	tests := []struct{ kind, name, body, update string }{
		{"ssh", "desc-ssh", `"sshPrivateKey":` + string(mustJSON(t, sshKey)), `"sshPrivateKey":` + string(mustJSON(t, sshKey))},
		{"env", "desc-env", `"envValues":{"TOKEN":"secret"}`, `"envValues":{"TOKEN":null}`},
		{"registry", "desc-registry", `"registryServer":"registry.example","registryUsername":"user","registryPassword":"password"`, ""},
		{"file", "desc-file", `"fileName":"config.txt","contentBase64":"` + base64.StdEncoding.EncodeToString([]byte("value")) + `"`, ""},
	}
	ids := map[string]string{}
	for _, tc := range tests {
		body := `{"name":"` + tc.name + `","kind":"` + tc.kind + `","description":"initial description",` + tc.body + `}`
		w := httptest.NewRecorder()
		ts.handleCreateCredential(w, httptest.NewRequest(http.MethodPost, "/api/credentials", strings.NewReader(body)).WithContext(ctx))
		if w.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", tc.kind, w.Code, w.Body.String())
		}
		var meta credentials.Credential
		if err := json.Unmarshal(w.Body.Bytes(), &meta); err != nil {
			t.Fatal(err)
		}
		if meta.Description != "initial description" {
			t.Fatalf("create %s description = %q", tc.kind, meta.Description)
		}
		ids[tc.kind] = meta.ID
	}
	tooLong := `{"name":"desc-too-long","kind":"env","description":"` + strings.Repeat("x", 501) + `","envValues":{"TOKEN":"secret"}}`
	badDescription := httptest.NewRecorder()
	ts.handleCreateCredential(badDescription, httptest.NewRequest(http.MethodPost, "/api/credentials", strings.NewReader(tooLong)).WithContext(ctx))
	if badDescription.Code != http.StatusBadRequest || !strings.Contains(badDescription.Body.String(), "500 characters") {
		t.Fatalf("overlong description status=%d body=%s", badDescription.Code, badDescription.Body.String())
	}
	list := httptest.NewRecorder()
	ts.handleListCredentials(list, httptest.NewRequest(http.MethodGet, "/api/credentials", nil).WithContext(ctx))
	if list.Code != http.StatusOK {
		t.Fatalf("list: %d %s", list.Code, list.Body.String())
	}
	var listed []struct {
		Kind        string `json:"kind"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	for _, tc := range tests {
		found := false
		for _, item := range listed {
			if item.Kind == tc.kind && item.Description == "initial description" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("list omitted %s description: %s", tc.kind, list.Body.String())
		}
	}
	for _, tc := range tests {
		updateBody := `{"description":"updated description"}`
		if tc.update != "" {
			updateBody = strings.TrimSuffix(updateBody, "}") + "," + tc.update + "}"
		}
		update := httptest.NewRequest(http.MethodPut, "/api/credentials/"+ids[tc.kind], strings.NewReader(updateBody)).WithContext(ctx)
		update.SetPathValue("id", ids[tc.kind])
		updated := httptest.NewRecorder()
		ts.handleUpdateCredential(updated, update)
		if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"description":"updated description"`) {
			t.Fatalf("update %s: %d %s", tc.kind, updated.Code, updated.Body.String())
		}
		clearBody := `{"description":""}`
		if tc.kind == "env" {
			clearBody = `{"description":"","envValues":{"TOKEN":null}}`
		}
		clear := httptest.NewRequest(http.MethodPut, "/api/credentials/"+ids[tc.kind], strings.NewReader(clearBody)).WithContext(ctx)
		clear.SetPathValue("id", ids[tc.kind])
		cleared := httptest.NewRecorder()
		ts.handleUpdateCredential(cleared, clear)
		if cleared.Code != http.StatusOK || strings.Contains(cleared.Body.String(), `"description":"`) {
			t.Fatalf("clear %s: %d %s", tc.kind, cleared.Code, cleared.Body.String())
		}
	}
}

func TestUsedByHandlersUseStoredSpecsAndPreserveVisibility(t *testing.T) {
	ts := newTestServer(t)
	ts.creds = credentials.NewManager(ts.k8s, testNS)
	ts.agentSettings = instances.NewAgentSettingsStore(ts.k8s, testNS)
	adminCtx := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	cred, err := ts.creds.Create(adminCtx, credentials.CreateRequest{Name: "shared-env", Kind: credentials.KindEnv, Shared: true, EnvValues: map[string]string{"TOKEN": "value"}})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := ts.agentSettings.CreateRepository(actor.With(context.Background(), "local:alice"), instances.SavedRepository{URL: "git@github.com:org/alice.git"})
	if err != nil {
		t.Fatal(err)
	}
	for i, spec := range []instances.StoredSpec{
		{Name: "alice-agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentClaude, RepoURL: repo.URL, SSHCredentialID: cred.ID},
		{Name: "bob-agent", ID: "qrstvwxz2456", Namespace: "hive-qrstvwxz2456", Owner: "local:bob", AgentType: instances.AgentCodex, RepoURL: repo.URL, SSHCredentialID: cred.ID},
	} {
		if err := ts.store.Reserve(context.Background(), spec, fmt.Sprintf("usedby-%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	call := func(endpoint string, identity Identity, role string) []map[string]any {
		t.Helper()
		ctx := withIdentity(actor.WithRole(actor.With(context.Background(), identity.Subject), role), identity, role)
		req := httptest.NewRequest(http.MethodGet, endpoint, nil).WithContext(ctx)
		w := httptest.NewRecorder()
		if endpoint == "/api/credentials" {
			ts.handleListCredentials(w, req)
		} else {
			ts.handleListRepositories(w, req)
		}
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status %d: %s", endpoint, w.Code, w.Body.String())
		}
		var rows []map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	check := func(endpoint string, identity Identity, role string, want []string) {
		t.Helper()
		rows := call(endpoint, identity, role)
		if len(rows) != 1 {
			t.Fatalf("GET %s returned %d rows, want 1", endpoint, len(rows))
		}
		got, ok := rows[0]["usedBy"].([]any)
		if !ok || len(got) != len(want) {
			t.Fatalf("GET %s usedBy = %#v, want %#v", endpoint, rows[0]["usedBy"], want)
		}
		for i, name := range want {
			if got[i] != name {
				t.Fatalf("GET %s usedBy = %#v, want %#v", endpoint, got, want)
			}
		}
	}
	for _, endpoint := range []string{"/api/credentials", "/api/repositories"} {
		check(endpoint, Identity{Subject: "local:admin"}, "admin", []string{"alice-agent", "bob-agent"})
		check(endpoint, Identity{Subject: "local:alice"}, "user", []string{"alice-agent"})
		check(endpoint, Identity{Subject: "local:alice", Via: "api-key", APIKeyScope: "instance", Instance: "bcdfghjklmnp"}, "user", []string{"alice-agent"})
	}
	for _, action := range ts.k8s.Actions() {
		if action.GetVerb() == "get" || action.GetVerb() == "list" {
			switch action.GetResource().Resource {
			case "statefulsets", "pods", "persistentvolumeclaims", "namespaces":
				t.Errorf("Used by endpoint made per-agent Kubernetes %s on %s", action.GetVerb(), action.GetResource().Resource)
			}
		}
	}
}

func TestHandleRerunEmptyAndMalformedBody(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{
		Name:             "rerun-handler-test",
		ID:               "bcdfghjklmnp",
		Namespace:        "hive-bcdfghjklmnp",
		Mode:             "task",
		AgentType:        instances.AgentOpenCode,
		WorkloadName:     "opencode-01",
		TaskInstructions: "run existing instructions",
		TaskRun:          1,
		TaskStatus:       "Succeeded",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	s.mux.HandleFunc("POST /api/instances/{id}/rerun", s.handleRerun)

	req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/rerun", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("empty body status = %d, want %d: %s", rec.Code, http.StatusAccepted, rec.Body.String())
	}

	req = httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/rerun", strings.NewReader("{"))
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	tooLong, _ := json.Marshal(instances.RerunRequest{TaskHandoff: &instances.TaskHandoffRequest{Request: strings.Repeat("x", instances.MaxTaskHandoffRequestBytes+1)}})
	req = httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/rerun", strings.NewReader(string(tooLong)))
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized handoff request status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestHandleDeleteProtectedWithConfirmationReturnsConflict(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{Name: "protected", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: instances.AgentClaude, Owner: "local:alice", DeletionProtection: true}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("DELETE", "/api/instances/"+spec.ID+"?confirm=true", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleDelete(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "deletion protection is on; turn it off first") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	cr, err := s.store.GetCR(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.DeletionTimestamp != nil {
		t.Fatal("protected delete initiated teardown")
	}
}

func TestDeletionProtectionToggleOwnerAdminAndForeignUser(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{Name: "toggle", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: instances.AgentClaude, Owner: "local:alice"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	call := func(subject, role string, enabled bool) *httptest.ResponseRecorder {
		ctx := actor.With(context.Background(), subject)
		if role == "admin" {
			ctx = actor.WithRole(ctx, "admin")
		}
		ctx = withIdentity(ctx, Identity{Subject: subject}, role)
		body := `{"enabled":` + strconv.FormatBool(enabled) + `}`
		req := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/deletion-protection", strings.NewReader(body)).WithContext(ctx)
		req.SetPathValue("id", spec.ID)
		rec := httptest.NewRecorder()
		s.handleSetDeletionProtection(rec, req)
		return rec
	}
	if rec := call("local:alice", "", true); rec.Code != http.StatusOK {
		t.Fatalf("owner status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call("local:admin", "admin", false); rec.Code != http.StatusOK {
		t.Fatalf("admin status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call("local:bob", "", true); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestDeletionProtectionRetryExhaustionReturnsConflict(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{Name: "retry-conflict", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: instances.AgentClaude, Owner: "local:alice"}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	s.dyn.PrependReactor("patch", "agentinstances", func(ktesting.Action) (bool, runtime.Object, error) {
		// The real API server's answer to a failed JSON Patch test op.
		return true, nil, &apierrors.StatusError{ErrStatus: metav1.Status{
			Status: metav1.StatusFailure, Code: 422, Reason: metav1.StatusReasonInvalid,
			Message: "the server rejected our request due to an error in our request",
		}}
	})
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("PUT", "/api/instances/"+spec.ID+"/deletion-protection", strings.NewReader(`{"enabled":true}`)).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleSetDeletionProtection(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s; want 409", rec.Code, rec.Body.String())
	}
}

func TestDetachedContextSurvivesCancellation(t *testing.T) {
	// Build a request whose context is already cancelled.
	parentCtx, cancel := context.WithCancel(context.Background())
	cancel()

	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(parentCtx)

	timeout := 10 * time.Second
	ctx, cancelFn := detachedContext(r, timeout)
	defer cancelFn()

	// Parent is cancelled but detached context must still be alive.
	if ctx.Err() != nil {
		t.Fatalf("detachedContext should not be cancelled, but got: %v", ctx.Err())
	}

	// Deadline should be set roughly to now + timeout.
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("detachedContext should have a deadline")
	}

	elapsed := time.Until(deadline)
	if elapsed < timeout*9/10 || elapsed > timeout {
		t.Fatalf("deadline should be ~%v from now, got %v", timeout, elapsed)
	}
}

func TestResolveCredentialRequestNamesBlocksForeignCredentials(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")

	// Create alice's personal credential
	aliceCtx := actor.WithRole(actor.With(context.Background(), "local:alice"), "admin")
	aliceCred, err := manager.Create(aliceCtx, credentials.CreateRequest{
		Name:      "alice-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatalf("create alice cred: %v", err)
	}

	// Create admin's credential
	adminCreateCtx := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	_, err = manager.Create(adminCreateCtx, credentials.CreateRequest{
		Name:      "admin-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatalf("create admin cred: %v", err)
	}

	// Admin tries to attach alice's credential by ID
	w := httptest.NewRecorder()
	adminIdentity := Identity{Subject: "local:admin"}
	adminCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), adminIdentity, "admin")
	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(adminCtx)
	sshID := ""
	sshName := ""
	envIDs := []string{aliceCred.ID}
	envNames := []string{}
	regIDs := []string{}
	regNames := []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames, nil, nil)
	if err == nil {
		t.Fatal("admin attaching alice's credential should fail")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("error should use #214 template: %v", err)
	}

	// Admin name lookup should not list alice's credential
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(adminCtx)
	sshID = ""
	sshName = "alice-env"
	envIDs = []string{}
	envNames = []string{}
	regIDs = []string{}
	regNames = []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames, nil, nil)
	if err == nil {
		t.Fatal("admin resolving alice's credential by name should fail")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("error should use #214 template: %v", err)
	}
}

func TestResolveCredentialRequestNamesAmbiguousForAdmin(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")

	// Admin creates "env1"
	adminCreateCtx := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	_, err := manager.Create(adminCreateCtx, credentials.CreateRequest{
		Name:      "env1",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// none: creates "env1"
	noneCtx := actor.WithRole(context.Background(), "admin")
	_, err = manager.Create(noneCtx, credentials.CreateRequest{
		Name:      "env1",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Admin resolves "env1" — should be ambiguous (both are accessible)
	w := httptest.NewRecorder()
	adminIdentity := Identity{Subject: "local:admin"}
	adminCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), adminIdentity, "admin")
	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(adminCtx)
	sshID := ""
	sshName := "env1"
	envIDs := []string{}
	envNames := []string{}
	regIDs := []string{}
	regNames := []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames, nil, nil)
	if err == nil {
		t.Fatal("admin resolving ambiguous name should fail")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("error should mention ambiguity: %v", err)
	}
}

func TestResolveCredentialRequestNamesWithRealManager(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")

	// Create alice's credential
	aliceCreateCtx := actor.With(context.Background(), "local:alice")
	cred, err := manager.Create(aliceCreateCtx, credentials.CreateRequest{
		Name:      "alice-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Alice resolves her own credential by ID — should succeed
	w := httptest.NewRecorder()
	aliceIdentity := Identity{Subject: "local:alice"}
	aliceCtx := withIdentity(actor.With(context.Background(), "local:alice"), aliceIdentity, "")
	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(aliceCtx)
	sshID := ""
	sshName := ""
	envIDs := []string{cred.ID}
	envNames := []string{}
	regIDs := []string{}
	regNames := []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames, nil, nil)
	if err != nil {
		t.Fatalf("alice resolving own credential by ID: %v", err)
	}

	// Alice resolves by name — should succeed
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(aliceCtx)
	sshID = ""
	sshName = ""
	envIDs = []string{}
	envNames = []string{"alice-env"}
	regIDs = []string{}
	regNames = []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames, nil, nil)
	if err != nil {
		t.Fatalf("alice resolving own credential by name: %v", err)
	}
	if len(envIDs) != 1 || envIDs[0] != cred.ID {
		t.Fatalf("resolved IDs = %v, want [%s]", envIDs, cred.ID)
	}
	if w.Header().Get("Deprecation") == "" {
		t.Fatal("expected Deprecation header when resolving by name")
	}
}

// On update, a credential already attached to the instance stays usable
// even when the caller couldn't attach it anew (plan v2 section 4): an
// admin editing alice's instance sends her attached key back unchanged.
// Adding another of alice's credentials is still refused.
func TestResolveCredentialRequestNamesAcceptsAttachedOnUpdate(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")
	aliceCtx := actor.WithRole(actor.With(context.Background(), "local:alice"), "user")
	attachedCred, err := manager.Create(aliceCtx, credentials.CreateRequest{Name: "alice-attached", Kind: credentials.KindEnv, EnvValues: map[string]string{"K": "dummy"}})
	if err != nil {
		t.Fatalf("create attached cred: %v", err)
	}
	otherCred, err := manager.Create(aliceCtx, credentials.CreateRequest{Name: "alice-other", Kind: credentials.KindEnv, EnvValues: map[string]string{"K": "dummy"}})
	if err != nil {
		t.Fatalf("create other cred: %v", err)
	}
	adminCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin"}, "admin")
	attached := map[string]bool{attachedCred.ID: true}
	run := func(ids []string) error {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/api/instances/x", nil).WithContext(adminCtx)
		sshID, sshName := "", ""
		envNames, regIDs, regNames := []string{}, []string{}, []string{}
		return resolveCredentialRequestNames(w, r, manager, attached, &sshID, &sshName, &ids, &envNames, &regIDs, &regNames, nil, nil)
	}
	if err := run([]string{attachedCred.ID}); err != nil {
		t.Fatalf("admin re-sending alice's attached credential: %v", err)
	}
	err = run([]string{attachedCred.ID, otherCred.ID})
	if err == nil {
		t.Fatal("admin adding another of alice's credentials should fail")
	}
	want := `env credential "` + otherCred.ID + `" does not exist -- detach it or recreate it`
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}

// TestK8sSandboxSettingsValidation: PUT /api/settings/k8s-sandbox validates
// podSecurityLevel — "privileged" → 400, empty → defaults to "restricted".
func TestK8sSandboxSettingsValidation(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	settings := instances.NewAgentSettingsStore(clientset, testNS)

	// We need a provisioner with a k8s client for RelabelSandboxNamespaces.
	// Use the same fake clientset — no sandbox namespaces exist, so the list returns empty.
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(clientset, dyn, testNS)
	prov := instances.NewProvisioner(clientset, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

	srv := &Server{
		agentSettings: settings,
		provisioner:   prov,
		mux:           http.NewServeMux(),
	}
	srv.mux.HandleFunc("PUT /api/settings/k8s-sandbox", func(w http.ResponseWriter, r *http.Request) {
		srv.handleSetK8sSandboxSettings(w, r)
	})

	// "privileged" → 400
	{
		body := strings.NewReader(`{"podSecurityLevel":"privileged"}`)
		req := httptest.NewRequest("PUT", "/api/settings/k8s-sandbox", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("privileged: status = %d, want 400", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "podSecurityLevel must be") {
			t.Fatalf("privileged: body = %s", rec.Body.String())
		}
	}

	// empty → defaults to restricted (200)
	{
		body := strings.NewReader(`{}`)
		req := httptest.NewRequest("PUT", "/api/settings/k8s-sandbox", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("empty: status = %d, want 200", rec.Code)
		}
		// Verify the saved value
		got, err := settings.GetK8sSandboxSettings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.PodSecurityLevel != "restricted" {
			t.Fatalf("saved podSecurityLevel = %q, want restricted", got.PodSecurityLevel)
		}
	}

	// "baseline" → 200
	{
		body := strings.NewReader(`{"podSecurityLevel":"baseline"}`)
		req := httptest.NewRequest("PUT", "/api/settings/k8s-sandbox", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("baseline: status = %d, want 200", rec.Code)
		}
	}

	// "restricted" → 200
	{
		body := strings.NewReader(`{"podSecurityLevel":"restricted"}`)
		req := httptest.NewRequest("PUT", "/api/settings/k8s-sandbox", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("restricted: status = %d, want 200", rec.Code)
		}
	}
}

// TestBuildkitIsolationSettingsValidation: PUT /api/capabilities/buildkit/isolation
// validates isolation mode and kata RuntimeClass requirement.
func TestBuildkitIsolationSettingsValidation(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	settings := instances.NewAgentSettingsStore(clientset, testNS)

	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(clientset, dyn, testNS)
	prov := instances.NewProvisioner(clientset, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

	srv := &Server{
		agentSettings: settings,
		provisioner:   prov,
		mux:           http.NewServeMux(),
	}
	srv.mux.HandleFunc("PUT /api/capabilities/buildkit/isolation", func(w http.ResponseWriter, r *http.Request) {
		srv.handleSetBuildkitIsolationSettings(w, r)
	})
	srv.mux.HandleFunc("GET /api/capabilities/buildkit/isolation", func(w http.ResponseWriter, r *http.Request) {
		srv.handleGetBuildkitIsolationSettings(w, r)
	})

	// Unknown isolation → 400
	{
		body := strings.NewReader(`{"isolation":"unknown"}`)
		req := httptest.NewRequest("PUT", "/api/capabilities/buildkit/isolation", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("unknown isolation: status = %d, want 400", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "isolation must be") {
			t.Fatalf("unknown isolation: body = %s", rec.Body.String())
		}
	}

	// Empty isolation → defaults to rootless (200)
	{
		body := strings.NewReader(`{}`)
		req := httptest.NewRequest("PUT", "/api/capabilities/buildkit/isolation", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("empty isolation: status = %d, want 200", rec.Code)
		}
		got, err := settings.GetBuildkitIsolationSettings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.Isolation != "rootless" {
			t.Fatalf("saved isolation = %q, want rootless", got.Isolation)
		}
	}

	// "rootless" → 200
	{
		body := strings.NewReader(`{"isolation":"rootless"}`)
		req := httptest.NewRequest("PUT", "/api/capabilities/buildkit/isolation", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("rootless: status = %d, want 200", rec.Code)
		}
	}

	// "privileged" → 200
	{
		body := strings.NewReader(`{"isolation":"privileged"}`)
		req := httptest.NewRequest("PUT", "/api/capabilities/buildkit/isolation", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("privileged: status = %d, want 200", rec.Code)
		}
	}

	// "kata" without runtimeClassName → 400
	{
		body := strings.NewReader(`{"isolation":"kata"}`)
		req := httptest.NewRequest("PUT", "/api/capabilities/buildkit/isolation", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("kata no runtimeClass: status = %d, want 400", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "runtimeClassName") {
			t.Fatalf("kata no runtimeClass: body = %s", rec.Body.String())
		}
	}

	// "kata" with non-existent runtimeClassName → 400 (fake client has no RuntimeClasses)
	{
		body := strings.NewReader(`{"isolation":"kata","runtimeClassName":"kata-clh"}`)
		req := httptest.NewRequest("PUT", "/api/capabilities/buildkit/isolation", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("kata nonexistent RC: status = %d, want 400", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "does not exist") {
			t.Fatalf("kata nonexistent RC: body = %s", rec.Body.String())
		}
	}

	// GET defaults
	{
		req := httptest.NewRequest("GET", "/api/capabilities/buildkit/isolation", nil)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		var public map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &public); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || len(public) != 3 || public["isolation"] == nil || public["userNamespace"] == nil || public["runtimeClassName"] == nil {
			t.Fatalf("public buildkit isolation response = %s", rec.Body.String())
		}
		for _, hidden := range []string{"image", "resources", "buildkitRepository"} {
			if _, ok := public[hidden]; ok {
				t.Errorf("public response contains admin field %q", hidden)
			}
		}
	}
	// Defaults remain rootless and do not require a settings write.
	{
		settings2 := instances.NewAgentSettingsStore(fake.NewSimpleClientset(), testNS)
		got, err := settings2.GetBuildkitIsolationSettings(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.Isolation != "rootless" {
			t.Fatalf("default isolation = %q, want rootless", got.Isolation)
		}
		if !got.UserNamespace {
			t.Fatal("default userNamespace = false, want true")
		}
		if got.RuntimeClassName != "" {
			t.Fatalf("default runtimeClassName = %q, want empty", got.RuntimeClassName)
		}
	}
}

// TestCapabilityNamespaceDefaultsHandler: GET defaults, PUT then GET,
// 400 on invalid quota and invalid limitRange.
func TestCapabilityNamespaceDefaultsHandler(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	settings := instances.NewAgentSettingsStore(clientset, testNS)

	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(clientset, dyn, testNS)
	prov := instances.NewProvisioner(clientset, nil, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)

	srv := &Server{
		agentSettings: settings,
		provisioner:   prov,
		mux:           http.NewServeMux(),
	}
	srv.mux.HandleFunc("GET /api/settings/capability-namespace-defaults", func(w http.ResponseWriter, r *http.Request) {
		srv.handleGetCapabilityNamespaceDefaults(w, r)
	})
	srv.mux.HandleFunc("PUT /api/settings/capability-namespace-defaults", func(w http.ResponseWriter, r *http.Request) {
		srv.handleSetCapabilityNamespaceDefaults(w, r)
	})

	// GET defaults
	{
		req := httptest.NewRequest("GET", "/api/settings/capability-namespace-defaults", nil)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET defaults: status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "250m") {
			t.Fatalf("GET defaults: body = %s", rec.Body.String())
		}
	}

	// PUT then GET
	{
		body := strings.NewReader(`{"quotaMaxPods":"20","quotaCpuRequests":"8","quotaMemoryRequests":"16Gi","quotaMemoryLimits":"32Gi","quotaStorageRequests":"100Gi","quotaMaxPvcs":"20","defaultRequestCpu":"500m","defaultRequestMemory":"1Gi","defaultLimitMemory":"4Gi"}`)
		req := httptest.NewRequest("PUT", "/api/settings/capability-namespace-defaults", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("PUT: status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "20") {
			t.Fatalf("PUT: body = %s", rec.Body.String())
		}

		// GET should return the saved values
		req = httptest.NewRequest("GET", "/api/settings/capability-namespace-defaults", nil)
		rec = httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET after PUT: status = %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "500m") {
			t.Fatalf("GET after PUT: body = %s", rec.Body.String())
		}
	}

	// 400 on invalid quota
	{
		body := strings.NewReader(`{"quotaMaxPods":"abc"}`)
		req := httptest.NewRequest("PUT", "/api/settings/capability-namespace-defaults", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("invalid quota: status = %d, want 400", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "quotaMaxPods") {
			t.Fatalf("invalid quota: body = %s", rec.Body.String())
		}
	}

	// 400 on invalid limitRange
	{
		body := strings.NewReader(`{"defaultRequestCpu":"abc"}`)
		req := httptest.NewRequest("PUT", "/api/settings/capability-namespace-defaults", body)
		rec := httptest.NewRecorder()
		srv.mux.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("invalid limitRange: status = %d, want 400", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "defaultRequestCpu") {
			t.Fatalf("invalid limitRange: body = %s", rec.Body.String())
		}
	}
}

func TestHandleStopTaskMode(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{
		Name: "taskstop", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		Mode: "task", AgentType: instances.AgentOpenCode, Owner: "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/stop", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleStop(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stop task-mode: status = %d, want 409", rec.Code)
	}
}

func TestHandleStopAlreadyStopped(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: instances.AgentOpenCode, Stopped: true, Owner: "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/stop", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleStop(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stop already stopped: status = %d, want 409", rec.Code)
	}
}

func TestHandleStopNotFound(t *testing.T) {
	s := newTestServer(t)
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("POST", "/api/instances/nonexistent/stop", nil).WithContext(ctx)
	req.SetPathValue("id", "nonexistent")
	rec := httptest.NewRecorder()
	s.handleStop(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("stop not found: status = %d, want 404", rec.Code)
	}
}

func TestHandleStartAlreadyRunning(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: instances.AgentOpenCode, Stopped: false, Owner: "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/start", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleStart(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("start already running: status = %d, want 409", rec.Code)
	}
}

func TestHandleStartNotFound(t *testing.T) {
	s := newTestServer(t)
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("POST", "/api/instances/nonexistent/start", nil).WithContext(ctx)
	req.SetPathValue("id", "nonexistent")
	rec := httptest.NewRecorder()
	s.handleStart(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("start not found: status = %d, want 404", rec.Code)
	}
}

func TestHandleStopPreviewSandboxDisabled(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: instances.AgentOpenCode, Owner: "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("GET", "/api/instances/"+spec.ID+"/stop-preview", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleStopPreview(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stop-preview: status = %d, want 200", rec.Code)
	}
	var preview instances.SandboxStopPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("stop-preview response: %v", err)
	}
	if preview.SandboxNamespace != "" {
		t.Errorf("SandboxNamespace = %q, want empty", preview.SandboxNamespace)
	}
}

func TestHandleStopPreviewWithSandbox(t *testing.T) {
	s := newTestServer(t)
	ns := "hive-bcdfghjklmnp-sandbox"
	depReplicas := int32(2)

	if _, err := s.k8s.AppsV1().Deployments(ns).Create(context.Background(), &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: ns},
		Spec:       appsv1.DeploymentSpec{Replicas: &depReplicas},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	spec := instances.StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType:         instances.AgentOpenCode,
		K8sSandboxEnabled: true,
		Owner:             "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("GET", "/api/instances/"+spec.ID+"/stop-preview", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleStopPreview(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stop-preview: status = %d, want 200", rec.Code)
	}
	var preview instances.SandboxStopPreview
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("stop-preview response: %v", err)
	}
	if preview.SandboxNamespace != ns {
		t.Errorf("SandboxNamespace = %q, want %q", preview.SandboxNamespace, ns)
	}
	if len(preview.Scaled) != 1 || preview.Scaled[0].Name != "web" {
		t.Errorf("Scaled = %v, want [{Kind:Deployment Name:web Replicas:2}]", preview.Scaled)
	}
}

func TestHandleRestartStoppedIsConflict(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{
		Name: "dev", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq",
		AgentType: instances.AgentOpenCode, Stopped: true, Owner: "local:alice",
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateStatus(context.Background(), spec.ID, func(st *v1alpha1.AgentInstanceStatus) { st.Provisioning = false }); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/restart", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleRestart(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped") {
		t.Fatalf("restart stopped: status = %d body %q, want 409 mentioning stopped", rec.Code, rec.Body.String())
	}
}

func TestHandleUpdateFollowedToolboxMissingRequirementIsConflict(t *testing.T) {
	s := newTestServer(t)
	settings := instances.NewAgentSettingsStore(s.k8s, testNS)
	s.provisioner.SetAgentSettings(settings)
	if _, _, err := settings.SetHarnessToolImages(context.Background(), []instances.HarnessToolImage{{
		ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"},
	}}, nil); err != nil {
		t.Fatal(err)
	}
	spec := instances.StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: instances.AgentOpenCode,
		Owner: "local:alice", Mode: "persistent", ToolsImageRepository: "repo/tools", ToolsImageTag: "v1",
		FollowedToolboxImageID: "stable-id", FollowedToolboxImageName: "Developer",
		Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`)},
	}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateStatus(context.Background(), spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = "req1"
	}); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/update", nil).WithContext(ctx)
	req.SetPathValue("id", spec.ID)
	rec := httptest.NewRecorder()
	s.handleUpdateInstance(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "followed toolbox image cannot be applied") {
		t.Fatalf("update response = %d %s; want 409 with followed-image refusal", rec.Code, rec.Body.String())
	}
}

func TestHandleResetBuildCacheConfirmation(t *testing.T) {
	s := newTestServer(t)
	spec := instances.StoredSpec{Name: "dev", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq", AgentType: instances.AgentOpenCode, Owner: "local:alice", BuildkitEnabled: true}
	if err := s.store.Reserve(context.Background(), spec, "req1"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.UpdateStatus(context.Background(), spec.ID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Provisioning = false
		st.ObservedRequest = "req1"
	}); err != nil {
		t.Fatal(err)
	}
	ctx := actor.With(context.Background(), "local:alice")
	ctx = withIdentity(ctx, Identity{Subject: "local:alice"}, "")
	request := func(query, subject string) *httptest.ResponseRecorder {
		requestContext := ctx
		if subject != "" {
			requestContext = actor.With(context.Background(), subject)
			requestContext = withIdentity(requestContext, Identity{Subject: subject}, "")
		}
		req := httptest.NewRequest("POST", "/api/instances/"+spec.ID+"/buildkit/reset-cache"+query, nil).WithContext(requestContext)
		req.SetPathValue("id", spec.ID)
		rec := httptest.NewRecorder()
		s.handleResetBuildCache(rec, req)
		return rec
	}
	if rec := request("", "local:alice"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Running builds fail") || !strings.Contains(rec.Body.String(), "Retain") {
		t.Fatalf("confirmation response = %d %s", rec.Code, rec.Body.String())
	}
	if rec := request("?confirm=true", "local:bob"); rec.Code != http.StatusNotFound {
		t.Fatalf("non-owner reset status = %d, want 404", rec.Code)
	}
	if rec := request("?confirm=true", "local:alice"); rec.Code != http.StatusAccepted {
		t.Fatalf("confirmed reset status = %d body=%s, want 202", rec.Code, rec.Body.String())
	}
}

func TestCreateTaskRestoreConfigAuthz(t *testing.T) {
	s := newTestServer(t)
	s.mux.HandleFunc("POST /api/instances", s.handleCreate)

	// Set up a saved config store and save a config owned by bob.
	cfgDir := t.TempDir()
	savedConfigs := instances.NewSavedConfigStore(cfgDir)
	bobCfg, err := savedConfigs.Save(context.Background(), "bob-config", instances.AgentClaude, "bob-inst", "local:bob", strings.NewReader("tarball-data"))
	if err != nil {
		t.Fatalf("save bob config: %v", err)
	}
	s.provisioner.SetSavedConfigStore(savedConfigs)

	// Wire up agent settings so Create doesn't fail on missing defaults.
	s.provisioner.SetAgentSettings(instances.NewAgentSettingsStore(s.k8s, testNS))
	// Need to set defaults before they're read.
	settings := instances.NewAgentSettingsStore(s.k8s, testNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	s.provisioner.SetAgentSettings(settings)

	createTask := func(subject, role string, restoreID string) *httptest.ResponseRecorder {
		t.Helper()
		ctx := actor.With(context.Background(), subject)
		if role == "admin" {
			ctx = actor.WithRole(ctx, "admin")
		}
		ctx = withIdentity(ctx, Identity{Subject: subject}, role)
		body := map[string]any{
			"name":                "test-task",
			"agentType":           "claude",
			"mode":                "task",
			"taskInstructions":    "do something",
			"restoreConfigFromId": restoreID,
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/api/instances", strings.NewReader(string(raw))).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	// Non-admin (alice) with own config → should fail (alice has no config).
	rec := createTask("local:alice", "", bobCfg.ID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-admin foreign config: status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "does not exist") {
		t.Fatalf("expected 404-style error, got: %s", body)
	}

	// Admin with bob's config → should proceed past authz (will fail later on nil helm, but not on authz).
	rec = createTask("local:admin", "admin", bobCfg.ID)
	// The request passes authz; it will fail later because helm is nil.
	// We just verify it's NOT a 400 "does not exist" error.
	if rec.Code == http.StatusBadRequest && strings.Contains(rec.Body.String(), "does not exist") {
		t.Fatalf("admin should not get 'does not exist' error: %s", rec.Body.String())
	}
}

func TestCreateTaskRestoreConfigAuditLog(t *testing.T) {
	s := newTestServer(t)
	s.mux.HandleFunc("POST /api/instances", s.handleCreate)

	// Set up saved config store.
	cfgDir := t.TempDir()
	savedConfigs := instances.NewSavedConfigStore(cfgDir)
	bobCfg, err := savedConfigs.Save(context.Background(), "bob-config", instances.AgentClaude, "bob-inst", "local:bob", strings.NewReader("tarball-data"))
	if err != nil {
		t.Fatalf("save bob config: %v", err)
	}
	s.provisioner.SetSavedConfigStore(savedConfigs)

	settings := instances.NewAgentSettingsStore(s.k8s, testNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	s.provisioner.SetAgentSettings(settings)

	// Capture log output.
	logFile, err := os.CreateTemp("", "audit-log-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(logFile.Name())
	log.SetOutput(logFile)
	defer log.SetOutput(os.Stderr)

	// Admin creates task with bob's config.
	ctx := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	ctx = withIdentity(ctx, Identity{Subject: "local:admin"}, "admin")
	body := map[string]any{
		"name":                "test-task-audit",
		"agentType":           "claude",
		"mode":                "task",
		"taskInstructions":    "do something",
		"restoreConfigFromId": bobCfg.ID,
	}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/api/instances", strings.NewReader(string(raw))).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	// The request will fail on nil helm, but the audit log should have been written.
	logFile.Close()
	data, err := os.ReadFile(logFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	logContent := string(data)
	if !strings.Contains(logContent, "saved-config") || !strings.Contains(logContent, "local:admin") || !strings.Contains(logContent, "local:bob") {
		t.Fatalf("audit log missing expected fields: %s", logContent)
	}
}
