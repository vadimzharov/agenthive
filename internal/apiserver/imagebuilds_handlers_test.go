package apiserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/imagebuilds"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func imageBuildAdminContext() context.Context {
	return withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin"}, "admin")
}

func TestBuildBasePullCredentialUsesCatalogEntry(t *testing.T) {
	entries := []instances.HarnessToolImage{
		{Name: "default", IsDefault: true, PullCredential: "default-pull"},
		{Name: "private-base", PullCredential: "catalog-pull"},
	}
	for _, tc := range []struct {
		name string
		base imagebuilds.BaseToolbox
		want string
	}{
		{"catalog", imagebuilds.BaseToolbox{Source: imagebuilds.BaseToolboxCatalog, CatalogEntry: "private-base"}, "catalog-pull"},
		{"built-in default", imagebuilds.BaseToolbox{Source: imagebuilds.BaseToolboxBuiltin}, "default-pull"},
		{"custom image", imagebuilds.BaseToolbox{Source: imagebuilds.BaseToolboxImage, PullCredential: "image-pull"}, "image-pull"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildBasePullCredential(tc.base, entries); got != tc.want {
				t.Fatalf("pull credential = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestImageRecipeHandlersCRUDResetAndEdited(t *testing.T) {
	s := newTestServer(t)
	s.imageRecipes = imagebuilds.NewStore(s.k8s, testNS)
	if err := s.imageRecipes.Seed(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := imageBuildAdminContext()
	seed, _ := imagebuilds.SeedByName(imagebuilds.ExtendDefaultToolboxSeed)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		if strings.Contains(path, "{name}") {
			req.SetPathValue("name", seed.Name)
		}
		w := httptest.NewRecorder()
		switch method + " " + path {
		case "POST /api/images/recipes":
			s.handleCreateImageRecipe(w, req)
		case "PUT /api/images/recipes/{name}":
			req.SetPathValue("name", seed.Name)
			s.handleUpdateImageRecipe(w, req)
		case "POST /api/images/recipes/{name}/reset":
			req.SetPathValue("name", seed.Name)
			s.handleResetImageRecipe(w, req)
		}
		return w
	}
	created := call(http.MethodPost, "/api/images/recipes", `{"name":"scratch-recipe","description":"scratch","repository":"scratch","dockerfile":"FROM scratch","baseToolbox":{"source":"builtin"}}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status %d: %s", created.Code, created.Body.String())
	}
	var recipe imagebuilds.Recipe
	if err := json.Unmarshal(created.Body.Bytes(), &recipe); err != nil {
		t.Fatal(err)
	}
	if recipe.Name != "scratch-recipe" || recipe.BuiltIn || recipe.Edited {
		t.Fatalf("new custom recipe = %+v", recipe)
	}
	if _, err := s.imageRecipes.Get(context.Background(), seed.Name); err != nil {
		t.Fatalf("seeded recipe missing: %v", err)
	}
	updatedBody, _ := json.Marshal(imagebuilds.Recipe{Name: seed.Name, Description: "changed", Repository: seed.Repository, Dockerfile: seed.Dockerfile, BaseToolbox: seed.BaseToolbox})
	updated := call(http.MethodPut, "/api/images/recipes/{name}", string(updatedBody))
	if updated.Code != http.StatusOK {
		t.Fatalf("update status %d: %s", updated.Code, updated.Body.String())
	}
	if err := json.Unmarshal(updated.Body.Bytes(), &recipe); err != nil {
		t.Fatal(err)
	}
	if !recipe.Edited {
		t.Fatal("updated built-in recipe should report edited=true")
	}
	reset := call(http.MethodPost, "/api/images/recipes/{name}/reset", "")
	if reset.Code != http.StatusOK {
		t.Fatalf("reset status %d: %s", reset.Code, reset.Body.String())
	}
	recipe = imagebuilds.Recipe{}
	if err := json.Unmarshal(reset.Body.Bytes(), &recipe); err != nil {
		t.Fatal(err)
	}
	if recipe.Edited || recipe.Description != seed.Description {
		t.Fatalf("reset did not restore seed: edited=%v descriptionEqual=%v dockerfileEqual=%v", recipe.Edited, recipe.Description == seed.Description, recipe.Dockerfile == seed.Dockerfile)
	}
}

func TestImageRecipeHandlerValidationReturns400(t *testing.T) {
	s := newTestServer(t)
	s.imageRecipes = imagebuilds.NewStore(s.k8s, testNS)
	if err := s.imageRecipes.Seed(context.Background()); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/images/recipes", strings.NewReader(`{"name":"bad name","description":"x","repository":"repo","dockerfile":"FROM scratch","baseToolbox":{"source":"builtin"}}`)).WithContext(imageBuildAdminContext())
	w := httptest.NewRecorder()
	s.handleCreateImageRecipe(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid recipe status %d: %s", w.Code, w.Body.String())
	}
}

func TestStartImageBuildWithoutTargetReturns400(t *testing.T) {
	s := newTestServer(t)
	s.imageRecipes = imagebuilds.NewStore(s.k8s, testNS)
	seed, _ := imagebuilds.SeedByName(imagebuilds.ExtendDefaultToolboxSeed)
	if err := s.imageRecipes.Create(context.Background(), seed); err != nil {
		t.Fatal(err)
	}
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	s.imageBuilds = imagebuilds.NewService(s.k8s, testNS)
	req := httptest.NewRequest(http.MethodPost, "/api/images/recipes/"+seed.Name+"/build", strings.NewReader(`{}`)).WithContext(imageBuildAdminContext())
	req.SetPathValue("name", seed.Name)
	res := httptest.NewRecorder()
	s.handleStartImageBuild(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestImageBuildRoutesForbidNonAdmins(t *testing.T) {
	s := newAuthTestServer()
	s.authMode = AuthModeLocal
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:user", Role: "user"}}
	for _, route := range []struct {
		method, path string
		level        AccessLevel
		handler      http.HandlerFunc
	}{
		{"GET", "/api/images/recipes", admin, s.handleListImageRecipes},
		{"POST", "/api/images/recipes", admin, s.handleCreateImageRecipe},
		{"GET", "/api/images/recipes/{name}", admin, s.handleGetImageRecipe},
		{"PUT", "/api/images/recipes/{name}", admin, s.handleUpdateImageRecipe},
		{"DELETE", "/api/images/recipes/{name}", admin, s.handleDeleteImageRecipe},
		{"POST", "/api/images/recipes/{name}/reset", admin, s.handleResetImageRecipe},
		{"POST", "/api/images/recipes/{name}/build", admin, s.handleStartImageBuild},
		{"GET", "/api/images/builds", admin, s.handleListImageBuilds},
		{"GET", "/api/images/builds/{id}", admin, s.handleGetImageBuild},
		{"GET", "/api/images/builds/{id}/logs", admin, s.handleImageBuildLogs},
		{"POST", "/api/images/builds/{id}/cancel", admin, s.handleCancelImageBuild},
		{"GET", "/api/settings/image-build-target", admin, s.handleGetImageBuildTarget},
		{"PUT", "/api/settings/image-build-target", admin, s.handleSetImageBuildTarget},
		{"POST", "/api/settings/image-build-target/check", admin, s.handleCheckImageBuildTarget},
	} {
		s.route(route.method+" "+route.path, route.level, route.handler)
	}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/images/recipes"}, {"POST", "/api/images/recipes"},
		{"GET", "/api/images/recipes/x"}, {"PUT", "/api/images/recipes/x"},
		{"DELETE", "/api/images/recipes/x"}, {"POST", "/api/images/recipes/x/reset"},
		{"POST", "/api/images/recipes/x/build"}, {"GET", "/api/images/builds"},
		{"GET", "/api/images/builds/x"}, {"GET", "/api/images/builds/x/logs"}, {"POST", "/api/images/builds/x/cancel"},
		{"GET", "/api/settings/image-build-target"}, {"PUT", "/api/settings/image-build-target"},
		{"POST", "/api/settings/image-build-target/check"},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		s.mux.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s status %d, want 403", tc.method, tc.path, w.Code)
		}
	}
}

func TestHarnessToolImageSourceBuildRoundTrip(t *testing.T) {
	s := newCatalogTestServer(t)
	request := []instances.HarnessToolImage{{Name: "default", Repository: "example.com/tools", Tag: "v1", IsDefault: true}, {Name: "built", Repository: "example.com/built", Tag: "v2", SourceBuild: "build-123"}}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	res := doCatalogRequest(s, http.MethodPut, "/api/settings/harness-tool-images", json.RawMessage(body))
	if res.Code != http.StatusOK {
		t.Fatalf("set catalog status %d: %s", res.Code, res.Body.String())
	}
	var got []instances.HarnessToolImage
	if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].SourceBuild != "build-123" {
		t.Fatalf("sourceBuild round-trip = %#v", got)
	}
}

func TestImageBuildTargetCanBeCleared(t *testing.T) {
	s := newTestServer(t)
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	if err := s.agentSettings.SetImageBuildTarget(context.Background(), instances.ImageBuildTarget{Registry: "registry.example/team", Credential: "credential-id"}); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.handleSetImageBuildTarget(w, httptest.NewRequest(http.MethodPut, "/api/settings/image-build-target", strings.NewReader(`{"registry":"","credential":""}`)).WithContext(imageBuildAdminContext()))
	if w.Code != http.StatusOK {
		t.Fatalf("clear status %d: %s", w.Code, w.Body.String())
	}
	var target instances.ImageBuildTarget
	if err := json.Unmarshal(w.Body.Bytes(), &target); err != nil || target.Registry != "" || target.Credential != "" {
		t.Fatalf("cleared target = %#v err=%v", target, err)
	}
}

func TestImageBuildTargetRejectsNonAdminCredential(t *testing.T) {
	s := newTestServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	userCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:user"), "user"), Identity{Subject: "local:user"}, "user")
	cred, err := s.creds.Create(userCtx, credentials.CreateRequest{Name: "private-registry", Kind: credentials.KindRegistry, RegistryServer: "https://registry.example.com", RegistryUsername: "user", RegistryPassword: "password"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(instances.ImageBuildTarget{Registry: "https://registry.example.com/team", Credential: cred.ID})
	w := httptest.NewRecorder()
	s.handleSetImageBuildTarget(w, httptest.NewRequest(http.MethodPut, "/api/settings/image-build-target", strings.NewReader(string(body))).WithContext(imageBuildAdminContext()))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("non-admin-owned credential status %d: %s", w.Code, w.Body.String())
	}
}

func TestCheckRegistryPushAccessAuthChallenges(t *testing.T) {
	jwt := func(actions ...string) string {
		claims, _ := json.Marshal(map[string]any{"access": []any{map[string]any{"type": "repository", "name": "team/agenthive-build-probe", "actions": actions}}})
		return "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".signature"
	}
	for _, tc := range []struct {
		name, challenge, token        string
		noAuth, basic, badCredentials bool
		wantOK, wantPush              bool
	}{
		{name: "bearer push granted", challenge: `Bearer realm="/token",service="registry.test"`, token: jwt("pull", "push"), wantOK: true, wantPush: true},
		{name: "bearer push denied", challenge: `Bearer realm="/token",service="registry.test"`, token: jwt("pull"), wantOK: true, wantPush: false},
		{name: "bad credentials", challenge: `Bearer realm="/token",service="registry.test"`, badCredentials: true},
		{name: "no auth", noAuth: true, wantOK: true, wantPush: false},
		{name: "basic auth", challenge: `Basic realm="registry.test"`, basic: true, wantOK: true, wantPush: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v2/" {
					if tc.noAuth {
						w.WriteHeader(http.StatusOK)
						return
					}
					if tc.basic {
						user, password, ok := r.BasicAuth()
						if ok && user == "user" && password == "password" {
							w.WriteHeader(http.StatusOK)
							return
						}
						w.Header().Set("WWW-Authenticate", tc.challenge)
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					w.Header().Set("WWW-Authenticate", tc.challenge)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.URL.Path == "/token" {
					gotUser, gotPassword, _ := r.BasicAuth()
					if tc.badCredentials || gotUser != "user" || gotPassword != "password" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					if r.URL.Query().Get("service") != "registry.test" || r.URL.Query().Get("scope") != "repository:team/agenthive-build-probe:push,pull" {
						t.Errorf("token request query = %s", r.URL.RawQuery)
					}
					_, _ = fmt.Fprintf(w, `{"token":%q}`, tc.token)
					return
				}
				http.NotFound(w, r)
			}))
			defer server.Close()
			got := checkRegistryPushAccess(server.URL, server.URL+"/team", "user", "password")
			if got.OK != tc.wantOK || got.PushGranted != tc.wantPush {
				t.Fatalf("result = %+v, want ok=%v pushGranted=%v", got, tc.wantOK, tc.wantPush)
			}
			if strings.Contains(fmt.Sprint(got), "password") {
				t.Fatal("result exposed credential")
			}
		})
	}
}

func TestNormalizeRegistryServer(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"registry.example.com", "https://registry.example.com"},
		{"registry.example.com:5000", "https://registry.example.com:5000"},
		{"http://registry.example.com:5000", "http://registry.example.com:5000"},
		{"https://registry.example.com", "https://registry.example.com"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			if got := normalizeRegistryServer(tc.input); got != tc.want {
				t.Fatalf("normalizeRegistryServer(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestStartImageBuildAgentRecipeFillsBuildArgs(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	def := &v1alpha1.AgentDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "claude", Namespace: testNS},
		Spec: v1alpha1.AgentDefinitionSpec{
			DisplayName: "Claude Code",
			Summary:     "test",
			Install: v1alpha1.AgentInstallSpec{
				NPM: &v1alpha1.AgentNPMSpec{
					Package:       "@anthropic-ai/claude-code",
					Version:       "2.1.0",
					Integrity:     "sha512-abc123",
					IgnoreScripts: false,
					Bin:           "claude",
				},
				BaseImage: "node:22-alpine",
			},
			Modes: []string{"persistent"},
		},
	}
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(def).Build()

	s := newTestServer(t)
	s.definitionClient = ctrlClient
	s.definitionNS = testNS
	s.imageRecipes = imagebuilds.NewStore(s.k8s, testNS)
	if err := s.imageRecipes.Seed(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	s.agentSettings.SetDefaultToolsImage("registry.example.com/tools", "v1")
	s.creds = credentials.NewManager(s.k8s, testNS)
	pushCred, err := s.creds.Create(context.Background(), credentials.CreateRequest{Name: "push", Kind: credentials.KindRegistry, RegistryServer: "https://registry.example.com", RegistryUsername: "u", RegistryPassword: "p"})
	if err != nil {
		t.Fatal(err)
	}
	_ = pushCred
	if err := s.agentSettings.SetImageBuildTarget(context.Background(), instances.ImageBuildTarget{Registry: "https://registry.example.com/team", Credential: pushCred.ID}); err != nil {
		t.Fatal(err)
	}
	s.agentSettings.SetDefaultToolsImage("registry.example.com/tools", "v1")
	s.imageBuilds = imagebuilds.NewService(s.k8s, testNS)

	recipeName := imagebuilds.ClaudeCodeAgentSeed
	req := httptest.NewRequest(http.MethodPost, "/api/images/recipes/"+recipeName+"/build", strings.NewReader(`{}`)).WithContext(imageBuildAdminContext())
	req.SetPathValue("name", recipeName)
	res := httptest.NewRecorder()
	s.handleStartImageBuild(res, req)
	if res.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	var record imagebuilds.BuildRecord
	if err := json.Unmarshal(res.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record.DefinitionID != "claude" {
		t.Errorf("DefinitionID = %q, want claude", record.DefinitionID)
	}
	if record.CLIVersion != "2.1.0" {
		t.Errorf("CLIVersion = %q, want 2.1.0", record.CLIVersion)
	}
	// Check the Job was created with the right build args
	job, err := s.k8s.BatchV1().Jobs(imagebuilds.BuildNamespace).Get(context.Background(), record.JobName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("getting job %s: %v", record.JobName, err)
	}
	cmd := job.Spec.Template.Spec.Containers[0].Command[2]
	for _, want := range []string{
		"--opt=build-arg:AGENT_BASE_IMAGE=node:22-alpine",
		"--opt=build-arg:AGENT_PACKAGE=@anthropic-ai/claude-code",
		"--opt=build-arg:AGENT_VERSION=2.1.0",
		"--opt=build-arg:AGENT_INTEGRITY=sha512-abc123",
		"--opt=build-arg:AGENT_IGNORE_SCRIPTS=false",
		"--opt=build-arg:AGENT_BIN=claude",
		"--opt=label:agenthive.io/agent-definition=claude",
		"--opt=label:agenthive.io/agent-cli-version=2.1.0",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("Job command missing %q", want)
		}
	}
}

func TestStartImageBuildAgentRecipe422WhenDefinitionMissing(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).Build()

	s := newTestServer(t)
	s.definitionClient = ctrlClient
	s.definitionNS = testNS
	s.imageRecipes = imagebuilds.NewStore(s.k8s, testNS)
	if err := s.imageRecipes.Seed(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	s.creds = credentials.NewManager(s.k8s, testNS)
	pushCred, err := s.creds.Create(context.Background(), credentials.CreateRequest{Name: "push", Kind: credentials.KindRegistry, RegistryServer: "https://registry.example.com", RegistryUsername: "u", RegistryPassword: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetImageBuildTarget(context.Background(), instances.ImageBuildTarget{Registry: "https://registry.example.com/team", Credential: pushCred.ID}); err != nil {
		t.Fatal(err)
	}
	s.agentSettings.SetDefaultToolsImage("registry.example.com/tools", "v1")
	s.imageBuilds = imagebuilds.NewService(s.k8s, testNS)

	recipeName := imagebuilds.ClaudeCodeAgentSeed
	req := httptest.NewRequest(http.MethodPost, "/api/images/recipes/"+recipeName+"/build", strings.NewReader(`{}`)).WithContext(imageBuildAdminContext())
	req.SetPathValue("name", recipeName)
	res := httptest.NewRecorder()
	s.handleStartImageBuild(res, req)
	if res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestStartImageBuildAgentRecipe422WhenNoNPM(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	def := &v1alpha1.AgentDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "claude", Namespace: testNS},
		Spec: v1alpha1.AgentDefinitionSpec{
			DisplayName: "Claude Code",
			Summary:     "test",
			Install: v1alpha1.AgentInstallSpec{
				Image: "some/image:latest",
			},
			Modes: []string{"persistent"},
		},
	}
	ctrlClient := fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(def).Build()

	s := newTestServer(t)
	s.definitionClient = ctrlClient
	s.definitionNS = testNS
	s.imageRecipes = imagebuilds.NewStore(s.k8s, testNS)
	if err := s.imageRecipes.Seed(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.agentSettings = instances.NewAgentSettingsStore(s.k8s, testNS)
	s.creds = credentials.NewManager(s.k8s, testNS)
	pushCred, err := s.creds.Create(context.Background(), credentials.CreateRequest{Name: "push", Kind: credentials.KindRegistry, RegistryServer: "https://registry.example.com", RegistryUsername: "u", RegistryPassword: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.agentSettings.SetImageBuildTarget(context.Background(), instances.ImageBuildTarget{Registry: "https://registry.example.com/team", Credential: pushCred.ID}); err != nil {
		t.Fatal(err)
	}
	s.agentSettings.SetDefaultToolsImage("registry.example.com/tools", "v1")
	s.imageBuilds = imagebuilds.NewService(s.k8s, testNS)

	recipeName := imagebuilds.ClaudeCodeAgentSeed
	req := httptest.NewRequest(http.MethodPost, "/api/images/recipes/"+recipeName+"/build", strings.NewReader(`{}`)).WithContext(imageBuildAdminContext())
	req.SetPathValue("name", recipeName)
	res := httptest.NewRecorder()
	s.handleStartImageBuild(res, req)
	if res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}
