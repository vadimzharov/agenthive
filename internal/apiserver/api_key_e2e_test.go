package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

const apiKeyE2ENamespace = "agenthive-e2e"

func newAPIKeyE2EServer(t *testing.T, k8s *fake.Clientset, dyn *dynamicfake.FakeDynamicClient, keyStore *apikeys.Store, audit *AuditLogger) *Server {
	t.Helper()
	settings := instances.NewAgentSettingsStore(k8s, apiKeyE2ENamespace)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	credentialManager := credentials.NewManager(k8s, apiKeyE2ENamespace)
	customSkills := instances.NewCustomSkillManager(k8s, apiKeyE2ENamespace)
	provisioner := instances.NewProvisioner(k8s, dyn, nil, nil, store, credentialManager, settings, nil, instances.DefaultConfig(), customSkills)
	server, err := New(provisioner, credentialManager, settings, imagebuilds.NewStore(k8s, testNS), customSkills, "/dev/null", []byte("test-key-must-be-32-bytes-long!!"))
	if err != nil {
		t.Fatal(err)
	}
	server.auditLogger = audit
	return server
}

func newAPIKeyE2EClients(t *testing.T) (*fake.Clientset, *dynamicfake.FakeDynamicClient, *apikeys.Store) {
	t.Helper()
	k8s := fake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}: "AgentInstanceList",
	})
	return k8s, dyn, apikeys.NewStore(k8s, apiKeyE2ENamespace)
}

func apiKeyE2EUsers(t *testing.T, username string) *corev1.Secret {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte(username + ":" + string(hash))}}
}

func apiKeyE2ERequest(t *testing.T, server *Server, method, path, body string, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for name, values := range headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	rec := httptest.NewRecorder()
	server.Handler().ServeHTTP(rec, req)
	return rec
}

func apiKeyE2ECreateKey(t *testing.T, server *Server, headers http.Header, name string, scope apikeys.Scope) *apikeys.Key {
	t.Helper()
	body, err := json.Marshal(apikeys.CreateRequest{Name: name, Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	headers = headers.Clone()
	headers.Set("Content-Type", "application/json")
	rec := apiKeyE2ERequest(t, server, http.MethodPost, "/api/auth/keys", string(body), headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create %s key: status = %d, body = %s", scope, rec.Code, rec.Body.String())
	}
	var key apikeys.Key
	if err := json.Unmarshal(rec.Body.Bytes(), &key); err != nil {
		t.Fatalf("decode created key: %v", err)
	}
	if key.Key == "" {
		t.Fatal("create response omitted the bearer key")
	}
	return &key
}

func apiKeyE2EBearer(key string) http.Header {
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+key)
	return headers
}

func apiKeyE2EAssertStatus(t *testing.T, server *Server, method, path, body string, headers http.Header, want int) {
	t.Helper()
	rec := apiKeyE2ERequest(t, server, method, path, body, headers)
	if rec.Code != want {
		t.Fatalf("%s %s: status = %d, want %d; body = %s", method, path, rec.Code, want, rec.Body.String())
	}
}

func apiKeyE2EAssertSecretAbsent(t *testing.T, logs string, keys ...*apikeys.Key) {
	t.Helper()
	for _, key := range keys {
		if strings.Contains(logs, key.Key) {
			t.Errorf("generated key %q appears in captured logs or audit", key.Name)
		}
		digest := apikeys.HashSecret(key.Key)
		if digest != nil && strings.Contains(strings.ToLower(logs), fmt.Sprintf("%x", digest)) {
			t.Errorf("generated key digest for %q appears in captured logs or audit", key.Name)
		}
	}
}

func TestAPIKeyEndToEndLocalServer(t *testing.T) {
	var output bytes.Buffer
	previousLog := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previousLog) })
	audit := NewAuditLogger(&output)
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)

	buildLocal := func(admins []string, username string) *Server {
		server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, audit)
		localAuth := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", admins, []byte("test-session-key-must-be-32-bytes!!"), audit)
		localAuth.parseAndStore(apiKeyE2EUsers(t, username))
		server.SetLocalAuth(localAuth)
		server.SetAPIKeyAuth(keyStore, nil)
		return server
	}

	server := buildLocal([]string{"alice"}, "alice")
	loginBody := strings.NewReader(`{"username":"alice","password":"test-password"}`)
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", loginBody)
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login: status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	cookie := loginRec.Result().Cookies()
	if len(cookie) == 0 {
		t.Fatal("login response did not set a session cookie")
	}
	sessionHeaders := make(http.Header)
	sessionHeaders.Set("Cookie", cookie[0].Name+"="+cookie[0].Value)

	fullKey := apiKeyE2ECreateKey(t, server, sessionHeaders, "local-full", apikeys.ScopeFull)
	readOnlyKey := apiKeyE2ECreateKey(t, server, sessionHeaders, "local-read-only", apikeys.ScopeReadOnly)
	fullHeaders := apiKeyE2EBearer(fullKey.Key)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances", "", fullHeaders, http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/settings/api-key-expiry", "", fullHeaders, http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/owners", "", fullHeaders, http.StatusOK)

	readOnlyHeaders := apiKeyE2EBearer(readOnlyKey.Key)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/instances", `{}`, withAPIKeyE2EJSON(readOnlyHeaders), http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/instances/test/update", `{}`, withAPIKeyE2EJSON(readOnlyHeaders), http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/instances/update-all", `{}`, withAPIKeyE2EJSON(readOnlyHeaders), http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/instances/move-toolbox-image", `{"ids":["test"],"image":"Developer"}`, withAPIKeyE2EJSON(readOnlyHeaders), http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances/test/terminal/", "", readOnlyHeaders, http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/auth/keys", `{"name":"nested","scope":"full"}`, withAPIKeyE2EJSON(fullHeaders), http.StatusForbidden)

	server = buildLocal(nil, "alice")
	if err := server.agentSettings.SetAPIKeyExpirySettings(context.Background(), 7, 14); err != nil {
		t.Fatalf("configure API key expiry: %v", err)
	}
	settingsRec := apiKeyE2ERequest(t, server, http.MethodGet, "/api/settings/api-key-expiry", "", fullHeaders)
	if settingsRec.Code != http.StatusOK {
		t.Fatalf("non-admin GET expiry settings: status = %d, body = %s", settingsRec.Code, settingsRec.Body.String())
	}
	var expirySettings map[string]int
	if err := json.Unmarshal(settingsRec.Body.Bytes(), &expirySettings); err != nil {
		t.Fatalf("decode expiry settings: %v", err)
	}
	if expirySettings["defaultExpiryDays"] != 7 || expirySettings["maxExpiryDays"] != 14 {
		t.Errorf("non-admin expiry settings = %#v, want default 7 and maximum 14", expirySettings)
	}
	apiKeyE2EAssertStatus(t, server, http.MethodPut, "/api/settings/api-key-expiry", `{"defaultExpiryDays":8,"maxExpiryDays":15}`, withAPIKeyE2EJSON(fullHeaders), http.StatusForbidden)
	server = buildLocal([]string{"bob"}, "bob")
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances", "", fullHeaders, http.StatusUnauthorized)

	apiKeyE2EAssertSecretAbsent(t, output.String(), fullKey, readOnlyKey)
}

