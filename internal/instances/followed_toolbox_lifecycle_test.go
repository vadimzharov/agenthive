package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/role"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func followedToolboxFixture(t *testing.T, capabilities map[string]json.RawMessage) (*Provisioner, StoredSpec) {
	t.Helper()
	ctx := context.Background()
	p, _ := newReconcileTestProvisioner(t)
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v1", IsDefault: true, Tools: []string{"git", "buildctl"}}}, nil); err != nil {
		t.Fatal(err)
	}
	spec := StoredSpec{Name: "followed", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, Mode: "persistent", Owner: "none:", ToolsImageRepository: "repo/tools", ToolsImageTag: "v1", FollowedToolboxImageID: "stable-id", FollowedToolboxImageName: "Developer", Capabilities: capabilities, RequestID: "initial"}
	if err := p.store.Reserve(ctx, spec, spec.RequestID); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Provisioning = false
		status.ObservedRequest = spec.RequestID
		status.ObservedGeneration = 1
	}); err != nil {
		t.Fatal(err)
	}
	return p, spec
}

func TestUpdateInstanceAppliesChangedFollowedToolboxImage(t *testing.T) {
	ctx := context.Background()
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	dyn := p.store.dyn.(*dynamicfake.FakeDynamicClient)
	patchesBefore := countPatchActions(dyn.Actions())
	updateCtx, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()
	if _, err := p.UpdateInstance(updateCtx, spec.ID, false); err == nil {
		t.Fatal("UpdateInstance returned before the fake controller handled the request")
	}
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ToolsImageRepository != "repo/tools" || got.ToolsImageTag != "v2" || got.FollowedToolboxImageID != "stable-id" || got.RequestID == spec.RequestID {
		t.Fatalf("followed update = %s:%s follow=%q request=%q", got.ToolsImageRepository, got.ToolsImageTag, got.FollowedToolboxImageID, got.RequestID)
	}
	patches := patchActions(dyn.Actions())[patchesBefore:]
	if len(patches) != 1 || !strings.Contains(string(patches[0].GetPatch()), `"path":"/spec"`) || !strings.Contains(string(patches[0].GetPatch()), strings.ReplaceAll(requestAnnotation, "/", "~1")) {
		t.Fatalf("followed image and request weren't saved together: %d patches", len(patches))
	}
}

func patchActions(actions []k8stesting.Action) []k8stesting.PatchAction {
	var patches []k8stesting.PatchAction
	for _, action := range actions {
		if patch, ok := action.(k8stesting.PatchAction); ok {
			patches = append(patches, patch)
		}
	}
	return patches
}

func countPatchActions(actions []k8stesting.Action) int {
	return len(patchActions(actions))
}

