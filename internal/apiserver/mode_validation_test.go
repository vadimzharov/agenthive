package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestCheckCreateModeValidationReturns400(t *testing.T) {
	// Set up the definition client with seeded definitions + a task-only custom definition.
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	defClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := agentseeds.SeedDefinitions(ctx, defClient, "agenthive"); err != nil {
		t.Fatal(err)
	}

	// Mark all seeded definitions as valid
	var defs v1alpha1.AgentDefinitionList
	if err := defClient.List(ctx, &defs, client.InNamespace("agenthive")); err != nil {
		t.Fatal(err)
	}
	for i := range defs.Items {
		d := &defs.Items[i]
		d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
		if err := defClient.Status().Update(ctx, d); err != nil {
			t.Fatalf("mark %s valid: %v", d.Name, err)
		}
	}

	// Create a task-only custom definition
	taskOnly := v1alpha1.AgentDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "task-only-agent", Namespace: "agenthive"},
		Spec: v1alpha1.AgentDefinitionSpec{
			DisplayName: "Task Only Agent",
			Adapter:     "custom",
			Modes:       []string{"task"},
			User:        v1alpha1.AgentUserSpec{Name: "user", Home: "/home/user"},
			Paths: v1alpha1.AgentPathsSpec{
				Config:  "/home/user/.config",
				Data:    "/home/user/.data",
				Uploads: "/home/user/.uploads",
			},
		},
	}
	if err := defClient.Create(ctx, &taskOnly); err != nil {
		t.Fatal(err)
	}
	taskOnly.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	if err := defClient.Status().Update(ctx, &taskOnly); err != nil {
		t.Fatal(err)
	}

	// Build test server
	k8s := k8sfake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, "agenthive")
	agentSettings := instances.NewAgentSettingsStore(k8s, "agenthive")
	if err := agentSettings.SetUserFieldGatingSettings(ctx, instances.UserFieldGatingSettings{}); err != nil {
		t.Fatal(err)
	}
	for _, at := range instances.AllAgentTypes() {
		if err := agentSettings.Set(ctx, at, "default-repo", "default-tag"); err != nil {
			t.Fatalf("set agent defaults %s: %v", at, err)
		}
	}
	agentSettings.SetDefaultToolsImage("ghcr.io/vadimzharov/agent-tools", "v1.0.0")
	agentSettings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, agentSettings, nil, instances.ProvisionerConfig{}, nil)
	prov.SetDefinitionClient(defClient, "agenthive")

	s := &Server{
		provisioner:   prov,
		agentSettings: agentSettings,
		mux:           http.NewServeMux(),
		authenticator: &NoneAuthenticator{},
		authMode:      AuthModeNone,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	s.routes()

	t.Run("task-only agent rejected in persistent mode via check endpoint", func(t *testing.T) {
		payload := map[string]any{
			"name":      "test-persistent",
			"agentType": "task-only-agent",
			"mode":      "persistent",
		}
		body := strings.NewReader(string(mustJSON(t, payload)))
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/instances/check", body)
		req.Header.Set("Content-Type", "application/json")
		s.mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body: %s", rec.Code, rec.Body.String())
		}
		var resp map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !strings.Contains(resp["error"], "Task Only Agent") {
			t.Errorf("error should mention agent: %v", resp)
		}
		if !strings.Contains(resp["error"], "persistent") {
			t.Errorf("error should mention mode: %v", resp)
		}
	})

	t.Run("task-only agent accepted in task mode via check endpoint", func(t *testing.T) {
		payload := map[string]any{
			"name":             "test-task",
			"agentType":        "task-only-agent",
			"mode":             "task",
			"taskInstructions": "do something",
		}
		body := strings.NewReader(string(mustJSON(t, payload)))
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/instances/check", body)
		req.Header.Set("Content-Type", "application/json")
		s.mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("built-in agent accepted in persistent mode (default)", func(t *testing.T) {
		payload := map[string]any{
			"name":      "test-opencode",
			"agentType": "opencode",
		}
		body := strings.NewReader(string(mustJSON(t, payload)))
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/instances/check", body)
		req.Header.Set("Content-Type", "application/json")
		s.mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestCreateRejectsModeMismatch(t *testing.T) {
	// Full Provisioner.Create path rejects a task-only custom definition in persistent mode.
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	defClient := ctrlfake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	ctx := context.Background()
	if err := agentseeds.SeedDefinitions(ctx, defClient, "agenthive"); err != nil {
		t.Fatal(err)
	}

	var defs v1alpha1.AgentDefinitionList
	if err := defClient.List(ctx, &defs, client.InNamespace("agenthive")); err != nil {
		t.Fatal(err)
	}
	for i := range defs.Items {
		d := &defs.Items[i]
		d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
		if err := defClient.Status().Update(ctx, d); err != nil {
			t.Fatalf("mark %s valid: %v", d.Name, err)
		}
	}

	taskOnly := v1alpha1.AgentDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "task-only-agent", Namespace: "agenthive"},
		Spec: v1alpha1.AgentDefinitionSpec{
			DisplayName: "Task Only Agent",
			Adapter:     "custom",
			Modes:       []string{"task"},
			User:        v1alpha1.AgentUserSpec{Name: "user", Home: "/home/user"},
			Paths: v1alpha1.AgentPathsSpec{
				Config:  "/home/user/.config",
				Data:    "/home/user/.data",
				Uploads: "/home/user/.uploads",
			},
		},
	}
	if err := defClient.Create(ctx, &taskOnly); err != nil {
		t.Fatal(err)
	}
	taskOnly.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	if err := defClient.Status().Update(ctx, &taskOnly); err != nil {
		t.Fatal(err)
	}

	k8s := k8sfake.NewSimpleClientset()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{agentInstanceGVRForTest: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, "agenthive")
	agentSettings := instances.NewAgentSettingsStore(k8s, "agenthive")
	if err := agentSettings.SetUserFieldGatingSettings(ctx, instances.UserFieldGatingSettings{}); err != nil {
		t.Fatal(err)
	}
	for _, at := range instances.AllAgentTypes() {
		if err := agentSettings.Set(ctx, at, "default-repo", "default-tag"); err != nil {
			t.Fatalf("set agent defaults %s: %v", at, err)
		}
	}
	agentSettings.SetDefaultToolsImage("ghcr.io/vadimzharov/agent-tools", "v1.0.0")
	agentSettings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")

	prov := instances.NewProvisioner(k8s, nil, nil, nil, store, nil, agentSettings, nil, instances.ProvisionerConfig{}, nil)
	prov.SetDefinitionClient(defClient, "agenthive")

	// Create with task-only agent in persistent mode must fail at mode validation.
	_, err := prov.Create(ctx, instances.CreateRequest{
		Name:      "test-create-mode",
		AgentType: "task-only-agent",
		Mode:      "persistent",
	}, false)
	if err == nil {
		t.Fatal("expected error creating task-only agent in persistent mode, got nil")
	}
	if !strings.Contains(err.Error(), "Task Only Agent") {
		t.Fatalf("error should mention agent: %v", err)
	}
	if !strings.Contains(err.Error(), "persistent") {
		t.Fatalf("error should mention rejected mode: %v", err)
	}
}