type mapInstanceKeyResolver map[string]InstanceKeyResolution

func (m mapInstanceKeyResolver) ResolveInstanceKey(_ context.Context, id string) (InstanceKeyResolution, error) {
	resolution, ok := m[id]
	if !ok {
		return InstanceKeyResolution{}, fmt.Errorf("unknown instance %s", id)
	}
	if resolution.Enabled && !resolution.HasAccess && !resolution.HasChat {
		resolution.HasAccess = true
	}
	return resolution, nil
}

func TestInstanceKeyCannotReadOwnerOnlyResources(t *testing.T) {
	k8s, dyn, store := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, store, NewAuditLogger(&bytes.Buffer{}))
	savedConfigs := instances.NewSavedConfigStore(t.TempDir())
	server.provisioner.SetSavedConfigStore(savedConfigs)
	if _, err := savedConfigs.Save(context.Background(), "other-user-config", instances.AgentOpenCode, "", "local:other", strings.NewReader("test archive")); err != nil {
		t.Fatal(err)
	}
	localAuth := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	localAuth.parseAndStore(apiKeyE2EUsers(t, "admin"))
	server.SetLocalAuth(localAuth)
	server.SetAPIKeyAuth(store, []string{"admin"})
	resolver := mapInstanceKeyResolver{"bcdfghjklmnp": {Owner: "local:admin", Enabled: true, Exists: true}}
	server.instanceKeyResolver = resolver
	chain := server.authenticator.(*AuthenticatorChain)
	chain.authenticators[0].(*APIKeyAuthenticator).SetInstanceResolver(resolver)
	if _, err := store.IssueInstanceKey(context.Background(), "bcdfghjklmnp", "hive-bcdfghjklmnp", "test"); err != nil {
		t.Fatal(err)
	}
	secret, err := k8s.CoreV1().Secrets("hive-bcdfghjklmnp").Get(context.Background(), "agenthive-access", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	headers := withAPIKeyE2EJSON(apiKeyE2EBearer(string(secret.Data["api-key"])))
	for _, tc := range []struct{ method, path string }{
		{http.MethodDelete, "/api/saved-configs/example"},
		{http.MethodPost, "/api/saved-configs/example/edit-session"},
		{http.MethodDelete, "/api/saved-configs/example/edit-session"},
		{http.MethodGet, "/api/saved-configs/example/edit-session/shell"},
		{http.MethodPost, "/api/saved-configs/example/edit-session/save"},
		{http.MethodGet, "/api/custom-skills/example"},
		{http.MethodPost, "/api/instances/bcdfghjklmnp/agenthive-access/rotate"},
		{http.MethodGet, "/api/chat/channels"},
		{http.MethodPost, "/api/chat/channels/telegram/link"},
		{http.MethodDelete, "/api/chat/channels/telegram"},
		{http.MethodGet, "/api/settings/chat/telegram"},
		{http.MethodPut, "/api/settings/chat/telegram"},
		{http.MethodDelete, "/api/settings/chat/telegram"},
	} {
		apiKeyE2EAssertStatus(t, server, tc.method, tc.path, `{}`, headers, http.StatusForbidden)
	}
	for _, path := range []string{"/api/saved-configs", "/api/credentials", "/api/repositories", "/api/custom-skills"} {
		apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", headers, http.StatusOK)
	}
	keyList := apiKeyE2ERequest(t, server, http.MethodGet, "/api/saved-configs", "", headers)
	if strings.Contains(keyList.Body.String(), "other-user-config") {
		t.Fatal("admin-owned instance key exposed another user's saved config")
	}
	login := apiKeyE2ERequest(t, server, http.MethodPost, "/api/auth/login", `{"username":"admin","password":"test-password"}`, withAPIKeyE2EJSON(make(http.Header)))
	if login.Code != http.StatusOK || len(login.Result().Cookies()) == 0 {
		t.Fatalf("admin login: status=%d body=%s", login.Code, login.Body.String())
	}
	sessionHeaders := make(http.Header)
	sessionHeaders.Set("Cookie", login.Result().Cookies()[0].Name+"="+login.Result().Cookies()[0].Value)
	adminList := apiKeyE2ERequest(t, server, http.MethodGet, "/api/saved-configs", "", sessionHeaders)
	if !strings.Contains(adminList.Body.String(), "other-user-config") {
		t.Fatal("admin session did not see the other user's saved config")
	}
}

