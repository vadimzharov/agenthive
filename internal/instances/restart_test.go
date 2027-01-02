package instances

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/helmutil"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRestartPendingWhenEffectiveProxyDiffersFromAppliedState(t *testing.T) {
	requested := false
	p := &Provisioner{k8s: fake.NewSimpleClientset()}
	p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: "required"})
	spec := StoredSpec{ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", EgressProxy: &requested}
	state := p.computeRestartState(context.Background(), spec)
	if !state.RestartPending || len(state.PendingReasons) != 1 || state.PendingReasons[0] != egressProxySettingChanged {
		t.Fatalf("proxy change should be pending: %+v", state)
	}
	spec.EgressProxyApplied = true
	state = p.computeRestartState(context.Background(), spec)
	if state.RestartPending {
		t.Fatalf("matching applied proxy state should not be pending: %+v", state)
	}
}

func TestProxyNoProxyTemplateChangeIsDetected(t *testing.T) {
	ctx := context.Background()
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "proxy-check", Namespace: "hive-bcdfghjklmnp", EgressProxyApplied: true}
	p := &Provisioner{cfg: ProvisionerConfig{ClusterDomain: "corp.local"}}
	mkClient := func(noProxy string) *fake.Clientset {
		return fake.NewSimpleClientset(&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: spec.workloadName(), Namespace: spec.Namespace},
			Spec:       appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Env: []corev1.EnvVar{{Name: "NO_PROXY", Value: noProxy}}}}}}},
		})
	}
	want := ".corp.local,.svc,127.0.0.1,::1,localhost"
	changed, err := p.proxyNoProxyTemplateChanged(ctx, spec, mkClient(".corp.local,.svc,127.0.0.1,::1"))
	if err != nil || !changed {
		t.Fatalf("changed bypass list = %t, err=%v", changed, err)
	}
	changed, err = p.proxyNoProxyTemplateChanged(ctx, spec, mkClient(want))
	if err != nil || changed {
		t.Fatalf("matching bypass list = %t, err=%v", changed, err)
	}
	p.k8s = mkClient(".corp.local,.svc,127.0.0.1,::1")
	state := p.computeRestartState(ctx, spec)
	if !state.RestartPending || !strings.Contains(strings.Join(state.PendingReasons, "|"), egressProxyNoProxyChanged) {
		t.Fatalf("changed bypass list restart state = %+v", state)
	}
}

func TestProxyNoProxyPresetEditAndDeletionAreDetected(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "proxy-check", Namespace: "hive-bcdfghjklmnp", EgressProxyApplied: true, EgressPresets: []string{"selected"}}
	base := ".corp.local,.svc,127.0.0.1,::1,localhost"
	p := &Provisioner{cfg: ProvisionerConfig{ClusterDomain: "corp.local"}, definitionNS: "defs"}
	check := func(name string, presets ...*v1alpha1.EgressPreset) bool {
		t.Helper()
		objects := make([]runtime.Object, 0, len(presets))
		for _, preset := range presets {
			objects = append(objects, preset)
		}
		p.definitionClient = ctrlfake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objects...).Build()
		client := fake.NewSimpleClientset(&appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: spec.workloadName(), Namespace: spec.Namespace},
			Spec:       appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Env: []corev1.EnvVar{{Name: "NO_PROXY", Value: name}}}}}}},
		})
		changed, err := p.proxyNoProxyTemplateChanged(context.Background(), spec, client)
		if err != nil {
			t.Fatal(err)
		}
		return changed
	}
	preset := func(names ...string) *v1alpha1.EgressPreset {
		return &v1alpha1.EgressPreset{ObjectMeta: metav1.ObjectMeta{Namespace: "defs", Name: "selected"}, Spec: v1alpha1.EgressPresetSpec{Attach: "optional", NoProxy: names}}
	}
	if !check(base, preset("repo.private")) {
		t.Fatal("adding a preset bypass name should mark the template stale")
	}
	if !check(base + ",repo.private") {
		t.Fatal("deleting a preset should mark the old template stale")
	}
	if check(base) {
		t.Fatal("matching preset-derived bypass list should not be stale")
	}
}