func TestUpdateFollowingThereAndBackStoresNameAndPinClearsBoth(t *testing.T) {
	ctx := role.With(context.Background(), "admin")
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v1", IsDefault: true}, {ID: "small-id", Name: "Small", Repository: "repo/small", Tag: "v1"}}, nil); err != nil {
		t.Fatal(err)
	}
	pick := func(name string) UpdateRequest {
		return UpdateRequest{Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"` + name + `"}`)}}
	}
	if _, err := p.Update(ctx, spec.ID, pick("Small"), false); err != nil {
		t.Fatal(err)
	}
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.FollowedToolboxImageID != "small-id" || got.FollowedToolboxImageName != "Small" {
		t.Fatalf("after Developer -> Small: follow=%q name=%q", got.FollowedToolboxImageID, got.FollowedToolboxImageName)
	}
	if _, err := p.Update(ctx, spec.ID, pick("Developer"), false); err != nil {
		t.Fatal(err)
	}
	got, err = p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.FollowedToolboxImageID != "stable-id" || got.FollowedToolboxImageName != "Developer" || got.ToolsImageRepository != "repo/tools" {
		t.Fatalf("after Small -> Developer: follow=%q name=%q image=%s", got.FollowedToolboxImageID, got.FollowedToolboxImageName, got.ToolsImageRepository)
	}
	if _, err := p.Update(ctx, spec.ID, UpdateRequest{PinToolsImage: true}, false); err != nil {
		t.Fatal(err)
	}
	got, err = p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.FollowedToolboxImageID != "" || got.FollowedToolboxImageName != "" {
		t.Fatalf("pin retained followed identity: %q / %q", got.FollowedToolboxImageID, got.FollowedToolboxImageName)
	}
}

func TestUpdateInstanceRefusesChangedFollowedToolboxMissingRequiredTool(t *testing.T) {
	ctx := context.Background()
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpdateInstance(ctx, spec.ID, false); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("UpdateInstance error = %v, want missing buildctl refusal", err)
	}
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ToolsImageTag != "v1" || got.RequestID != spec.RequestID {
		t.Fatalf("refused update changed image/request: %s %q", got.ToolsImageTag, got.RequestID)
	}
}

func TestEditWithMissingFollowedToolKeepsCurrentImageUntilSelected(t *testing.T) {
	ctx := role.With(context.Background(), "admin")
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(context.Background(), []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}, {ID: "small-id", Name: "Small", Repository: "repo/small", Tag: "v1", Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Update(ctx, spec.ID, UpdateRequest{Tags: []string{"team:docs"}}, false); err != nil {
		t.Fatalf("unrelated edit was refused: %v", err)
	}
	got, err := p.store.GetByID(context.Background(), spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ToolsImageTag != "v1" || got.FollowedToolboxImageID != "stable-id" || !strings.Contains(followedToolboxImageUpdateReason(*got, []HarnessToolImage{{ID: "stable-id", Repository: "repo/tools", Tag: "v2", Tools: []string{"git"}}}, []CapabilityInfo{{ID: "buildkit", Requires: &CapabilityRequires{Tools: []string{"buildctl"}}}}), "missing buildctl required by buildkit") {
		t.Fatalf("unrelated edit lost current image or missing-tool reason: tag=%q follow=%q", got.ToolsImageTag, got.FollowedToolboxImageID)
	}
	if _, err := p.Update(ctx, spec.ID, UpdateRequest{Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"Developer"}`)}}, false); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("explicitly selecting followed image with missing tool error = %v", err)
	}
	if _, err := p.Update(ctx, spec.ID, UpdateRequest{Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"image":"Small"}`)}}, false); err == nil || !strings.Contains(err.Error(), "needs buildctl") {
		t.Fatalf("explicitly selecting missing-tool image error = %v", err)
	}
}

func TestStopAndStartKeepChangedFollowedToolboxPendingForUpdate(t *testing.T) {
	ctx := context.Background()
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stop(ctx, spec.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := p.Start(ctx, spec.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Stopped || got.ToolsImageTag != "v1" || got.FollowedToolboxImageID != "stable-id" {
		t.Fatalf("start changed pending followed image: stopped=%v tag=%q follow=%q", got.Stopped, got.ToolsImageTag, got.FollowedToolboxImageID)
	}
	if reason := followedToolboxImageUpdateReason(*got, []HarnessToolImage{{ID: "stable-id", Repository: "repo/tools", Tag: "v2"}}, nil); reason == "" {
		t.Fatal("catalog update is no longer available after stop/start")
	}
}

func TestRestartKeepsChangedFollowedToolboxPendingForUpdate(t *testing.T) {
	ctx := context.Background()
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	workload := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: spec.workloadName(), Namespace: spec.Namespace}, Spec: appsv1.StatefulSetSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": spec.workloadName()}}}}
	if _, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Create(ctx, workload, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Restart(ctx, spec.ID); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ToolsImageTag != "v1" || got.FollowedToolboxImageID != "stable-id" {
		t.Fatalf("restart applied catalog image without Update: tag=%q follow=%q", got.ToolsImageTag, got.FollowedToolboxImageID)
	}
	if reason := followedToolboxImageUpdateReason(*got, []HarnessToolImage{{ID: "stable-id", Repository: "repo/tools", Tag: "v2"}}, nil); reason == "" {
		t.Fatal("catalog update is no longer available after restart")
	}
}

func TestFollowedToolboxUpdateRequestSurvivesAgentHiveRestart(t *testing.T) {
	ctx := context.Background()
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	updateCtx, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()
	if _, err := p.UpdateInstance(updateCtx, spec.ID, false); err == nil {
		t.Fatal("UpdateInstance returned before the fake controller handled the request")
	}
	// A restarted AgentHive process opens the same durable store and must see
	// the updated followed image and unhandled request annotation.
	restarted := &Provisioner{k8s: p.k8s, store: p.store, agentSettings: p.agentSettings, cfg: p.cfg}
	cr, err := restarted.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Annotations[requestAnnotation] == "" || cr.Annotations[requestAnnotation] == spec.RequestID || cr.Spec.ToolsImageTag != "v2" {
		t.Fatalf("durable update after restart: request=%q image=%s:%s", cr.Annotations[requestAnnotation], cr.Spec.ToolsImageRepository, cr.Spec.ToolsImageTag)
	}
}

func TestAgentHiveResyncDoesNotApplyChangedFollowedToolboxImage(t *testing.T) {
	ctx := context.Background()
	p, spec := followedToolboxFixture(t, map[string]json.RawMessage{"toolbox": json.RawMessage(`{}`)})
	if _, _, err := p.agentSettings.SetHarnessToolImages(ctx, []HarnessToolImage{{ID: "stable-id", Name: "Developer", Repository: "repo/tools", Tag: "v2", IsDefault: true, Tools: []string{"git"}}}, nil); err != nil {
		t.Fatal(err)
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	created := metav1.Now()
	if err := p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.CreatedAt = &created
		status.Provisioning = false
		status.ObservedRequest = cr.Annotations[requestAnnotation]
		status.ObservedGeneration = cr.Generation
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := (&instanceReconciler{p: p}).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: p.store.namespace, Name: spec.ID}}); err != nil {
		t.Fatalf("resync: %v", err)
	}
	got, err := p.store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ToolsImageTag != "v1" || got.FollowedToolboxImageID != "stable-id" {
		t.Fatalf("AgentHive resync applied catalog image without an Update: tag=%q follow=%q", got.ToolsImageTag, got.FollowedToolboxImageID)
	}
}