func TestInstanceAccessKeyMetadataOwnerOnlyAndSecretFree(t *testing.T) {
	k8s, dyn, store := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, store, NewAuditLogger(&bytes.Buffer{}))
	local := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"alice"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	local.parseAndStore(apiKeyE2EUsers(t, "alice"))
	server.SetLocalAuth(local)
	server.SetAPIKeyAuth(store, nil)
	const id = "bcdfghjklmnp"
	resolver := mapInstanceKeyResolver{id: {Owner: "local:alice", Enabled: true, Exists: true}}
	server.instanceKeyResolver = resolver
	server.authenticator.(*AuthenticatorChain).authenticators[0].(*APIKeyAuthenticator).SetInstanceResolver(resolver)
	instanceStore := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	if err := instanceStore.Reserve(context.Background(), instances.StoredSpec{ID: id, Name: "parent", Namespace: "hive-" + id, Owner: "local:alice", Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":3}`)}}, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.IssueInstanceKey(context.Background(), id, "hive-"+id, "test"); err != nil {
		t.Fatal(err)
	}
	login := apiKeyE2ERequest(t, server, http.MethodPost, "/api/auth/login", `{"username":"alice","password":"test-password"}`, withAPIKeyE2EJSON(make(http.Header)))
	if login.Code != http.StatusOK {
		t.Fatalf("login status %d: %s", login.Code, login.Body.String())
	}
	headers := make(http.Header)
	headers.Set("Cookie", login.Result().Cookies()[0].Name+"="+login.Result().Cookies()[0].Value)
	rec := apiKeyE2ERequest(t, server, http.MethodGet, "/api/instances/"+id+"/agenthive-access/key", "", headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata status %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 3 || body["id"] == nil || body["createdAt"] == nil || body["lastUsed"] != nil {
		t.Fatalf("unexpected metadata fields: %#v", body)
	}
	for _, forbidden := range []string{"key", "digest", "secret", "owner"} {
		if _, ok := body[forbidden]; ok {
			t.Fatalf("metadata exposed %s", forbidden)
		}
	}
	foreign := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", nil, []byte("test-session-key-must-be-32-bytes!!"), nil)
	foreign.parseAndStore(apiKeyE2EUsers(t, "bob"))
	server.SetLocalAuth(foreign)
	foreignLogin := apiKeyE2ERequest(t, server, http.MethodPost, "/api/auth/login", `{"username":"bob","password":"test-password"}`, withAPIKeyE2EJSON(make(http.Header)))
	foreignHeaders := make(http.Header)
	foreignHeaders.Set("Cookie", foreignLogin.Result().Cookies()[0].Name+"="+foreignLogin.Result().Cookies()[0].Value)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances/"+id+"/agenthive-access/key", "", foreignHeaders, http.StatusNotFound)
}

func TestDisabledInstanceKeyFailsAuthentication(t *testing.T) {
	k8s, dyn, store := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, store, NewAuditLogger(&bytes.Buffer{}))
	localAuth := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	localAuth.parseAndStore(apiKeyE2EUsers(t, "admin"))
	server.SetLocalAuth(localAuth)
	server.SetAPIKeyAuth(store, []string{"admin"})
	const id = "bcdfghjklmnp"
	resolver := mapInstanceKeyResolver{id: {Owner: "local:admin", Enabled: true, Exists: true}}
	server.instanceKeyResolver = resolver
	server.authenticator.(*AuthenticatorChain).authenticators[0].(*APIKeyAuthenticator).SetInstanceResolver(resolver)
	if _, err := store.IssueInstanceKey(context.Background(), id, "hive-"+id, "test"); err != nil {
		t.Fatal(err)
	}
	secret, err := k8s.CoreV1().Secrets("hive-"+id).Get(context.Background(), "agenthive-access", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	headers := withAPIKeyE2EJSON(apiKeyE2EBearer(string(secret.Data["api-key"])))
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/auth/me", "", headers, http.StatusOK)
	resolver[id] = InstanceKeyResolution{Owner: "local:admin", Exists: true, Enabled: false}
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/auth/me", "", headers, http.StatusUnauthorized)
}

func TestInstanceKeyListContainsOnlyItsChildren(t *testing.T) {
	k8s, dyn, store := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, store, NewAuditLogger(&bytes.Buffer{}))
	localAuth := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	localAuth.parseAndStore(apiKeyE2EUsers(t, "admin"))
	server.SetLocalAuth(localAuth)
	server.SetAPIKeyAuth(store, []string{"admin"})
	parent, child, sibling, foreignChild := "bcdfghjklmnp", "bcdfghjklmnr", "bcdfghjklmns", "bcdfghjklmnw"
	resolver := mapInstanceKeyResolver{
		parent:       {Owner: "local:admin", Enabled: true, Exists: true},
		child:        {Owner: "local:admin", Enabled: true, Exists: true, ParentID: parent},
		sibling:      {Owner: "local:admin", Enabled: true, Exists: true},
		foreignChild: {Owner: "local:other", Enabled: true, Exists: true, ParentID: parent},
	}
	server.instanceKeyResolver = resolver
	server.authenticator.(*AuthenticatorChain).authenticators[0].(*APIKeyAuthenticator).SetInstanceResolver(resolver)
	instanceStore := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	for _, spec := range []instances.StoredSpec{
		{ID: parent, Name: "parent", Namespace: "hive-" + parent, Owner: "local:admin"},
		{ID: child, Name: "child", Namespace: "hive-" + child, Owner: "local:admin", ParentID: parent},
		{ID: sibling, Name: "sibling", Namespace: "hive-" + sibling, Owner: "local:admin"},
		{ID: foreignChild, Name: "foreign-child", Namespace: "hive-" + foreignChild, Owner: "local:other", ParentID: parent},
	} {
		if err := instanceStore.Reserve(context.Background(), spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.IssueInstanceKey(context.Background(), parent, "hive-"+parent, "test"); err != nil {
		t.Fatal(err)
	}
	secret, err := k8s.CoreV1().Secrets("hive-"+parent).Get(context.Background(), "agenthive-access", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rec := apiKeyE2ERequest(t, server, http.MethodGet, "/api/instances", "", apiKeyE2EBearer(string(secret.Data["api-key"])))
	if rec.Code != http.StatusOK {
		t.Fatalf("list instances: status=%d body=%s", rec.Code, rec.Body.String())
	}
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/metrics/status", "", apiKeyE2EBearer(string(secret.Data["api-key"])), http.StatusOK)
	var got []instances.Instance
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Spec.ID != child {
		t.Fatalf("instance key list IDs = %v, want only child %s", func() []string {
			ids := make([]string, 0, len(got))
			for _, inst := range got {
				ids = append(ids, inst.Spec.ID)
			}
			return ids
		}(), child)
	}
	filtered := apiKeyE2ERequest(t, server, http.MethodGet, "/api/instances?parent="+parent, "", apiKeyE2EBearer(string(secret.Data["api-key"])))
	if filtered.Code != http.StatusOK {
		t.Fatalf("parent-filtered list: status=%d body=%s", filtered.Code, filtered.Body.String())
	}
	var parentChildren []instances.Instance
	if err := json.Unmarshal(filtered.Body.Bytes(), &parentChildren); err != nil {
		t.Fatal(err)
	}
	if len(parentChildren) != 1 || parentChildren[0].Spec.ID != child {
		t.Fatalf("?parent= returned %v, want only child %s", parentChildren, child)
	}
	for _, path := range []string{"/api/instances/" + child, "/api/instances/" + child + "/metrics?range=1h", "/api/instances/" + parent, "/api/instances/" + parent + "/metrics?range=1h"} {
		apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", apiKeyE2EBearer(string(secret.Data["api-key"])), http.StatusOK)
	}
	var first404 string
	for _, path := range []string{"/api/instances/" + sibling, "/api/instances/" + foreignChild, "/api/instances/" + foreignChild + "/metrics?range=1h", "/api/instances/bcdfghjklmnb"} {
		rec := apiKeyE2ERequest(t, server, http.MethodGet, path, "", apiKeyE2EBearer(string(secret.Data["api-key"])))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status=%d, want 404; body=%s", path, rec.Code, rec.Body.String())
		}
		if first404 == "" {
			first404 = rec.Body.String()
		} else if rec.Body.String() != first404 {
			t.Errorf("404 body for %s differs from other hidden instances", path)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/instances/" + parent + "/tasks"},
		{http.MethodDelete, "/api/instances/" + parent},
		{http.MethodPost, "/api/instances/" + parent + "/rerun"},
	} {
		apiKeyE2EAssertStatus(t, server, tc.method, tc.path, `{}`, withAPIKeyE2EJSON(apiKeyE2EBearer(string(secret.Data["api-key"]))), http.StatusNotFound)
	}
}

func withAPIKeyE2EJSON(headers http.Header) http.Header {
	out := headers.Clone()
	out.Set("Content-Type", "application/json")
	return out
}

func TestAPIKeyEndToEndProxyServer(t *testing.T) {
	var output bytes.Buffer
	previousLog := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previousLog) })
	audit := NewAuditLogger(&output)
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)
	proxyHeaders := make(http.Header)
	proxyHeaders.Set("X-Proxy-Auth", "e2e-shared-secret")
	proxyHeaders.Set("X-Proxy-User", "alice")
	proxyHeaders.Set("X-Proxy-Email", "alice@example.invalid")

	buildProxy := func(adminUsers []string) *Server {
		server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, audit)
		proxyAuth := NewSharedSecretAuthenticator([]byte("e2e-shared-secret"), "X-Proxy-Auth", "X-Proxy-User", "X-Proxy-Email", "X-Proxy-Groups", nil, adminUsers)
		server.SetProxyAuth(proxyAuth)
		server.SetAPIKeyAuth(keyStore, adminUsers)
		return server
	}

	server := buildProxy([]string{"alice@example.invalid"})
	fullKey := apiKeyE2ECreateKey(t, server, proxyHeaders, "proxy-full", apikeys.ScopeFull)
	readOnlyKey := apiKeyE2ECreateKey(t, server, proxyHeaders, "proxy-read-only", apikeys.ScopeReadOnly)
	fullHeaders := apiKeyE2EBearer(fullKey.Key)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances", "", fullHeaders, http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/settings/api-key-expiry", "", fullHeaders, http.StatusOK)

	server = buildProxy(nil)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/settings/api-key-expiry", "", fullHeaders, http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodPut, "/api/settings/api-key-expiry", `{"defaultExpiryDays":8,"maxExpiryDays":15}`, withAPIKeyE2EJSON(fullHeaders), http.StatusForbidden)
	readOnlyHeaders := apiKeyE2EBearer(readOnlyKey.Key)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/settings/api-key-expiry", "", readOnlyHeaders, http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/instances", `{}`, withAPIKeyE2EJSON(readOnlyHeaders), http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances/test/terminal/", "", readOnlyHeaders, http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/auth/keys", `{"name":"nested","scope":"full"}`, withAPIKeyE2EJSON(fullHeaders), http.StatusForbidden)

	apiKeyE2EAssertSecretAbsent(t, output.String(), fullKey, readOnlyKey)
}