func TestProxySwitchRenderFailureLeavesStateAndPoliciesUntouched(t *testing.T) {
	ctx := context.Background()
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	spec := StoredSpec{ID: "proxyfail12345", Name: "proxy-fail", Namespace: "hive-proxyfail12345", AgentType: AgentOpenCode, Mode: "persistent"}
	if err := p.store.Reserve(ctx, spec, "request-old"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Phase = "Running"
		status.WorkloadPhase = "Running"
	}); err != nil {
		t.Fatal(err)
	}
	task, err := p.store.CreateTaskRequest(ctx, spec.ID, TaskRequest{Instructions: "keep running if render fails"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	taskConfig, err := p.k8s.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskRequestName(spec.ID, task.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.store.MarkTaskRunnerStarted(ctx, taskConfig, "pod-uid", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: "required"})
	p.networkPolicyInitialized.Store(true)
	_, err = p.Restart(ctx, spec.ID)
	if err == nil || !strings.Contains(err.Error(), "Helm installer is unavailable") {
		t.Fatalf("restart error = %v, want render failure", err)
	}
	stillRunning, getErr := p.k8s.CoreV1().ConfigMaps(p.store.namespace).Get(ctx, taskConfig.Name, metav1.GetOptions{})
	if getErr != nil {
		t.Fatal(getErr)
	}
	if stillRunning.Labels[taskStateLabel] != "running" {
		t.Fatalf("render failure changed the running task state to %q", stillRunning.Labels[taskStateLabel])
	}
	stored, getErr := p.store.GetByID(context.Background(), spec.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if stored.EgressProxyApplied {
		t.Fatal("render failure changed applied proxy state")
	}
	kube := p.k8s.(*fake.Clientset)
	for _, action := range kube.Actions() {
		if action.GetResource().Resource == "networkpolicies" && action.GetVerb() != "get" && action.GetVerb() != "list" {
			t.Fatalf("render failure changed policies: %#v", action)
		}
	}
}

func TestProxySwitchPolicyFailureRollsBackAppliedStateBeforePodChange(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	p.cfg.AgentHiveCLIImage = AgentHiveCLIImage{Repository: "agenthive", Tag: "sha-test", PullPolicy: "IfNotPresent"}
	installer, err := helmutil.New(&rest.Config{Host: "https://127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	p.helm = installer
	spec := StoredSpec{ID: "proxypolicy1234", Name: "proxy-policy-fail", Namespace: "hive-proxypolicy1234", AgentType: AgentOpenCode, Mode: "persistent"}
	if err := p.store.Reserve(ctx, spec, "request-old"); err != nil {
		t.Fatal(err)
	}
	p.networkPolicySetting.Store(&NetworkPolicySetting{EgressProxyMode: "required"})
	p.networkPolicyInitialized.Store(true)
	kube := p.k8s.(*fake.Clientset)
	failedOnce := false
	kube.PrependReactor("create", "networkpolicies", func(k8stesting.Action) (bool, runtime.Object, error) {
		if !failedOnce {
			failedOnce = true
			cancel()
			return true, nil, fmt.Errorf("policy write failed")
		}
		return false, nil, nil
	})
	err = p.applyEgressProxySwitch(ctx, spec, true)
	if err == nil || !strings.Contains(err.Error(), "applying egress proxy network policies") {
		t.Fatalf("switch error = %v, want policy application failure", err)
	}
	stored, getErr := p.store.GetByID(context.Background(), spec.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if stored.EgressProxyApplied {
		t.Fatal("policy failure left the applied proxy state changed")
	}
	cr, getErr := p.store.GetCR(context.Background(), spec.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if cr.Annotations[requestAnnotation] == "request-old" {
		t.Fatal("rollback did not send a new controller request")
	}
	if _, err := p.k8s.AppsV1().StatefulSets(spec.Namespace).Get(context.Background(), spec.workloadName(), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("policy failure changed the pod template: get StatefulSet error = %v", err)
	}
}

func TestRestartDoesNotReplacePodAfterFailedProxyReconciliation(t *testing.T) {
	ctx := context.Background()
	p := newTestProvisionerWithVersion(t, "v1.31.0")
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "optional"}); err != nil {
		t.Fatal(err)
	}
	spec := StoredSpec{
		ID: "proxyfailed1234", Name: "proxy-failed", Namespace: "hive-proxyfailed1234",
		AgentType: AgentClaude, Mode: "persistent", EgressProxy: boolPtr(true),
		EgressProxyApplied: true,
	}
	if err := p.store.Reserve(ctx, spec, "request-old"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.SaveSpec(ctx, spec, "request-failed"); err != nil {
		t.Fatal(err)
	}
	if err := p.store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.EgressProxyApplied = true
		status.ObservedRequest = "request-failed"
		status.ReconcileError = "chart apply failed"
	}); err != nil {
		t.Fatal(err)
	}
	_, err := p.Restart(ctx, spec.ID)
	if err == nil || !strings.Contains(err.Error(), "waiting for the last proxy reconciliation") {
		t.Fatalf("Restart error = %v, want failed proxy reconciliation", err)
	}
	for _, action := range p.k8s.(*fake.Clientset).Actions() {
		if action.GetResource().Resource == "pods" && action.GetVerb() == "delete" {
			t.Fatalf("Restart replaced a pod after failed proxy reconciliation: %#v", action)
		}
	}
}

func TestComputeRestartState(t *testing.T) {
	const ns = "ah-test"
	started := time.Date(2026, 11, 15, 4, 9, 0, 0, time.UTC)
	spec := StoredSpec{Name: ns, Namespace: ns, WorkloadName: "claude-01", AgentType: AgentClaude}
	sel := map[string]string{"app": "claude-01"}

	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 1},
		Spec: appsv1.StatefulSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: sel},
			Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name: "agent",
					EnvFrom: []corev1.EnvFromSource{
						{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "claude-01-server-auth"}}},
						{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: ns + "-env"}}},
					},
					VolumeMounts: []corev1.VolumeMount{{Name: "ssh-secret"}},
				}},
				Volumes: []corev1.Volume{{
					Name:         "ssh-secret",
					VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: ns + "-ssh"}},
				}},
			}},
		},
		Status: appsv1.StatefulSetStatus{ObservedGeneration: 1, UpdatedReplicas: 1, CurrentRevision: "r1", UpdateRevision: "r1"},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01-0", Namespace: ns, Labels: sel},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "agent",
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(started)}},
		}}},
	}
	secret := func(name string, written time.Time) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: ns,
			CreationTimestamp: metav1.NewTime(started.Add(-time.Hour)),
			ManagedFields:     []metav1.ManagedFieldsEntry{{Manager: "agenthive", Time: &metav1.Time{Time: written}}},
		}}
	}

	// Server-auth written in the same second the container started (Create)
	// is not pending; env rewritten later is; ssh untouched is not.
	client := fake.NewSimpleClientset(sts, pod,
		secret("claude-01-server-auth", started),
		secret(ns+"-env", started.Add(12*time.Hour)),
		secret(ns+"-ssh", started.Add(-time.Minute)),
	)
	p := &Provisioner{k8s: client}
	state := p.computeRestartState(context.Background(), spec)
	if !state.RestartPending || state.Restarting {
		t.Fatalf("want pending, not restarting: %+v", state)
	}
	if len(state.PendingReasons) != 1 || state.PendingReasons[0] != "Env credentials changed" {
		t.Fatalf("unexpected reasons: %v", state.PendingReasons)
	}

	// Container restarted after the change: no longer pending.
	pod.Status.ContainerStatuses[0].State.Running.StartedAt = metav1.NewTime(started.Add(13 * time.Hour))
	if _, err := client.CoreV1().Pods(ns).UpdateStatus(context.Background(), pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if state := p.computeRestartState(context.Background(), spec); state.RestartPending {
		t.Fatalf("want not pending after restart: %+v", state)
	}

	if state := p.computeRestartState(context.Background(), StoredSpec{Name: ns, Namespace: ns, Mode: "task"}); state.RestartPending || state.Restarting {
		t.Fatalf("task mode should never be pending: %+v", state)
	}
}

