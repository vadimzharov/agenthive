package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

func TestUnknownFieldsRejectRequestsWithoutSideEffects(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		body   string
		check  func(*testing.T, *ownershipTestServer)
	}{
		{
			name:   "create instance",
			method: http.MethodPost,
			path:   "/api/instances",
			body:   `{"name":"unknown-create","agentType":"opencode","repositories":[]}`,
			check: func(t *testing.T, s *ownershipTestServer) {
				if _, err := s.store.Get(context.Background(), "unknown-create"); err == nil {
					t.Fatal("instance was created")
				}
			},
		},
		{
			name:   "update instance",
			method: http.MethodPut,
			path:   "/api/instances/bcdfghjklmnp",
			body:   `{"browserEnabled":true,"repositories":[]}`,
			check: func(t *testing.T, s *ownershipTestServer) {
				got, err := s.store.Get(context.Background(), "unknown-update")
				if err != nil {
					t.Fatal(err)
				}
				if got.BrowserEnabled {
					t.Fatal("instance changed despite rejected request")
				}
			},
		},
		{
			name:   "create credential",
			method: http.MethodPost,
			path:   "/api/credentials",
			body:   `{"name":"unknown-credential","kind":"env","envValues":{"A":"1"},"unknownField":"x"}`,
			check: func(t *testing.T, s *ownershipTestServer) {
				creds, err := s.creds.List(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if len(creds) != 0 {
					t.Fatalf("credentials were created: %+v", creds)
				}
			},
		},
		{
			name:   "settings",
			method: http.MethodPut,
			path:   "/api/settings/domain",
			body:   `{"domain":"changed.example","unknownField":"x"}`,
			check: func(t *testing.T, s *ownershipTestServer) {
				domain, err := s.agentSettings.GetDomain(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if domain != "" {
					t.Fatalf("domain changed to %q despite rejected request", domain)
				}
			},
		},
		{
			name:   "create repository",
			method: http.MethodPost,
			path:   "/api/repositories",
			body:   `{"url":"git@example.com:team/repo.git","name":"unknown-repo","defaultRef":"main","unknownField":"x"}`,
			check: func(t *testing.T, s *ownershipTestServer) {
				repos, err := s.agentSettings.ListRepositories(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if len(repos) != 0 {
					t.Fatalf("repositories were created: %+v", repos)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "create instance" {
				s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
				req.Header.Set("Content-Type", "application/json")
				s.mux.ServeHTTP(rec, req)
				wantField := "repositories"
				if tt.name == "update instance" {
					wantField = "browserEnabled"
				}
				if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), wantField) {
					t.Fatalf("status = %d, body = %s; want 400 naming %s", rec.Code, rec.Body.String(), wantField)
				}
				if _, err := s.store.Get(context.Background(), "unknown-create"); err == nil {
					t.Fatal("instance was created")
				}
				return
			}
			if tt.name == "update instance" {
				s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
				addInstanceToStore(t, s.store, "unknown-update", "bcdfghjklmnp", "")
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
				req.Header.Set("Content-Type", "application/json")
				s.mux.ServeHTTP(rec, req)
				if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "browserEnabled") {
					t.Fatalf("status = %d, body = %s; want 400 naming browserEnabled", rec.Code, rec.Body.String())
				}
				got, err := s.store.Get(context.Background(), "unknown-update")
				if err != nil {
					t.Fatal(err)
				}
				if got.BrowserEnabled {
					t.Fatal("instance changed despite rejected request")
				}
				return
			}
			s := newOwnershipTestServer(t)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			s.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
			}
			var response struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(response.Error, "unknown field ") {
				t.Fatalf("error does not name unknown field: %s", response.Error)
			}
			if tt.check != nil {
				tt.check(t, s)
			}
		})
	}
}

func TestLegacyLLMFieldAcceptedByCreateHandler(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/instances/check", strings.NewReader(`{"name":"legacy-llm","agentType":"opencode","litellmBaseUrl":"https://gateway.example"}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "unknown field") {
		t.Fatalf("legacy field was rejected: %s", rec.Body.String())
	}
	var response struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUnknownNestedInstanceFieldRejected(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/instances", strings.NewReader(`{"name":"nested-unknown","agentType":"opencode","repos":[{"url":"git@example.com:team/repo.git","urll":"x"}]}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	var response struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusBadRequest || !strings.Contains(response.Error, `unknown field "urll"`) {
		t.Fatalf("status = %d, body = %s; want 400 naming urll", rec.Code, rec.Body.String())
	}
	if _, err := s.store.Get(context.Background(), "nested-unknown"); err == nil {
		t.Fatal("instance was created")
	}
}