// createCrossModeTestKey is a convenience helper that creates a key directly through
// the store (bypassing the HTTP handler) for cross-mode tests.
func createCrossModeTestKey(t *testing.T, store *apikeys.Store, ownerSubject, email, name string, scope apikeys.Scope, expiryDays int) *apikeys.Key {
	t.Helper()
	ctx := context.Background()
	expiresAt := time.Now().UTC().Add(time.Duration(expiryDays) * 24 * time.Hour)
	key, err := store.Create(ctx, ownerSubject, email, name, scope, expiresAt, "test")
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	return key
}

// TestCrossModeLocalKeyFailsInProxy creates a key in local mode then verifies
// it returns 401 in proxy mode.
func TestCrossModeLocalKeyFailsInProxy(t *testing.T) {
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)

	localKey := createCrossModeTestKey(t, keyStore, "local:alice", "alice@example.com", "Alice", apikeys.ScopeFull, 30)

	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, NewAuditLogger(&bytes.Buffer{}))
	proxyAuth := NewSharedSecretAuthenticator([]byte("secret"), "X-Auth", "X-User", "X-Email", "X-Groups", nil, nil)
	server.SetProxyAuth(proxyAuth)
	server.SetAPIKeyAuth(keyStore, nil)

	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances", "", apiKeyE2EBearer(localKey.Key), http.StatusUnauthorized)
}