func TestOnDeleteRevisionMismatch(t *testing.T) {
	// OnDelete StatefulSet with a pod whose hash != updateRevision →
	// pending with "Agent pod configuration changed", not restarting.
	const ns = "ah-ondelete"
	spec := StoredSpec{Name: ns, Namespace: ns, WorkloadName: "claude-01", AgentType: AgentClaude}
	sel := map[string]string{"app": "claude-01"}

	onDelete := appsv1.OnDeleteStatefulSetStrategyType
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 2},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: onDelete},
			Selector:       &metav1.LabelSelector{MatchLabels: sel},
			Template:       corev1.PodTemplateSpec{},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 2, UpdatedReplicas: 0,
			CurrentRevision: "r-old", UpdateRevision: "r-new",
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "claude-01-0", Namespace: ns,
			Labels: map[string]string{"app": "claude-01", controllerRevisionHashLabel: "r-old"},
		},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
			}},
		},
	}

	client := fake.NewSimpleClientset(sts, pod)
	p := &Provisioner{k8s: client}
	state := p.computeRestartState(context.Background(), spec)
	if !state.RestartPending {
		t.Fatalf("want pending: %+v", state)
	}
	if state.Restarting {
		t.Fatalf("want not restarting: %+v", state)
	}
	found := false
	for _, r := range state.PendingReasons {
		if r == podConfigChanged {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("missing %q in reasons: %v", podConfigChanged, state.PendingReasons)
	}
}

