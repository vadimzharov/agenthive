package instances

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/role"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"k8s.io/client-go/kubernetes/fake"
)

func TestUpdateInstanceLeavesStoredSpecUnchangedAndWritesRequest(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	spec := StoredSpec{
		Name:            "agent",
		ID:              "bcdfghjklmnp",
		Namespace:       "hive-bcdfghjklmnp",
		AgentType:       AgentOpenCode,
		Mode:            "persistent",
		Owner:           "local:alice",
		ImageRepository: "example.com/agent",
		ImageTag:        "v1",
		RequestID:       "old-request",
	}
	if err := store.Reserve(ctx, spec, spec.RequestID); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = spec.RequestID
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k8s.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	updateCtx, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()
	if _, err := p.UpdateInstance(updateCtx, spec.ID, false); err == nil {
		t.Fatal("UpdateInstance unexpectedly succeeded without a running reconciler")
	}
	after, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Annotations[requestAnnotation] == "" || after.Annotations[requestAnnotation] == cr.Annotations[requestAnnotation] {
		t.Fatalf("request annotation = %q, expected a new request", after.Annotations[requestAnnotation])
	}
	if after.Spec.Name != cr.Spec.Name || after.Spec.ID != cr.Spec.ID || after.Spec.ImageTag != cr.Spec.ImageTag {
		t.Fatalf("stored spec changed: before=%#v after=%#v", cr.Spec, after.Spec)
	}
}

func TestFullDialogTagOnlyUpdateDoesNotWriteRequest(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	spec := StoredSpec{Name: "agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "persistent", Owner: "none:", ImageRepository: "example.com/agent", ImageTag: "v1", VolumeRetentionPolicy: "delete", ResourceRequestsCPU: "25m", ResourceRequestsMemory: "128Mi", ResourceLimitsMemory: "2Gi", ToolsImageRepository: "example.com/agent-tools", ToolsImageTag: "v1", ToolsDeliveryMode: "copy", Capabilities: map[string]json.RawMessage{"terminal": json.RawMessage(`{"tty":{"external":false}}`), "toolbox": json.RawMessage(`{"delivery":"copy"}`)}, RequestID: "old-request"}
	if err := store.Reserve(ctx, spec, spec.RequestID); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = spec.RequestID
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	readOnly := false
	retention := "delete"
	_, err := p.Update(ctx, spec.ID, UpdateRequest{
		Tags: []string{"team:payments"}, ReadOnlyRootFilesystem: &readOnly,
		LLMModels: []string{}, EnvCredentialIDs: []string{}, EnvCredentialNames: []string{},
		FileCredentialIDs: []string{}, FileCredentialNames: []string{}, CustomSkills: []string{},
		VolumeRetentionPolicy: &retention,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Annotations[requestAnnotation] != "old-request" {
		got, _ := store.GetByID(ctx, spec.ID)
		var changed []string
		a, b := reflect.ValueOf(spec), reflect.ValueOf(*got)
		for i := 0; i < a.NumField(); i++ {
			if !reflect.DeepEqual(a.Field(i).Interface(), b.Field(i).Interface()) {
				changed = append(changed, a.Type().Field(i).Name)
			}
		}
		t.Fatalf("request annotation changed to %q; spec fields differ: %v", after.Annotations[requestAnnotation], changed)
	}
	if after.Generation != 0 {
		t.Fatalf("generation = %d, expected unchanged", after.Generation)
	}
	if after.Labels["tag.agenthive.io/team"] != "payments" {
		t.Fatalf("tag labels = %#v", after.Labels)
	}
	beforeMove, err := store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Update(role.With(ctx, "admin"), spec.ID, UpdateRequest{ToolsImageRepository: "example.com/agent-tools-next", ToolsImageTag: "v2"}, false); err != nil {
		t.Fatalf("toolbox-only update: %v", err)
	}
	afterMove, err := store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	var changed []string
	a, b := reflect.ValueOf(*beforeMove), reflect.ValueOf(*afterMove)
	for i := 0; i < a.NumField(); i++ {
		name := a.Type().Field(i).Name
		if name == "ToolsImageRepository" || name == "ToolsImageTag" || name == "RequestID" || name == "ObservedRequest" {
			continue
		}
		if !reflect.DeepEqual(a.Field(i).Interface(), b.Field(i).Interface()) {
			changed = append(changed, name)
		}
	}
	if len(changed) != 0 {
		t.Fatalf("toolbox-only update changed unrelated spec fields: %v", changed)
	}
	if afterMove.ToolsImageRepository != "example.com/agent-tools-next" || afterMove.ToolsImageTag != "v2" {
		t.Fatalf("toolbox image = %s:%s", afterMove.ToolsImageRepository, afterMove.ToolsImageTag)
	}
}

func TestTagAndProtectionMetadataUpdateDoesNotWriteRequest(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	store := NewStore(k8s, dyn, storeTestNS)
	settings := NewAgentSettingsStore(k8s, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	spec := StoredSpec{Name: "agent", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, Mode: "persistent", Owner: "local:alice", ImageRepository: "example.com/agent", ImageTag: "v1", Tags: []string{"old"}, RequestID: "old-request"}
	if err := store.Reserve(ctx, spec, spec.RequestID); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = spec.RequestID
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	p := &Provisioner{k8s: k8s, store: store, agentSettings: settings}
	p.hostCache = newHostnameCache(p.buildHostIndex)
	enabled := true
	if _, err := p.Update(ctx, spec.ID, UpdateRequest{DeletionProtection: &enabled, Tags: []string{"team:payments"}}, false); err != nil {
		t.Fatal(err)
	}
	after, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Annotations[requestAnnotation] != "old-request" {
		t.Fatalf("request annotation = %q", after.Annotations[requestAnnotation])
	}
	if after.Generation != 0 {
		t.Fatalf("generation = %d, want unchanged zero generation", after.Generation)
	}
	if after.Annotations[deletionProtectionAnnotation] != "true" {
		t.Fatalf("protection annotation = %q", after.Annotations[deletionProtectionAnnotation])
	}
	if after.Labels["tag.agenthive.io/team"] != "payments" {
		t.Fatalf("tag labels after metadata update = %#v", after.Labels)
	}
	if _, ok := after.Labels["tag.agenthive.io/old"]; ok {
		t.Fatalf("stale tag label remains: %#v", after.Labels)
	}
	if _, err := p.Update(role.With(ctx, "admin"), spec.ID, UpdateRequest{Tags: []string{"team:search"}, ImageTag: "v2"}, false); err != nil {
		t.Fatalf("mixed tags and image update: %v", err)
	}
	mixed, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if mixed.Annotations[requestAnnotation] == "old-request" {
		t.Fatal("mixed update did not write a request annotation")
	}
	if mixed.Labels["tag.agenthive.io/team"] != "search" {
		t.Fatalf("mixed update tag labels = %#v", mixed.Labels)
	}
}