func TestLocalSessionAndAPIKeyInactiveWhenOIDCOnly(t *testing.T) {
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)
	localKey := createCrossModeTestKey(t, keyStore, "local:alice", "alice@example.com", "Alice", apikeys.ScopeFull, 30)
	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, NewAuditLogger(&bytes.Buffer{}))
	key := []byte("test-session-key-must-be-32-bytes!!")
	oidc := &OIDCAuthenticator{config: OIDCConfig{IssuerURL: "https://issuer.example", ClientID: "hive"}, sessionKey: key}
	server.SetOIDCAuth(oidc)
	server.SetAPIKeyAuth(keyStore, nil)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/auth/me", "", apiKeyE2EBearer(localKey.Key), http.StatusUnauthorized)
	localCookie := mintSession("alice", "", key)
	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "agenthive-session", Value: localCookie})
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("local session in OIDC-only mode status=%d, want 401", response.Code)
	}
	adminCookie, err := mintOIDCSession(Identity{Subject: "jwt:https://issuer.example#admin", Role: "admin"}, time.Hour, key)
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/auth/keys", nil)
	request.AddCookie(&http.Cookie{Name: "agenthive-session", Value: adminCookie})
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	var keys []*apikeys.Key
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &keys) != nil || len(keys) != 1 || keys[0].Status != "inactive" {
		t.Fatalf("local key list status=%d keys=%#v body=%s, want inactive", response.Code, keys, response.Body.String())
	}
}