func TestOnDeleteObservedGenBehind(t *testing.T) {
	// OnDelete StatefulSet with observedGeneration < generation →
	// pending, not restarting. Controller hasn't processed the new spec.
	const ns = "ah-obs"
	spec := StoredSpec{Name: ns, Namespace: ns, WorkloadName: "claude-01", AgentType: AgentClaude}
	sel := map[string]string{"app": "claude-01"}

	onDelete := appsv1.OnDeleteStatefulSetStrategyType
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 2},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: onDelete},
			Selector:       &metav1.LabelSelector{MatchLabels: sel},
			Template:       corev1.PodTemplateSpec{},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 1, // behind generation 2
			CurrentRevision:    "r1", UpdateRevision: "r1",
			UpdatedReplicas: 0,
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01-0", Namespace: ns, Labels: sel},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
			}},
		},
	}
	pod.Labels[controllerRevisionHashLabel] = "r1"

	client := fake.NewSimpleClientset(sts, pod)
	p := &Provisioner{k8s: client}
	state := p.computeRestartState(context.Background(), spec)
	if !state.RestartPending {
		t.Fatalf("want pending: %+v", state)
	}
	if state.Restarting {
		t.Fatalf("want not restarting: %+v", state)
	}
}

func TestOnDeletePodTerminating(t *testing.T) {
	// OnDelete StatefulSet with pod DeletionTimestamp → restarting.
	const ns = "ah-term"
	spec := StoredSpec{Name: ns, Namespace: ns, WorkloadName: "claude-01", AgentType: AgentClaude}
	sel := map[string]string{"app": "claude-01"}

	onDelete := appsv1.OnDeleteStatefulSetStrategyType
	now := metav1.Now()
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 2},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: onDelete},
			Selector:       &metav1.LabelSelector{MatchLabels: sel},
			Template:       corev1.PodTemplateSpec{},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 2,
			CurrentRevision:    "r-new", UpdateRevision: "r-new",
			UpdatedReplicas: 0,
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "claude-01-0", Namespace: ns, Labels: sel,
			DeletionTimestamp: &now,
		},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
			}},
		},
	}
	pod.Labels[controllerRevisionHashLabel] = "r-new"

	client := fake.NewSimpleClientset(sts, pod)
	p := &Provisioner{k8s: client}
	state := p.computeRestartState(context.Background(), spec)
	if !state.Restarting {
		t.Fatalf("want restarting: %+v", state)
	}
	if state.RestartPending {
		t.Fatalf("want not pending: %+v", state)
	}
}

func TestOnDeleteUpdatedReplicasZeroNotRestarting(t *testing.T) {
	// OnDelete StatefulSet with updatedReplicas=0 and a stale Ready pod
	// should NOT be restarting (regression guard for old UpdatedReplicas < replicas rule).
	const ns = "ah-upd0"
	spec := StoredSpec{Name: ns, Namespace: ns, WorkloadName: "claude-01", AgentType: AgentClaude}
	sel := map[string]string{"app": "claude-01"}

	onDelete := appsv1.OnDeleteStatefulSetStrategyType
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 2},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: onDelete},
			Selector:       &metav1.LabelSelector{MatchLabels: sel},
			Template:       corev1.PodTemplateSpec{},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 2,
			CurrentRevision:    "r-old", UpdateRevision: "r-new",
			UpdatedReplicas: 0, // would trigger old statefulSetRollingOut
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01-0", Namespace: ns, Labels: sel},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
			}},
		},
	}
	pod.Labels[controllerRevisionHashLabel] = "r-old"

	client := fake.NewSimpleClientset(sts, pod)
	p := &Provisioner{k8s: client}
	state := p.computeRestartState(context.Background(), spec)
	if !state.RestartPending {
		t.Fatalf("want pending: %+v", state)
	}
	if state.Restarting {
		t.Fatalf("want not restarting (updatedReplicas=0 shouldn't trigger it): %+v", state)
	}
}

func TestOnDeleteRestartDeletesPod(t *testing.T) {
	restartOnDeleteWithProxySwitch(t, false)
}

func TestOnDeleteRestartTurnsProxyOff(t *testing.T) {
	restartOnDeleteWithProxySwitch(t, true)
}