func TestUnknownLoginFieldRejected(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"x","extra":"y"}`))
	req.Header.Set("Content-Type", "application/json")
	(&LocalAuthenticator{}).HandleLogin(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "extra") {
		t.Fatalf("status = %d, want 400 naming extra; body: %s", rec.Code, rec.Body.String())
	}
}

func TestValidEnvCredentialWithArbitraryKeys(t *testing.T) {
	s := newOwnershipTestServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/credentials", strings.NewReader(`{"name":"arbitrary-env","kind":"env","envValues":{"UNLISTED_KEY":"value"}}`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body: %s", rec.Code, rec.Body.String())
	}
	var got credentials.Credential
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "arbitrary-env" {
		t.Fatalf("credential = %+v", got)
	}
}

func TestValidCreateAndUpdateRequestPayloadShapes(t *testing.T) {
	createPayload := `{"name":"ui-create","agentType":"opencode","runtimeClassName":"","imageRepository":"example/image","imageTag":"latest","toolsImageRepository":"example/tools","toolsImageTag":"latest","storageConfigSize":"1Gi","storageDataSize":"1Gi","storageWorkspaceSize":"1Gi","capabilities":{"toolbox":{"delivery":"copy"},"browser":{"web":{"external":true,"host":""}}},"repos":[{"url":"git@example.com:team/repo.git","ref":"main"}],"mode":"persistent"}`
	var create instances.CreateRequest
	if err := json.Unmarshal([]byte(createPayload), &create); err != nil {
		t.Fatalf("decode UI create payload: %v", err)
	}
	if create.Name != "ui-create" || len(create.Repos) != 1 || create.Repos[0].Ref != "main" {
		t.Fatalf("decoded create payload = %+v", create)
	}

	updatePayload := `{"runtimeClassName":"","imageRepository":"example/image","imageTag":"latest","toolsImageRepository":"example/tools","toolsImageTag":"latest","storageConfigSize":"1Gi","storageDataSize":"1Gi","storageWorkspaceSize":"1Gi","capabilities":{"browser":{"web":{"external":true,"host":""}}}}`
	var update instances.UpdateRequest
	if err := json.Unmarshal([]byte(updatePayload), &update); err != nil {
		t.Fatalf("decode UI update payload: %v", err)
	}
	if len(update.Capabilities) == 0 {
		t.Fatalf("decoded update payload = %+v", update)
	}
}

func TestInstanceResponseOmitsFlatCapabilityAliases(t *testing.T) {
	body, err := json.Marshal(instances.Instance{
		Spec:            instances.StoredSpec{Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{"web":{"external":true}}`)}},
		TerminalEnabled: true,
		ToolboxEnabled:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"browserEnabled", "buildkitEnabled", "codeServerEnabled", "k8sSandboxEnabled", "terminalEnabled", "toolboxEnabled"} {
		if strings.Contains(string(body), `"`+key+`"`) {
			t.Errorf("response includes removed alias %q: %s", key, body)
		}
	}
	if !strings.Contains(string(body), `"capabilities"`) {
		t.Fatalf("response is missing capabilities map: %s", body)
	}
}

func TestRemovedFlatCapabilityFieldsAreRejected(t *testing.T) {
	for _, field := range []string{"toolboxEnabled", "toolsDeliveryMode", "browserEnabled", "browserHost", "browserPassword", "codeServerEnabled", "opencodeTerminalEnabled", "buildkitEnabled", "registryEnabled", "k8sSandboxEnabled", "k8sAwarenessEnabled"} {
		t.Run(field, func(t *testing.T) {
			body := `{"` + field + `":true}`
			for name, target := range map[string]any{"create": &instances.CreateRequest{}, "update": &instances.UpdateRequest{}} {
				err := decodeJSON(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)), target)
				if err == nil || !strings.Contains(err.Error(), field) {
					t.Errorf("%s decode error = %v, want unknown field %s", name, err, field)
				}
			}
		})
	}
}