func TestCombinedAuthAcceptsBothAPIKeyOwnerPrefixes(t *testing.T) {
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, NewAuditLogger(&bytes.Buffer{}))
	local := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", nil, []byte("test-session-key-must-be-32-bytes!!"), nil)
	local.parseAndStore(apiKeyE2EUsers(t, "alice"))
	oidc := &OIDCAuthenticator{config: OIDCConfig{IssuerURL: "https://issuer.example", ClientID: "hive"}, sessionKey: []byte("test-session-key-must-be-32-bytes!!")}
	server.SetLocalAuth(local)
	server.SetOIDCAuth(oidc)
	localKey := createCrossModeTestKey(t, keyStore, "local:alice", "", "local", apikeys.ScopeFull, 30)
	oidcKey := createCrossModeTestKey(t, keyStore, "jwt:https://issuer.example#alice", "", "oidc", apikeys.ScopeFull, 30)
	server.SetAPIKeyAuth(keyStore, nil)
	for _, key := range []*apikeys.Key{localKey, oidcKey} {
		apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/auth/me", "", apiKeyE2EBearer(key.Key), http.StatusOK)
	}
}

// TestCrossModeHeaderKeyFailsInLocal creates a header: key in proxy mode then
// verifies it returns 401 in local mode.
func TestCrossModeHeaderKeyFailsInLocal(t *testing.T) {
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)

	headerKey := createCrossModeTestKey(t, keyStore, "header:bob", "bob@example.com", "Bob", apikeys.ScopeFull, 30)

	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, NewAuditLogger(&bytes.Buffer{}))
	localAuth := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"bob"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	localAuth.parseAndStore(apiKeyE2EUsers(t, "bob"))
	server.SetLocalAuth(localAuth)
	server.SetAPIKeyAuth(keyStore, []string{"bob"})

	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances", "", apiKeyE2EBearer(headerKey.Key), http.StatusUnauthorized)
}

// TestCrossModeJWTKeyFailsInDifferentIssuer creates a jwt: key with one issuer
// then verifies it returns 401 when the issuer changes.
func TestCrossModeJWTKeyFailsInDifferentIssuer(t *testing.T) {
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)

	keyA := createCrossModeTestKey(t, keyStore, "jwt:https://idp-a.example.com#alice", "alice@example.com", "Alice", apikeys.ScopeFull, 30)

	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, NewAuditLogger(&bytes.Buffer{}))
	jwtAuth := &JWTAuthenticator{issuer: "https://idp-b.example.com"}
	server.SetProxyAuth(jwtAuth)
	server.SetAPIKeyAuth(keyStore, nil)

	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances", "", apiKeyE2EBearer(keyA.Key), http.StatusUnauthorized)
}

// TestInactiveKeysShownInList verifies that keys from a different auth mode
// are listed with status "inactive".
func TestInactiveKeysShownInList(t *testing.T) {
	var output bytes.Buffer
	audit := NewAuditLogger(&output)
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)

	createCrossModeTestKey(t, keyStore, "local:alice", "alice@example.com", "Alice", apikeys.ScopeFull, 30)

	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, audit)
	proxyAuth := NewSharedSecretAuthenticator([]byte("secret"), "X-Auth", "X-User", "X-Email", "X-Groups", nil, []string{"admin"})
	server.SetProxyAuth(proxyAuth)
	server.SetAPIKeyAuth(keyStore, []string{"admin"})

	proxyHeaders := make(http.Header)
	proxyHeaders.Set("X-Auth", "secret")
	proxyHeaders.Set("X-User", "admin")
	proxyHeaders.Set("X-Email", "admin@example.com")

	rec := apiKeyE2ERequest(t, server, http.MethodGet, "/api/auth/keys", "", proxyHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/keys: status = %d", rec.Code)
	}
	var keys []*apikeys.Key
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil {
		t.Fatalf("decode keys: %v", err)
	}
	if len(keys) != 1 {
		t.Fatalf("expected 1 key, got %d", len(keys))
	}
	if keys[0].Status != "inactive" {
		t.Errorf("expected status inactive, got %s", keys[0].Status)
	}
}

