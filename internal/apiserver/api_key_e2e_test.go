package apiserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/credentials"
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
	server := New(provisioner, credentialManager, settings, customSkills, "/dev/null", []byte("test-key-must-be-32-bytes-long!!"))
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
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances/test/terminal/", "", readOnlyHeaders, http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/auth/keys", `{"name":"nested","scope":"full"}`, withAPIKeyE2EJSON(fullHeaders), http.StatusForbidden)

	server = buildLocal(nil, "alice")
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/settings/api-key-expiry", "", fullHeaders, http.StatusForbidden)
	server = buildLocal([]string{"bob"}, "bob")
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances", "", fullHeaders, http.StatusUnauthorized)

	apiKeyE2EAssertSecretAbsent(t, output.String(), fullKey, readOnlyKey)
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
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/settings/api-key-expiry", "", fullHeaders, http.StatusForbidden)
	readOnlyHeaders := apiKeyE2EBearer(readOnlyKey.Key)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/instances", `{}`, withAPIKeyE2EJSON(readOnlyHeaders), http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodGet, "/api/instances/test/terminal/", "", readOnlyHeaders, http.StatusForbidden)
	apiKeyE2EAssertStatus(t, server, http.MethodPost, "/api/auth/keys", `{"name":"nested","scope":"full"}`, withAPIKeyE2EJSON(fullHeaders), http.StatusForbidden)

	apiKeyE2EAssertSecretAbsent(t, output.String(), fullKey, readOnlyKey)
}