func restartOnDeleteWithProxySwitch(t *testing.T, appliedProxy bool) {
	t.Helper()
	// Restart() on an OnDelete StatefulSet should delete the pod, not
	// patch the StatefulSet annotation.
	const ns = "ah-restart"
	proxyPreference := !appliedProxy
	spec := StoredSpec{
		Name:               ns,
		ID:                 "testid01",
		Namespace:          ns,
		WorkloadName:       "claude-01",
		AgentType:          AgentClaude,
		Mode:               "persistent",
		EgressProxy:        &proxyPreference,
		EgressProxyApplied: appliedProxy,
		StatusPhase:        "Running",
	}
	sel := map[string]string{"app": "claude-01"}

	onDelete := appsv1.OnDeleteStatefulSetStrategyType
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 2},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: onDelete},
			Selector:       &metav1.LabelSelector{MatchLabels: sel},
			Template:       corev1.PodTemplateSpec{},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 2,
			CurrentRevision:    "r-old", UpdateRevision: "r-new",
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01-0", Namespace: ns, Labels: map[string]string{
			"app": "claude-01", controllerRevisionHashLabel: "r-old",
		}},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
			}},
		},
	}

	client := fake.NewSimpleClientset(sts, pod)
	store := NewStore(client, newFakeDynamic(), "agenthive")
	ctx := context.Background()

	p := &Provisioner{k8s: client, store: store}
	p.agentSettings = NewAgentSettingsStore(client, "agenthive")
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "optional"}); err != nil {
		t.Fatal(err)
	}
	p.agentSettings.SetDefaultRuntimeImage("example.com/agent-runtime", "test")
	p.agentSettings.SetDefaultToolsImage("example.com/agent-tools", "test")
	p.cfg.AgentHiveCLIImage = AgentHiveCLIImage{Repository: "example.com/agenthive", Tag: "test", PullPolicy: "IfNotPresent"}
	installer, err := helmutil.New(&rest.Config{Host: "https://127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	p.helm = installer
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
		status.Phase = "Running"
		status.WorkloadPhase = "Running"
	}); err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateTaskRequest(ctx, spec.ID, TaskRequest{Instructions: "in-progress task"}, "local:alice")
	if err != nil {
		t.Fatal(err)
	}
	taskConfig, err := client.CoreV1().ConfigMaps(store.namespace).Get(ctx, taskRequestName(spec.ID, task.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkTaskRunnerStarted(ctx, taskConfig, "pod-uid", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	initialCR, err := store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	initialRequestID := initialCR.Annotations[requestAnnotation]

	// Stands in for the controller, which confirms the request. The fake client
	// doesn't check resource versions, so another status write can overwrite the
	// confirmation: repeat it, as the controller would.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	confirmed := make(chan struct{})
	defer func() { cancel(); <-confirmed }()
	go func() {
		defer close(confirmed)
		for ctx.Err() == nil {
			time.Sleep(5 * time.Millisecond)
			cr, getErr := store.GetCR(ctx, spec.ID)
			if getErr != nil {
				continue
			}
			requestID := cr.Annotations[requestAnnotation]
			if requestID == initialRequestID || cr.Status.ObservedRequest == requestID {
				continue
			}
			release, lockErr := p.lockAgentTaskState(ctx, spec.ID)
			if lockErr != nil {
				return
			}
			_ = store.UpdateStatus(ctx, spec.ID, func(status *v1alpha1.AgentInstanceStatus) {
				status.ObservedRequest = requestID
			})
			release()
		}
	}()
	_, err = p.Restart(ctx, spec.ID)
	if err != nil {
		t.Fatalf("Restart: %v", err)
	}

	// Pod should be deleted (NotFound from Get).
	_, err = client.CoreV1().Pods(ns).Get(ctx, "claude-01-0", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("pod should be deleted, got: %v", err)
	}
	updated, err := store.GetByID(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.EgressProxyApplied != !appliedProxy {
		t.Fatalf("Restart applied proxy state = %t, want %t", updated.EgressProxyApplied, !appliedProxy)
	}

	// No patch on StatefulSet.
	for _, a := range client.Actions() {
		if a.GetVerb() == "patch" && a.GetResource().Resource == "statefulsets" {
			t.Fatal("StatefulSet should not be patched for OnDelete restart")
		}
	}

	// Delete should have no GracePeriodSeconds override.
	for _, a := range client.Actions() {
		if a.GetVerb() == "delete" && a.GetResource().Resource == "pods" {
			da := a.(k8stesting.DeleteAction)
			if da.GetDeleteOptions().GracePeriodSeconds != nil {
				t.Fatal("pod delete should not override GracePeriodSeconds")
			}
		}
	}
}

func TestOnDeleteRestartNothingPending(t *testing.T) {
	// Restart on an idle OnDelete StatefulSet (nothing pending) must
	// still delete the pod — not just patch the annotation.
	const ns = "ah-idle"
	spec := StoredSpec{
		Name:         ns,
		ID:           "testid01",
		Namespace:    ns,
		WorkloadName: "claude-01",
		AgentType:    AgentClaude,
		Mode:         "persistent",
	}
	sel := map[string]string{"app": "claude-01"}
	onDelete := appsv1.OnDeleteStatefulSetStrategyType

	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 1},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: onDelete},
			Selector:       &metav1.LabelSelector{MatchLabels: sel},
			Template:       corev1.PodTemplateSpec{},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 1,
			CurrentRevision:    "r1", UpdateRevision: "r1",
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01-0", Namespace: ns, Labels: map[string]string{
			"app": "claude-01", controllerRevisionHashLabel: "r1",
		}},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
			}},
		},
	}

	client := fake.NewSimpleClientset(sts, pod)
	store := NewStore(client, newFakeDynamic(), "agenthive")
	ctx := context.Background()

	p := &Provisioner{k8s: client, store: store}
	p.agentSettings = NewAgentSettingsStore(client, "agenthive")
	if err := p.agentSettings.SetNetworkPolicySetting(ctx, NetworkPolicySetting{Mode: "open", AgentEgress: "open", EgressProxyMode: "off"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatal(err)
	}

	_, err := p.Restart(ctx, spec.ID)
	if err != nil {
		t.Fatalf("Restart: %v", err)
	}

	// Pod should be deleted.
	_, err = client.CoreV1().Pods(ns).Get(ctx, "claude-01-0", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatalf("pod should be deleted, got: %v", err)
	}

	// No patch on StatefulSet.
	for _, a := range client.Actions() {
		if a.GetVerb() == "patch" && a.GetResource().Resource == "statefulsets" {
			t.Fatal("StatefulSet should not be patched for OnDelete restart")
		}
	}
}