// TestSingleAuditForCreateRevoke verifies that a successful key create and
// revoke each produce exactly one audit record (not two).
func TestSingleAuditForCreateRevoke(t *testing.T) {
	var output bytes.Buffer
	audit := NewAuditLogger(&output)
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)

	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, audit)
	localAuth := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"alice"}, []byte("test-session-key-must-be-32-bytes!!"), audit)
	localAuth.parseAndStore(apiKeyE2EUsers(t, "alice"))
	server.SetLocalAuth(localAuth)
	server.SetAPIKeyAuth(keyStore, nil)

	// Login.
	loginBody := strings.NewReader(`{"username":"alice","password":"test-password"}`)
	loginReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", loginBody)
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	server.Handler().ServeHTTP(loginRec, loginReq)
	cookie := loginRec.Result().Cookies()
	sessionHeaders := make(http.Header)
	sessionHeaders.Set("Cookie", cookie[0].Name+"="+cookie[0].Value)

	// Create key.
	body, _ := json.Marshal(apikeys.CreateRequest{Name: "audit-test", Scope: apikeys.ScopeFull})
	createRec := apiKeyE2ERequest(t, server, http.MethodPost, "/api/auth/keys", string(body), withAPIKeyE2EJSON(sessionHeaders))
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create: status = %d", createRec.Code)
	}
	var createdKey apikeys.Key
	json.Unmarshal(createRec.Body.Bytes(), &createdKey)

	// Count audit lines for the create (match on action; "api-key" is the target kind).
	lines := strings.Split(output.String(), "\n")
	createCount := 0
	for _, l := range lines {
		if strings.Contains(l, `"action":"POST /api/auth/keys"`) && strings.Contains(l, `"kind":"api-key"`) {
			createCount++
		}
	}
	if createCount != 1 {
		t.Errorf("create produced %d audit records, want 1", createCount)
	}

	// Assert the create record has the key's ID in target.id.
	createAuditLine := ""
	for _, l := range lines {
		if strings.Contains(l, `"action":"POST /api/auth/keys"`) && strings.Contains(l, `"kind":"api-key"`) {
			createAuditLine = l
			break
		}
	}
	if createAuditLine != "" {
		var audit map[string]interface{}
		if err := json.Unmarshal([]byte(createAuditLine), &audit); err != nil {
			t.Fatalf("parse create audit: %v", err)
		}
		target, ok := audit["target"].(map[string]interface{})
		if !ok || target["id"] != createdKey.ID {
			t.Errorf("create audit target.id = %v, want %q", target, createdKey.ID)
		}
	}

	// Revoke key.
	revokeRec := apiKeyE2ERequest(t, server, http.MethodDelete, "/api/auth/keys/"+createdKey.ID, "", sessionHeaders)
	if revokeRec.Code != http.StatusNoContent {
		t.Fatalf("revoke: status = %d", revokeRec.Code)
	}

	// Count audit lines for the revoke (match on action + target ID).
	lines = strings.Split(output.String(), "\n")
	revokeCount := 0
	for _, l := range lines {
		if strings.Contains(l, `"action":"DELETE /api/auth/keys/{id}"`) && strings.Contains(l, `"id":"`+createdKey.ID+`"`) {
			revokeCount++
		}
	}
	if revokeCount != 1 {
		t.Errorf("revoke produced %d audit records, want 1", revokeCount)
	}
}

