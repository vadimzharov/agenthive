package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

func TestUpdateAllIncludesAHCLIUpdate(t *testing.T) {
	inst := &instances.Instance{UpdateAvailable: &instances.UpdateAvailable{Reasons: []string{"AgentHive CLI 1.0.0 → 1.1.0"}}}
	if !isUpdateAllCandidate(inst) {
		t.Fatal("agent marked for ah CLI update is not included in Update all")
	}
	if isUpdateAllCandidate(&instances.Instance{Spec: instances.StoredSpec{Mode: "task"}}) {
		t.Fatal("task agent without an update should not be included in Update all")
	}
}

func TestRunUpdateAllIsSequentialAndContinuesAfterFailure(t *testing.T) {
	specs := []*instances.StoredSpec{
		{ID: "first", Name: "first", Mode: "persistent"},
		{ID: "failed", Name: "failed", Mode: "persistent"},
		{ID: "last", Name: "last", Mode: "persistent"},
	}
	var called []string
	response := runUpdateAll(context.Background(), specs, false, func(_ context.Context, id string, restart bool) (*instances.Instance, error) {
		if restart {
			t.Fatal("bulk update unexpectedly requested restart")
		}
		called = append(called, id)
		if id == "failed" {
			return nil, errors.New("update failed")
		}
		return &instances.Instance{Spec: instances.StoredSpec{Name: id}}, nil
	})
	if !reflect.DeepEqual(called, []string{"first", "failed", "last"}) {
		t.Fatalf("update order = %v", called)
	}
	if response.Updated != 2 || response.Errors != 1 || len(response.Results) != 3 {
		t.Fatalf("response = %#v", response)
	}
	if response.Results[1].ID != "failed" || response.Results[1].Error != "update failed" {
		t.Fatalf("failed result = %#v", response.Results[1])
	}
}

func TestRunUpdateAllSkippedAgentsInResults(t *testing.T) {
	specs := []*instances.StoredSpec{
		{ID: "ok", Name: "ok", Mode: "persistent"},
		{ID: "task", Name: "task", Mode: "task"},
		{ID: "del", Name: "del", Mode: "persistent", Deleting: true},
		{ID: "prov", Name: "prov", Mode: "persistent", Provisioning: true},
	}
	response := runUpdateAll(context.Background(), specs, false, func(_ context.Context, id string, restart bool) (*instances.Instance, error) {
		return &instances.Instance{Spec: instances.StoredSpec{Name: id}}, nil
	})
	if response.Updated != 1 || response.Skipped != 3 || len(response.Results) != 4 {
		t.Fatalf("response = %#v", response)
	}
	if !response.Results[1].Skipped || response.Results[1].Reason != "task mode" {
		t.Fatalf("task result = %#v", response.Results[1])
	}
	if !response.Results[2].Skipped || response.Results[2].Reason != "deleting" {
		t.Fatalf("del result = %#v", response.Results[2])
	}
	if !response.Results[3].Skipped || response.Results[3].Reason != "provisioning" {
		t.Fatalf("prov result = %#v", response.Results[3])
	}
}

func TestFilterUpdateAllSpecsByOwner(t *testing.T) {
	specs := []*instances.StoredSpec{
		{ID: "alice", Owner: "local:alice"},
		{ID: "bob", Owner: "local:bob"},
	}
	if got := filterUpdateAllSpecs(specs, "admin", "local:admin"); !reflect.DeepEqual(got, specs) {
		t.Fatalf("admins got %#v, want all specs", got)
	}
	got := filterUpdateAllSpecs(specs, "user", "local:alice")
	if len(got) != 1 || got[0].ID != "alice" {
		t.Fatalf("user got %#v, want own instance", got)
	}
}

func TestRunUpdateAllCanSkipOpenCodeMajorUpgrade(t *testing.T) {
	specs := []*instances.StoredSpec{{ID: "move", Name: "move", Mode: "persistent"}, {ID: "keep", Name: "keep", Mode: "persistent"}}
	changes := map[string]*instances.AgentImageChange{"move": {From: "opencode:1.19.6", To: "opencode:2.6.7", Warning: &instances.AgentImageChangeWarning{Code: "opencode-v1-to-v2"}}}
	called := []string{}
	response := runUpdateAllWithImageChangeSkip(context.Background(), specs, false, true, changes, func(_ context.Context, id string, _ bool) (*instances.Instance, error) {
		called = append(called, id)
		return &instances.Instance{Spec: instances.StoredSpec{Name: id}}, nil
	})
	if !reflect.DeepEqual(called, []string{"keep"}) || response.Updated != 1 || response.Skipped != 1 || response.Results[0].Reason != "OpenCode 1.x to 2.x" {
		t.Fatalf("calls=%v response=%#v", called, response)
	}
}

func TestRunUpdateAllAppliesChangedFollowedToolboxAndContinuesAfterRefusal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	k8s := k8sfake.NewSimpleClientset()
	gvr := schema.GroupVersionResource{Group: v1alpha1.GroupVersion.Group, Version: v1alpha1.GroupVersion.Version, Resource: "agentinstances"}
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "AgentInstanceList"})
	store := instances.NewStore(k8s, dyn, "agenthive")
	settings := instances.NewAgentSettingsStore(k8s, "agenthive")
	if _, _, err := settings.SetHarnessToolImages(ctx, []instances.HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v1", IsDefault: true, Tools: []string{"git", "buildctl"}}}, nil); err != nil {
		t.Fatal(err)
	}
	p := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, settings, nil, instances.DefaultConfig(), nil)
	base := func(id, name string, capabilities map[string]json.RawMessage) instances.StoredSpec {
		return instances.StoredSpec{Name: name, ID: id, Namespace: "hive-" + id, AgentType: "opencode", Mode: "persistent", Owner: "none:", ToolsImageRepository: "repo/tools", ToolsImageTag: "v1", FollowedToolboxImageID: "stable-id", FollowedToolboxImageName: "Developer", Capabilities: capabilities, RequestID: "initial"}
	}
	safe := base("bcdfghjklmnp", "safe", map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)})
	refused := base("cdefghjklmnpq", "refused", map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`)})
	for _, spec := range []instances.StoredSpec{safe, refused} {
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
	}
	if _, _, err := settings.SetHarnessToolImages(ctx, []instances.HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	go func() {
		for ctx.Err() == nil {
			for _, id := range []string{safe.ID, refused.ID} {
				cr, err := store.GetCR(ctx, id)
				if err == nil && cr.Annotations["agenthive.io/request"] != cr.Status.ObservedRequest {
					req := cr.Annotations["agenthive.io/request"]
					_ = store.UpdateStatus(ctx, id, func(status *v1alpha1.AgentInstanceStatus) { status.ObservedRequest = req; status.Provisioning = false })
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	response := runUpdateAll(ctx, []*instances.StoredSpec{&safe, &refused}, false, p.UpdateInstance)
	if response.Updated != 1 || response.Errors != 1 || response.Results[0].ID != safe.ID || response.Results[1].ID != refused.ID || !strings.Contains(response.Results[1].Error, "needs buildctl") {
		t.Fatalf("update-all response = %#v", response)
	}
	got, err := store.GetByID(ctx, safe.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ToolsImageTag != "v2" || got.FollowedToolboxImageID != "stable-id" {
		t.Fatalf("accepted follower image = %s:%s follow=%q", got.ToolsImageRepository, got.ToolsImageTag, got.FollowedToolboxImageID)
	}
}