func TestWaitForStatefulSetGenerationSkip(t *testing.T) {
	// Task-mode spec returns immediately; NotFound StatefulSet also
	// returns immediately.
	p := &Provisioner{k8s: fake.NewSimpleClientset()}

	// Task mode: should return instantly.
	start := time.Now()
	p.waitForStatefulSetGeneration(context.Background(), StoredSpec{Name: "ns", Namespace: "ns", Mode: "task"})
	if d := time.Since(start); d > time.Second {
		t.Fatalf("task mode should return instantly, took %v", d)
	}

	// NotFound: should return instantly.
	start = time.Now()
	p.waitForStatefulSetGeneration(context.Background(), StoredSpec{Name: "ns", Namespace: "ns", Mode: "persistent"})
	if d := time.Since(start); d > time.Second {
		t.Fatalf("NotFound should return instantly, took %v", d)
	}
}

func TestPendingReasonWorkloadSuffix(t *testing.T) {
	spec := StoredSpec{Name: "ah-x", Namespace: "ah-x", WorkloadName: "claude-01"}
	got := pendingReason(objectRef{"Secret", "ah-x-docker-config"}, spec, "ah-x-buildkitd")
	if got != "Registry credentials changed (buildkitd)" {
		t.Fatalf("got %q", got)
	}
	if got := pendingReason(objectRef{"ConfigMap", "ah-x-skill-registry"}, spec, "claude-01"); got != "Skill registry changed" {
		t.Fatalf("got %q", got)
	}
	if got := pendingReason(objectRef{"ConfigMap", "ah-x-agent-files"}, spec, "claude-01"); got != "agent files changed" {
		t.Fatalf("got %q", got)
	}
}

func TestSecretDataEqual(t *testing.T) {
	have := map[string][]byte{"A": []byte("1"), "B": []byte("2")}
	if !secretDataEqual(have, map[string]string{"A": "1", "B": "2"}) {
		t.Fatal("equal data reported different")
	}
	for _, want := range []map[string]string{{"A": "1"}, {"A": "1", "B": "3"}, {"A": "1", "C": "2"}} {
		if secretDataEqual(have, want) {
			t.Fatalf("different data reported equal: %v", want)
		}
	}
}