func TestTaskHandoffAuthorization(t *testing.T) {
	ctx := context.Background()
	k8s, dyn, keyStore := newAPIKeyE2EClients(t)
	server := newAPIKeyE2EServer(t, k8s, dyn, keyStore, NewAuditLogger(&bytes.Buffer{}))
	local := NewLocalAuthenticator(k8s, apiKeyE2ENamespace, "users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	var users []string
	for _, username := range []string{"alice", "admin", "bob"} {
		hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		users = append(users, username+":"+string(hash))
	}
	local.parseAndStore(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte(strings.Join(users, "\n"))}})
	server.SetLocalAuth(local)
	server.SetAPIKeyAuth(keyStore, []string{"admin"})

	const parentID = "bcdfghjklmnp"
	const childID = "qrstvwz24567"
	const otherID = "6789bcdfghjm"
	const taskID = "0123456789abcdef"
	instanceStore := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	for _, spec := range []instances.StoredSpec{
		{ID: parentID, Name: "parent", Namespace: "hive-" + parentID, Owner: "local:alice"},
		{ID: childID, Name: "child", Namespace: "hive-" + childID, Owner: "local:alice", ParentID: parentID, Mode: "task", TaskRun: 2},
		{ID: otherID, Name: "other", Namespace: "hive-" + otherID, Owner: "local:alice"},
	} {
		if err := instanceStore.Reserve(ctx, spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	for run, outcome := range map[int]instances.TaskHandoffOutcome{1: instances.TaskHandoffPartial, 2: instances.TaskHandoffCompleted} {
		if err := instanceStore.SaveTaskModeHandoff(ctx, childID, run, instances.TaskHandoff{State: instances.TaskHandoffSubmitted, Outcome: outcome, Body: "run"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := instanceStore.UpdateStatus(ctx, childID, func(st *v1alpha1.AgentInstanceStatus) {
		st.Tasks = []v1alpha1.AgentTaskRecord{{ID: taskID, Status: "Succeeded", Handoff: &v1alpha1.AgentTaskHandoffSummary{State: "submitted", Outcome: "completed"}}}
	}); err != nil {
		t.Fatal(err)
	}
	resolver := mapInstanceKeyResolver{
		parentID: {Owner: "local:alice", Enabled: true, Exists: true},
		childID:  {Owner: "local:alice", ParentID: parentID, Enabled: true, Exists: true},
		otherID:  {Owner: "local:alice", Enabled: true, Exists: true},
	}
	server.instanceKeyResolver = resolver
	server.authenticator.(*AuthenticatorChain).authenticators[0].(*APIKeyAuthenticator).SetInstanceResolver(resolver)
	for id := range resolver {
		if _, err := keyStore.IssueInstanceKey(ctx, id, "hive-"+id, "test"); err != nil {
			t.Fatal(err)
		}
	}
	readOnlyKey, err := keyStore.Create(ctx, "local:alice", "", "handoff-read-only", apikeys.ScopeReadOnly, time.Now().Add(time.Hour), "handoff-read-only")
	if err != nil {
		t.Fatal(err)
	}
	instanceKeyHeaders := func(id string) http.Header {
		t.Helper()
		sec, err := k8s.CoreV1().Secrets("hive-"+id).Get(ctx, "agenthive-access", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return apiKeyE2EBearer(string(sec.Data["api-key"]))
	}
	path := "/api/instances/" + childID + "/tasks/" + taskID + "/handoff"
	modeHandoffPath := "/api/instances/" + childID + "/handoff"
	modeHandoffsPath := "/api/instances/" + childID + "/handoffs"
	parentHeaders := instanceKeyHeaders(parentID)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances/"+childID, "", parentHeaders, http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", parentHeaders, http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", instanceKeyHeaders(otherID), http.StatusNotFound)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", apiKeyE2EBearer(readOnlyKey.Key), http.StatusForbidden)

	login := func(username string) http.Header {
		t.Helper()
		rec := apiKeyE2ERequest(t, server, http.MethodPost, "/api/auth/login", `{"username":"`+username+`","password":"test-password"}`, withAPIKeyE2EJSON(make(http.Header)))
		if rec.Code != http.StatusOK || len(rec.Result().Cookies()) == 0 {
			t.Fatalf("login %s: status=%d body=%s", username, rec.Code, rec.Body.String())
		}
		h := make(http.Header)
		h.Set("Cookie", rec.Result().Cookies()[0].Name+"="+rec.Result().Cookies()[0].Value)
		return h
	}
	apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", login("alice"), http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", login("admin"), http.StatusOK)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, path, "", login("bob"), http.StatusNotFound)

	for _, headers := range []http.Header{login("alice"), login("admin"), parentHeaders} {
		apiKeyE2EAssertStatus(t, server, http.MethodGet, modeHandoffPath, "", headers, http.StatusOK)
		apiKeyE2EAssertStatus(t, server, http.MethodGet, modeHandoffsPath, "", headers, http.StatusOK)
	}
	apiKeyE2EAssertStatus(t, server, http.MethodGet, modeHandoffPath+"?run=9", "", login("alice"), http.StatusNotFound)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, modeHandoffPath+"?run=abc", "", login("alice"), http.StatusBadRequest)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, modeHandoffPath, "", instanceKeyHeaders(otherID), http.StatusNotFound)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, modeHandoffPath, "", login("bob"), http.StatusNotFound)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, modeHandoffPath, "", apiKeyE2EBearer(readOnlyKey.Key), http.StatusForbidden)

	listRec := apiKeyE2ERequest(t, server, http.MethodGet, modeHandoffsPath, "", login("alice"))
	var summaries []instances.TaskModeHandoffSummary
	if listRec.Code != http.StatusOK || json.Unmarshal(listRec.Body.Bytes(), &summaries) != nil || len(summaries) != 2 || summaries[0].Run != 2 || summaries[1].Run != 1 {
		t.Fatalf("task-mode handoffs were not ordered newest first: status=%d body=%s", listRec.Code, listRec.Body.String())
	}
}
