package instances

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/credentials"
)

func crObj(gen int64, ann map[string]string, deleting bool, finalizers ...string) *v1alpha1.AgentInstance {
	cr := &v1alpha1.AgentInstance{ObjectMeta: metav1.ObjectMeta{Name: "bcdfghjklmnp", Generation: gen, Annotations: ann, Finalizers: finalizers}}
	if deleting {
		now := metav1.Now()
		cr.DeletionTimestamp = &now
	}
	return cr
}

// Status writes (the controller's own) must not re-trigger it, or a
// failing attempt would retry in a hot loop instead of backing off.
func TestWorkChangedPredicate(t *testing.T) {
	pred := workChanged()
	base := crObj(1, map[string]string{requestAnnotation: "a"}, false, teardownFinalizer)
	statusOnly := base.DeepCopy()
	statusOnly.Status.ReconcileError = "boom"
	cases := []struct {
		name string
		new  *v1alpha1.AgentInstance
		want bool
	}{
		{"status only", statusOnly, false},
		{"spec (generation)", crObj(2, map[string]string{requestAnnotation: "a"}, false, teardownFinalizer), true},
		{"new request", crObj(1, map[string]string{requestAnnotation: "b"}, false, teardownFinalizer), true},
		{"deletion", crObj(1, map[string]string{requestAnnotation: "a"}, true, teardownFinalizer), true},
		{"finalizer removed", crObj(1, map[string]string{requestAnnotation: "a"}, false), true},
	}
	for _, c := range cases {
		if got := pred.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: c.new}); got != c.want {
			t.Errorf("%s: predicate = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTaskWorkChangedPredicate(t *testing.T) {
	pred := taskWorkChanged()
	base := crObj(1, map[string]string{requestAnnotation: "a"}, false, teardownFinalizer)
	nudge := base.DeepCopy()
	nudge.Annotations[taskNudgeAnnotation] = "next"
	changedSpec := base.DeepCopy()
	changedSpec.Generation++
	if !pred.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: nudge}) {
		t.Fatal("task nudge did not trigger agentrun")
	}
	if pred.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: changedSpec}) {
		t.Fatal("spec update should not directly trigger agentrun")
	}
	ready := base.DeepCopy()
	now := metav1.Now()
	ready.Status.CreatedAt = &now
	ready.Status.ObservedRequest = ready.Annotations[requestAnnotation]
	ready.Status.ObservedGeneration = ready.Generation
	if !pred.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: ready}) {
		t.Fatal("transition to runnable did not trigger agentrun")
	}
}

func TestTasksMayRunOnlyAfterApply(t *testing.T) {
	cr := crObj(2, map[string]string{requestAnnotation: "req"}, false, teardownFinalizer)
	now := metav1.Now()
	cr.Status.CreatedAt = &now
	cr.Status.ObservedRequest = "req"
	cr.Status.ObservedGeneration = 2
	if !tasksMayRun(cr) {
		t.Fatal("applied instance should allow task handling")
	}
	cases := []struct {
		name string
		edit func(*v1alpha1.AgentInstance)
	}{
		{"deleting", func(c *v1alpha1.AgentInstance) { c.DeletionTimestamp = &now }},
		{"stopped", func(c *v1alpha1.AgentInstance) { c.Spec.Stopped = true }},
		{"restore hold", func(c *v1alpha1.AgentInstance) { c.Annotations[backup.HoldAnnotation] = backup.HoldPending }},
		{"restored without finalizer", func(c *v1alpha1.AgentInstance) { c.Finalizers = nil }},
		{"not initialized", func(c *v1alpha1.AgentInstance) { c.Status.CreatedAt = nil }},
		{"provisioning", func(c *v1alpha1.AgentInstance) { c.Status.Provisioning = true }},
		{"request pending", func(c *v1alpha1.AgentInstance) { c.Annotations[requestAnnotation] = "next" }},
		{"generation pending", func(c *v1alpha1.AgentInstance) { c.Generation++ }},
		{"failed apply", func(c *v1alpha1.AgentInstance) { c.Status.ReconcileError = "failed" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copy := cr.DeepCopy()
			tc.edit(copy)
			if tasksMayRun(copy) {
				t.Fatal("task handling allowed before apply completed")
			}
		})
	}
}

func TestTaskReadinessRequeuePolicy(t *testing.T) {
	cr := crObj(2, map[string]string{requestAnnotation: "req"}, false, teardownFinalizer)
	now := metav1.Now()
	cr.Status.CreatedAt = &now
	cr.Status.ObservedRequest = "req"
	cr.Status.ObservedGeneration = 2
	cases := []struct {
		name string
		edit func(*v1alpha1.AgentInstance)
		want bool
	}{
		{"creating", func(c *v1alpha1.AgentInstance) { c.Status.CreatedAt = nil }, true},
		{"unapplied edit", func(c *v1alpha1.AgentInstance) { c.Generation++ }, true},
		{"stopped", func(c *v1alpha1.AgentInstance) { c.Spec.Stopped = true; c.Generation++ }, false},
		{"deleting", func(c *v1alpha1.AgentInstance) { c.DeletionTimestamp = &now }, false},
		{"restore hold", func(c *v1alpha1.AgentInstance) { c.Annotations[backup.HoldAnnotation] = backup.HoldPending }, false},
		{"failed apply", func(c *v1alpha1.AgentInstance) { c.Status.ReconcileError = "failed" }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copy := cr.DeepCopy()
			tc.edit(copy)
			if got := tasksMayRetryReadiness(copy); got != tc.want {
				t.Fatalf("readiness retry = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestControllersYieldWhenAgentTaskLockIsBusy(t *testing.T) {
	store, ctx, id := runningTaskStore(t)
	p := &Provisioner{store: store}
	release, ok := p.tryAgentReconcileLock(id)
	if !ok {
		t.Fatal("could not acquire test lock")
	}
	defer release()
	req := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: store.namespace, Name: id}}
	for name, run := range map[string]func() (reconcile.Result, error){
		"agentinstance": func() (reconcile.Result, error) { return (&instanceReconciler{p: p}).Reconcile(ctx, req) },
		"agentrun":      func() (reconcile.Result, error) { return (&agentRunReconciler{p: p}).Reconcile(ctx, req) },
	} {
		result, err := run()
		if err != nil || result.RequeueAfter != taskTransitionRequeue {
			t.Errorf("%s result = %+v, err=%v; want quick requeue without waiting", name, result, err)
		}
	}
}

func TestCloneHookStatus(t *testing.T) {
	const ns = "hive-clone-status"
	now := time.Now()
	started := metav1.NewTime(now.Add(-70 * time.Second))
	tests := []struct {
		name   string
		status corev1.PodStatus
		want   string
	}{
		{
			name: "unbound volume",
			status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{
				Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
				Message: "0/1 nodes are available: pod has unbound immediate PersistentVolumeClaims",
			}}},
			want: "pending: waiting for volumes (unbound PersistentVolumeClaims)",
		},
		{
			name: "running duration uses container start",
			status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}},
			}}},
			want: "running for 1m10s (git clone still running)",
		},
		{
			name: "clone timeout",
			status: corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					ExitCode: 1, Message: "0 failed git clone timed out after 10m",
				}},
			}}},
			want: "git clone timed out after 10m",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
				Name: "clone-pod", Namespace: ns,
				CreationTimestamp: metav1.NewTime(now.Add(-time.Hour)),
				Labels:            map[string]string{"job-name": ns + "-clone-repo"},
			}, Status: tt.status}
			client := fake.NewSimpleClientset(pod)
			p := &Provisioner{k8s: client}
			got := p.cloneHookStatus(context.Background(), StoredSpec{Namespace: ns, WorkloadName: ns})
			if !strings.Contains(got, tt.want) {
				t.Fatalf("cloneHookStatus() = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestClonePodDetail(t *testing.T) {
	now := time.Now()
	started := metav1.NewTime(now.Add(-70 * time.Second))
	tests := []struct {
		name   string
		status corev1.PodStatus
		want   string
	}{
		{
			name: "unbound volume",
			status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{
				Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
				Message: "0/1 nodes are available: pod has unbound immediate PersistentVolumeClaims",
			}}},
			want: "pending: waiting for volumes (unbound PersistentVolumeClaims)",
		},
		{
			name: "pulling images",
			status: corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}},
			}}},
			want: "ContainerCreating",
		},
		{
			name: "image pull backoff",
			status: corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", Image: "example/agent-tools:v1", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
			}}},
			want: "ImagePullBackOff (example/agent-tools:v1)",
		},
		{
			name: "running duration uses container start",
			status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}},
			}}},
			want: "running for 1m10s (git clone still running)",
		},
		{
			name: "running duration falls back to pod start time",
			status: corev1.PodStatus{Phase: corev1.PodRunning, StartTime: &started, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
			}}},
			want: "running for 1m10s (git clone still running)",
		},
		{
			name: "clone timeout",
			status: corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					ExitCode: 1, Message: "0 failed git clone timed out after 10m",
				}},
			}}},
			want: "git clone timed out after 10m",
		},
		{
			name: "clone generic failure",
			status: corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					ExitCode: 128, Message: "fatal: repository not found",
				}},
			}}},
			want: "failed (exit 128)",
		},
		{
			name: "clone success not shown as failed",
			status: corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					ExitCode: 0, Message: "clone complete",
				}},
			}}},
			want: "Succeeded",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := &corev1.Pod{Status: tt.status}
			got := clonePodDetail(pod)
			if !strings.Contains(got, tt.want) {
				t.Fatalf("clonePodDetail() = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func newReconcileTestProvisioner(t *testing.T) (*Provisioner, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	settings := NewAgentSettingsStore(client, storeTestNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	// helm is nil: any test that reaches a Helm call panics, which is how
	// these tests prove a path never runs Helm.
	return &Provisioner{k8s: client, store: store, agentSettings: settings, cfg: DefaultConfig()}, client
}

func TestApplyCredentialsDeletesDetachedSecrets(t *testing.T) {
	ctx := context.Background()
	namespace := "hive-bcdfghjklmnp"
	release := namespace
	secrets := []*corev1.Secret{
		{ObjectMeta: metav1.ObjectMeta{Name: sshSecretName(release), Namespace: namespace}},
		{ObjectMeta: metav1.ObjectMeta{Name: envSecretName(release), Namespace: namespace}},
		{ObjectMeta: metav1.ObjectMeta{Name: dockerConfigSecretName(release), Namespace: namespace}},
	}
	client := fake.NewSimpleClientset(secrets[0], secrets[1], secrets[2])
	p := &Provisioner{k8s: client}
	spec := StoredSpec{Name: "agent", Namespace: namespace, WorkloadName: release}

	if err := p.applyCredentials(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for _, secret := range secrets {
		if _, err := client.CoreV1().Secrets(namespace).Get(ctx, secret.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Errorf("Secret %q still exists or returned unexpected error: %v", secret.Name, err)
		}
	}
}

func TestApplyCredentialsDropsPlatformManagedEnv(t *testing.T) {
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	client := fake.NewSimpleClientset()
	reader := &testCredentialReader{env: map[string]string{"AGENTHIVE_AGENT_NAME": "must-not-win", "CUSTOM_TOKEN": "value"}}
	p := &Provisioner{k8s: client, creds: reader}
	spec := StoredSpec{Name: "agent", ID: "bcdfghjklmnp", Namespace: ns, WorkloadName: ns, EnvCredentialIDs: []string{"credential"}}
	if err := p.applyCredentials(ctx, spec); err != nil {
		t.Fatal(err)
	}
	secret, err := client.CoreV1().Secrets(ns).Get(ctx, envSecretName(ns), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := secret.Data["AGENTHIVE_AGENT_NAME"]; ok {
		t.Fatal("platform-managed credential key was written")
	}
	if string(secret.Data["CUSTOM_TOKEN"]) != "value" {
		t.Fatal("ordinary credential key was not preserved")
	}
}

func TestApplyCredentialsWritesEmptyFileSecretOnDetach(t *testing.T) {
	ctx := context.Background()
	ns := "hive-bcdfghjklmnp"
	release := ns
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client, creds: &testCredentialReader{files: []credentials.FileMaterial{{ID: "f1", FileName: "kubeconfig.yaml", Content: []byte("secret")}}}}
	spec := StoredSpec{Name: "agent", Namespace: ns, WorkloadName: release, FileCredentialIDs: []string{"f1"}}
	if err := p.applyCredentials(ctx, spec); err != nil {
		t.Fatal(err)
	}
	sec, err := client.CoreV1().Secrets(ns).Get(ctx, fileSecretName(release), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(sec.Data["kubeconfig.yaml"]) != "secret" {
		t.Fatalf("file Secret data not applied")
	}
	spec.FileCredentialIDs = nil
	if err := p.applyCredentials(ctx, spec); err != nil {
		t.Fatal(err)
	}
	sec, err = client.CoreV1().Secrets(ns).Get(ctx, fileSecretName(release), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sec.Data) != 0 {
		t.Fatalf("detached file Secret retains keys: %v", sec.Data)
	}
}

type selectiveFileReader struct{ calls, failAt int }

func (r *selectiveFileReader) SSHMaterial(context.Context, string) (map[string]string, error) {
	return nil, nil
}
func (r *selectiveFileReader) EnvMaterial(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (r *selectiveFileReader) MergedDockerConfigJSON(context.Context, []string) (string, error) {
	return "", nil
}
func (r *selectiveFileReader) FileMaterials(_ context.Context, ids []string) ([]credentials.FileMaterial, error) {
	r.calls++
	if r.calls == r.failAt {
		return nil, fmt.Errorf("synthetic write source failure")
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return []credentials.FileMaterial{{ID: ids[0], FileName: "config.yaml", Content: []byte("bytes")}}, nil
}

type fileMetadataReader struct {
	*selectiveFileReader
	metadata []CredentialMetadata
}

func (r *fileMetadataReader) CredentialMetadataList(context.Context) ([]CredentialMetadata, error) {
	return r.metadata, nil
}

func TestFileEnvVarChangesRenderedAgentEnv(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	reader := &fileMetadataReader{selectiveFileReader: &selectiveFileReader{}, metadata: []CredentialMetadata{{ID: "f1", Name: "kube", Kind: "file", FileName: "config.yaml", EnvVar: "KUBECONFIG"}}}
	p.creds = reader
	spec := StoredSpec{ID: "bcdfghjklmnp", Name: "agent", Namespace: "hive-bcdfghjklmnp", FileCredentialIDs: []string{"f1"}, AgentType: AgentOpenCode}
	inputs := renderInputs{harness: HarnessCapabilityImages{}, runtimeImage: RuntimeImage{Repository: "example.com/agent-runtime", Tag: "v1"}}
	values, err := p.buildValues(context.Background(), spec, inputs, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	readEnv := func() string {
		for _, v := range values["customEnv"].([]map[string]string) {
			if v["name"] == "KUBECONFIG" {
				return v["value"]
			}
		}
		return ""
	}
	if got := readEnv(); got != "/etc/agenthive/files/config.yaml" {
		t.Fatalf("file env path=%q", got)
	}
	reader.metadata[0].FileName = "new-name.yaml"
	reader.metadata[0].UpdatedAt = time.Now()
	values, err = p.buildValues(context.Background(), spec, inputs, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readEnv(); got != "/etc/agenthive/files/new-name.yaml" {
		t.Fatalf("renamed file env path=%q", got)
	}
}

func TestSyncFileCredentialZeroOneManyAndPartialFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		instances  int
		failAt     int
		wantFailed []string
	}{{"zero", 0, 0, nil}, {"one", 1, 0, nil}, {"many partial", 3, 2, []string{"i184-agent-2"}}} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newReconcileTestProvisioner(t)
			reader := &selectiveFileReader{failAt: tc.failAt}
			p.creds = reader
			ids := []string{"bcdfghjklmnp", "qrstvwxz2456", "bcdfghjklmn2"}
			for i := 1; i <= tc.instances; i++ {
				name := fmt.Sprintf("i184-agent-%d", i)
				spec := StoredSpec{ID: ids[i-1], Name: name, Namespace: "hive-" + fmt.Sprint(i), WorkloadName: "agent-" + fmt.Sprint(i), Mode: "task", FileCredentialIDs: []string{"credential-id"}}
				createTestCR(t, p, spec, 1, "request")
			}
			failed := p.SyncFileCredential(context.Background(), "credential-id", false)
			if !reflect.DeepEqual(failed, tc.wantFailed) {
				t.Fatalf("failed=%v want %v", failed, tc.wantFailed)
			}
			if tc.instances > 0 {
				first, err := p.k8s.CoreV1().Secrets("hive-1").Get(context.Background(), fileSecretName("hive-1"), metav1.GetOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if tc.failAt != 1 && string(first.Data["config.yaml"]) != "bytes" {
					t.Fatalf("first file Secret not propagated")
				}
			}
		})
	}
}

// TestApplyCredentialsDockerConfigBuildNamespace verifies the docker-config
// Secret is written to both the instance namespace and the build namespace
// when buildkit is enabled, and only to the instance namespace when it's off.
func TestApplyCredentialsDockerConfigBuildNamespace(t *testing.T) {
	ctx := context.Background()
	namespace := "hive-bcdfghjklmnp"
	buildNS := namespace + "-build"
	release := namespace
	name := dockerConfigSecretName(release)

	t.Run("buildkit off only writes to instance namespace", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		p := &Provisioner{k8s: client, creds: &testCredentialReader{dockerConfig: `{"auths":{}}`}}
		spec := StoredSpec{
			Name:                        "agent",
			Namespace:                   namespace,
			WorkloadName:                release,
			BuildkitEnabled:             false,
			DockerConfigCredentialIDs:   []string{"reg-1"},
			DockerConfigCredentialNames: []string{},
		}
		if err := p.applyCredentials(ctx, spec); err != nil {
			t.Fatal(err)
		}
		// Should exist in instance namespace
		sec, err := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("docker-config not found in instance namespace: %v", err)
		}
		if sec.Type != corev1.SecretTypeDockerConfigJson {
			t.Errorf("secret type = %v, want %v", sec.Type, corev1.SecretTypeDockerConfigJson)
		}
		// Should NOT exist in build namespace
		if _, err := client.CoreV1().Secrets(buildNS).Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Error("docker-config should not exist in build namespace when buildkit is off")
		}
	})

	t.Run("buildkit on writes to both namespaces", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		p := &Provisioner{k8s: client, creds: &testCredentialReader{dockerConfig: `{"auths":{}}`}}
		spec := StoredSpec{
			Name:                        "agent",
			Namespace:                   namespace,
			WorkloadName:                release,
			BuildkitEnabled:             true,
			DockerConfigCredentialIDs:   []string{"reg-1"},
			DockerConfigCredentialNames: []string{},
		}
		if err := p.applyCredentials(ctx, spec); err != nil {
			t.Fatal(err)
		}
		// Should exist in instance namespace
		sec, err := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("docker-config not found in instance namespace: %v", err)
		}
		if sec.Type != corev1.SecretTypeDockerConfigJson {
			t.Errorf("secret type = %v, want %v", sec.Type, corev1.SecretTypeDockerConfigJson)
		}
		// Should also exist in build namespace
		sec2, err := client.CoreV1().Secrets(buildNS).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("docker-config not found in build namespace: %v", err)
		}
		if sec2.Type != corev1.SecretTypeDockerConfigJson {
			t.Errorf("build namespace secret type = %v, want %v", sec2.Type, corev1.SecretTypeDockerConfigJson)
		}
	})

	t.Run("buildkit on deletes from both on detach", func(t *testing.T) {
		// Pre-create secrets in both namespaces
		secrets := []*corev1.Secret{
			{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}},
			{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: buildNS}},
		}
		client := fake.NewSimpleClientset(secrets[0], secrets[1])
		p := &Provisioner{k8s: client}
		spec := StoredSpec{
			Name:            "agent",
			Namespace:       namespace,
			WorkloadName:    release,
			BuildkitEnabled: true,
		}
		if err := p.applyCredentials(ctx, spec); err != nil {
			t.Fatal(err)
		}
		// Should be deleted from instance namespace
		if _, err := client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Error("docker-config should be deleted from instance namespace")
		}
		// Should be deleted from build namespace
		if _, err := client.CoreV1().Secrets(buildNS).Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Error("docker-config should be deleted from build namespace")
		}
	})
}

type testCredentialReader struct {
	dockerConfig string
	files        []credentials.FileMaterial
	env          map[string]string
}

func (r *testCredentialReader) SSHMaterial(context.Context, string) (map[string]string, error) {
	return nil, nil
}

func (r *testCredentialReader) EnvMaterial(context.Context, []string) (map[string]string, error) {
	out := make(map[string]string, len(r.env))
	for key, value := range r.env {
		out[key] = value
	}
	return out, nil
}

func (r *testCredentialReader) MergedDockerConfigJSON(context.Context, []string) (string, error) {
	return r.dockerConfig, nil
}
func (r *testCredentialReader) FileMaterials(_ context.Context, ids []string) ([]credentials.FileMaterial, error) {
	var out []credentials.FileMaterial
	for _, f := range r.files {
		if containsString(ids, f.ID) {
			out = append(out, f)
		}
	}
	return out, nil
}

func createTestCR(t *testing.T, p *Provisioner, spec StoredSpec, gen int64, requestID string) {
	t.Helper()
	cr := specToCR(spec, storeTestNS)
	cr.Generation = gen
	if requestID != "" {
		cr.Annotations = map[string]string{requestAnnotation: requestID}
	}
	u, err := toUnstructured(cr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.store.crs().Create(context.Background(), u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func reconcileOnce(t *testing.T, p *Provisioner, id string) error {
	t.Helper()
	_, err := (&instanceReconciler{p: p}).Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: storeTestNS, Name: id}})
	return err
}

func TestReconcileRecordsFailure(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Provisioning: true}
	createTestCR(t, p, spec, 1, "req-1")
	cr, _ := p.store.GetCR(ctx, spec.ID)
	cr.Status.Provisioning = true
	now := metav1.Now()
	cr.Status.CreatedAt = &now
	if _, err := p.store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}
	// Someone else's namespace has this instance's name: never adopted.
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := reconcileOnce(t, p, spec.ID); !errors.Is(err, ErrNamespaceTaken) {
		t.Fatalf("reconcile err = %v, want ErrNamespaceTaken", err)
	}
	cr, _ = p.store.GetCR(ctx, spec.ID)
	if cr.Status.ObservedRequest != "req-1" || !strings.Contains(cr.Status.ReconcileError, spec.Namespace) || !cr.Status.Provisioning {
		t.Fatalf("status = %+v", cr.Status)
	}
	if _, err := p.store.WaitForRequest(ctx, spec.ID, "req-1"); err == nil || !strings.Contains(err.Error(), spec.Namespace) {
		t.Fatalf("WaitForRequest err = %v, want the reconcile error", err)
	}
	got, _ := p.store.Get(ctx, "dev")
	if phase, _ := computeStatus(ctx, client, *got); phase != PhaseFailed {
		t.Fatalf("phase = %s, want Failed", phase)
	}
	// A failed create can be edited (to fix it); one still running can't.
	if got.ReconcileError == "" {
		t.Fatal("ReconcileError not read back")
	}
}

// A new record whose initial status (written right after the CR, in a
// second call) isn't there yet must not be treated as an existing
// instance: that ran the update path for a create and skipped restoring
// its saved config. helm is nil, so applying anything would panic.
func TestReconcileWaitsForNewRecordStatus(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, RestoredConfigFrom: "cfg"}
	cr := specToCR(spec, storeTestNS)
	cr.Status = v1alpha1.AgentInstanceStatus{}
	cr.Annotations = map[string]string{requestAnnotation: "req-1"}
	cr.CreationTimestamp = metav1.Now()
	u, _ := toUnstructured(cr)
	if _, err := p.store.crs().Create(ctx, u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	res, err := (&instanceReconciler{p: p}).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: storeTestNS, Name: spec.ID}})
	if err != nil || res.RequeueAfter == 0 {
		t.Fatalf("Reconcile = %+v, %v; want a requeue and no work", res, err)
	}

	// Never initialized, past the grace period: the controller writes
	// the initial status itself, as a create.
	old := spec
	old.ID, old.Namespace = "qrstvwxz2456", "hive-qrstvwxz2456"
	cr = specToCR(old, storeTestNS)
	cr.Status = v1alpha1.AgentInstanceStatus{}
	cr.Annotations = map[string]string{requestAnnotation: "req-2"}
	cr.CreationTimestamp = metav1.NewTime(time.Now().Add(-time.Hour))
	u, _ = toUnstructured(cr)
	if _, err := p.store.crs().Create(ctx, u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := reconcileOnce(t, p, old.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := p.store.GetCR(ctx, old.ID)
	if !got.Status.Provisioning || got.Status.CreatedAt == nil {
		t.Fatalf("status = %+v, want an initialized create", got.Status)
	}
}

func TestReconcileAdoptsExistingNamespaceForUninitializedRecord(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name        string
		mode        string
		wantTaskRun int
		sandbox     bool
	}{
		{name: "persistent agent"},
		{name: "task agent", mode: "task", wantTaskRun: 1},
		{name: "agent with sandbox", sandbox: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, client := newReconcileTestProvisioner(t)
			spec := StoredSpec{Name: "restored", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: tt.mode, TaskRun: tt.wantTaskRun, K8sSandboxEnabled: tt.sandbox}
			cr := specToCR(spec, storeTestNS)
			cr.Status = v1alpha1.AgentInstanceStatus{}
			cr.Annotations = map[string]string{requestAnnotation: "restored-request"}
			cr.CreationTimestamp = metav1.NewTime(time.Now().Add(-2 * time.Minute))
			u, err := toUnstructured(cr)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = p.store.crs().Create(ctx, u, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace, Labels: map[string]string{instanceIDLabel: spec.ID}}}
			if _, err = client.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			if tt.sandbox {
				sandbox := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.sandboxNamespace(), Labels: map[string]string{instanceIDLabel: spec.ID, "agenthive.io/capability": "k8s-sandbox"}}}
				if _, err = client.CoreV1().Namespaces().Create(ctx, sandbox, metav1.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			before := len(client.Actions())
			if err := reconcileOnce(t, p, spec.ID); err != nil {
				t.Fatal(err)
			}
			got, err := p.store.GetCR(ctx, spec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status.Provisioning || got.Status.CreatedAt == nil {
				t.Fatalf("status = %+v, want adopted existing record", got.Status)
			}
			wantSandbox := ""
			if tt.sandbox {
				wantSandbox = spec.sandboxNamespace()
			}
			if got.Status.SandboxNamespace != wantSandbox {
				t.Fatalf("SandboxNamespace = %q, want %q", got.Status.SandboxNamespace, wantSandbox)
			}
			if tt.mode == "task" && (got.Status.ObservedTaskRun != tt.wantTaskRun || got.Status.TaskStatus != "") {
				t.Fatalf("task status = %q, observed run = %d; adoption must observe existing Job without rerunning it", got.Status.TaskStatus, got.Status.ObservedTaskRun)
			}
			conditions := got.Status.Conditions
			if apiMeta.FindStatusCondition(conditions, "Adopted") == nil {
				t.Fatalf("conditions = %+v, want Adopted", conditions)
			}
			for _, action := range client.Actions()[before:] {
				if action.GetVerb() == "delete" && action.GetResource().Resource == "namespaces" {
					t.Fatalf("adoption deleted namespace: %#v", action)
				}
			}
		})
	}
}

func TestReconcileRequeuesTerminatingNamespaceForUninitializedRecord(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "restored", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp"}
	cr := specToCR(spec, storeTestNS)
	cr.Status = v1alpha1.AgentInstanceStatus{}
	cr.Annotations = map[string]string{requestAnnotation: "restore"}
	cr.CreationTimestamp = metav1.NewTime(time.Now().Add(-2 * time.Minute))
	u, _ := toUnstructured(cr)
	if _, err := p.store.crs().Create(ctx, u, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	deleting := metav1.Now()
	_, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace, DeletionTimestamp: &deleting}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := (&instanceReconciler{p: p}).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: storeTestNS, Name: spec.ID}})
	if err != nil || res.RequeueAfter == 0 {
		t.Fatalf("Reconcile = %+v, %v; want delayed requeue", res, err)
	}
	got, _ := p.store.GetCR(ctx, spec.ID)
	if got.Status.CreatedAt != nil || got.Status.Provisioning {
		t.Fatalf("status = %+v; terminating namespace must not initialize the record", got.Status)
	}
}

// fakeController stands in for the controller: it marks every request as
// handled, successfully, until ctx ends.
func fakeController(ctx context.Context, store *Store) {
	for ctx.Err() == nil {
		list, err := store.crs().List(ctx, metav1.ListOptions{})
		if err == nil {
			for i := range list.Items {
				cr, _ := fromUnstructured(&list.Items[i])
				req := cr.Annotations[requestAnnotation]
				if req != "" && cr.Status.ObservedRequest != req {
					_ = store.UpdateStatus(ctx, cr.Name, func(s *v1alpha1.AgentInstanceStatus) {
						s.ObservedRequest = req
						s.Provisioning = false
					})
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func crJSON(t *testing.T, p *Provisioner, id string) string {
	t.Helper()
	u, err := p.store.crs().Get(context.Background(), id, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(u.Object)
	return string(b)
}

func TestCreateOpencodeTerminalDefaults(t *testing.T) {
	for _, tt := range []struct {
		name      string
		agentType AgentType
		mode      string
		want      bool
	}{
		{name: "opencode persistent omitted", agentType: AgentOpenCode, mode: "persistent", want: true},
		{name: "opencode task omitted", agentType: AgentOpenCode, mode: "task"},
		{name: "claude unaffected", agentType: AgentClaude, mode: "persistent"},
		{name: "codex unaffected", agentType: AgentCodex, mode: "persistent"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := newReconcileTestProvisioner(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			go fakeController(ctx, p.store)
			req := CreateRequest{Name: "terminal-default", AgentType: string(tt.agentType), Mode: tt.mode}
			if tt.mode == "task" {
				req.TaskInstructions = "run task"
			}
			inst, err := p.Create(ctx, req, true)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if got := inst.Spec.OpencodeTerminalEnabled; got != tt.want {
				t.Fatalf("OpencodeTerminalEnabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestClaudeTerminalCapabilityProvisionerPaths(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ctx = actor.WithRole(WithActor(ctx, "local:admin"), "admin")
	p, _ := newReconcileTestProvisioner(t)
	if err := p.agentSettings.SetDomain(ctx, "example.com"); err != nil {
		t.Fatal(err)
	}
	if err := p.agentSettings.SetDomainExposeByDefault(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := p.agentSettings.SetUserFieldGatingSettings(ctx, UserFieldGatingSettings{AllowHostnameOverrides: true}); err != nil {
		t.Fatal(err)
	}
	go fakeController(ctx, p.store)

	inst, err := p.Create(ctx, CreateRequest{
		Name:      "terminal-map-host",
		AgentType: "claude",
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example.com"}}`),
		},
	}, true)
	if err != nil {
		t.Fatalf("Create with terminal.tty.host: %v", err)
	}
	if inst.Spec.IngressHost != "tty.example.com" {
		t.Fatalf("IngressHost = %q, want tty.example.com", inst.Spec.IngressHost)
	}

	generated, err := p.Create(ctx, CreateRequest{
		Name:      "terminal-map-default",
		AgentType: "claude",
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true}}`),
		},
	}, true)
	if err != nil {
		t.Fatalf("Create with terminal.tty.external: %v", err)
	}
	if generated.Spec.IngressHost != generated.Spec.defaultHost(hostSuffixTerminal, "example.com") {
		t.Fatalf("generated IngressHost = %q, want default terminal host", generated.Spec.IngressHost)
	}

	codex, err := p.Create(ctx, CreateRequest{
		Name:      "codex-terminal-map-host",
		AgentType: "codex",
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"codex.example.com"}}`),
		},
	}, true)
	if err != nil {
		t.Fatalf("Codex Create with terminal.tty.host: %v", err)
	}
	if codex.Spec.IngressHost != "codex.example.com" {
		t.Fatalf("Codex IngressHost = %q, want codex.example.com", codex.Spec.IngressHost)
	}

	flatHost := "flat.example.com"
	_, err = p.Update(ctx, inst.Spec.ID, UpdateRequest{
		IngressHost: &flatHost,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"map.example.com"}}`),
		},
	}, false)
	if err == nil {
		t.Fatal("expected conflicting terminal host update to fail")
	}

	updated, err := p.Update(ctx, inst.Spec.ID, UpdateRequest{
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":false}}`),
		},
	}, true)
	if err != nil {
		t.Fatalf("Update clearing terminal exposure: %v", err)
	}
	if updated.Spec.IngressHost != "" {
		t.Fatalf("IngressHost after external:false = %q, want empty", updated.Spec.IngressHost)
	}

	conflicting := "flat.example.com"
	_, err = p.Create(ctx, CreateRequest{
		Name:        "terminal-map-conflict",
		AgentType:   "claude",
		IngressHost: &conflicting,
		Capabilities: map[string]json.RawMessage{
			"terminal": json.RawMessage(`{"tty":{"external":true,"host":"map.example.com"}}`),
		},
	}, false)

	if err == nil {
		t.Fatal("expected conflicting terminal host create to fail")
	}
}

func TestUpdateHostPointerMerge(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	settings := UserFieldGatingSettings{AllowHostnameOverrides: true}
	if err := p.agentSettings.SetUserFieldGatingSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go fakeController(ctx, p.store)

	inst, err := p.Create(ctx, CreateRequest{Name: "host-merge", AgentType: "claude", IngressHost: strp("ui.example.com")}, true)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id := inst.Spec.ID
	updated, err := p.Update(ctx, id, UpdateRequest{}, true)
	if err != nil {
		t.Fatalf("Update without host fields: %v", err)
	}
	if updated.Spec.IngressHost != "ui.example.com" {
		t.Fatalf("omitted host = %q, want preserved host", updated.Spec.IngressHost)
	}
	updated, err = p.Update(ctx, id, UpdateRequest{IngressHost: strp("")}, true)
	if err != nil {
		t.Fatalf("Update clearing host: %v", err)
	}
	if updated.Spec.IngressHost != "" {
		t.Fatalf("cleared host = %q, want empty", updated.Spec.IngressHost)
	}
}

func TestCreateAndUpdateWaitForController(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go fakeController(ctx, p.store)

	inst, err := p.Create(ctx, CreateRequest{Name: "dev", AgentType: "claude", ServerPassword: "create-s3cret"}, true)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id := inst.Spec.ID
	if inst.Spec.Provisioning {
		t.Fatal("Create returned before the controller finished")
	}
	sec, err := client.CoreV1().Secrets(storeTestNS).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
	if err != nil || string(sec.Data[pwKeyServer]) != "create-s3cret" {
		t.Fatalf("pending credentials = %+v, %v", sec, err)
	}

	if _, err := p.Update(ctx, id, UpdateRequest{Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy"}`), "browser": json.RawMessage(`{"web":{"password":"update-s3cret"}}`)}}, true); err != nil {
		t.Fatalf("Update: %v", err)
	}
	sec, _ = client.CoreV1().Secrets(storeTestNS).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
	if string(sec.Data["surface.browser.web.password"]) != "update-s3cret" || string(sec.Data[pwKeyServer]) != "create-s3cret" {
		t.Fatalf("pending credentials after update: %v", sec.Data)
	}
	if j := crJSON(t, p, id); strings.Contains(j, "s3cret") {
		t.Fatalf("a password reached the AgentInstance: %s", j)
	}
}

// Without wait (the API's default, issue #147) a change is accepted and
// returned right away: the instance carries the new requestId, shows
// Provisioning/Updating until the controller reports it, and then the
// observed request catches up.
func TestCreateAndUpdateWithoutWait(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	inst, err := p.Create(ctx, CreateRequest{Name: "dev", AgentType: "claude"}, false)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if inst.Phase != PhaseProvisioning || inst.RequestID == "" || inst.ObservedRequestID != "" {
		t.Fatalf("accepted create = phase %s, request %q, observed %q", inst.Phase, inst.RequestID, inst.ObservedRequestID)
	}

	go fakeController(ctx, p.store) // now the "controller" catches up
	if _, err := p.store.WaitForRequest(ctx, inst.Spec.ID, inst.RequestID); err != nil {
		t.Fatal(err)
	}

	upd, err := p.Update(ctx, inst.Spec.ID, UpdateRequest{Capabilities: map[string]json.RawMessage{"toolbox": json.RawMessage(`{"delivery":"copy"}`), "browser": json.RawMessage(`{}`)}}, false)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if upd.RequestID == inst.RequestID || upd.RequestID == "" {
		t.Fatalf("update reused or lacks a request ID: %q", upd.RequestID)
	}
	if _, err := p.store.WaitForRequest(ctx, inst.Spec.ID, upd.RequestID); err != nil {
		t.Fatal(err)
	}
	got, err := p.Get(ctx, inst.Spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ObservedRequestID != upd.RequestID || got.Phase == PhaseUpdating {
		t.Fatalf("after apply: observed %q (want %q), phase %s", got.ObservedRequestID, upd.RequestID, got.Phase)
	}
}

// Each request is answered with its own result: a failure recorded for an
// older request doesn't satisfy a newer one.
func TestWaitForRequestMatchesItsOwnRequest(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	createTestCR(t, p, spec, 1, "new")
	_ = p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
		s.ObservedRequest, s.ReconcileError = "old", "old failure"
	})
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := p.store.WaitForRequest(short, spec.ID, "new"); !errors.Is(err, errStillApplying) {
		t.Fatalf("err = %v, want errStillApplying (the old result must not count)", err)
	}
	_ = p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
		s.ObservedRequest, s.ReconcileError = "new", ""
	})
	if _, err := p.store.WaitForRequest(ctx, spec.ID, "new"); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestSweepPendingCredentials(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	live := StoredSpec{Name: "live", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	createTestCR(t, p, live, 1, "")
	old := metav1.NewTime(time.Now().Add(-time.Hour))
	for _, s := range []struct {
		id      string
		created metav1.Time
	}{{"bcdfghjklmnp", old}, {"qrstvwxz2456", old}, {"zzzzzzzzzzzz", metav1.Now()}} {
		sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Name: pendingCredentialsName(s.id), Namespace: storeTestNS, CreationTimestamp: s.created,
			Labels: map[string]string{pendingCredentialsLabel: "true", instanceIDLabel: s.id},
		}}
		if _, err := client.CoreV1().Secrets(storeTestNS).Create(ctx, sec, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.store.SweepPendingCredentials(ctx); err != nil {
		t.Fatal(err)
	}
	for id, wantGone := range map[string]bool{"bcdfghjklmnp": false, "qrstvwxz2456": true, "zzzzzzzzzzzz": false} {
		_, err := client.CoreV1().Secrets(storeTestNS).Get(ctx, pendingCredentialsName(id), metav1.GetOptions{})
		if gone := apierrors.IsNotFound(err); gone != wantGone {
			t.Errorf("%s: gone=%v, want %v", id, gone, wantGone)
		}
	}
}

func TestSyncFileCredentialRerenderIsRequestedWithoutWaiting(t *testing.T) {
	for _, rerender := range []bool{false, true} {
		t.Run(fmt.Sprintf("rerender=%t", rerender), func(t *testing.T) {
			p, _ := newReconcileTestProvisioner(t)
			p.creds = &selectiveFileReader{}
			spec := StoredSpec{ID: "bcdfghjklmnp", Name: "i184-agent", Namespace: "hive-i184", WorkloadName: "agent", Mode: "persistent", FileCredentialIDs: []string{"credential-id"}}
			createTestCR(t, p, spec, 1, "old-request")
			failed := p.SyncFileCredential(context.Background(), "credential-id", rerender)
			if len(failed) != 0 {
				t.Fatalf("sync failures = %v", failed)
			}
			cr, err := p.store.GetCR(context.Background(), spec.ID)
			if err != nil {
				t.Fatal(err)
			}
			got := cr.Annotations[requestAnnotation]
			if rerender && (got == "" || got == "old-request") {
				t.Fatalf("request annotation = %q, expected async request", got)
			}
			if !rerender && got != "old-request" {
				t.Fatalf("content-only update changed request annotation to %q", got)
			}
		})
	}
}

func TestReplaceSecretSkipsIdenticalData(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx := context.Background()
	if err := p.replaceSecret(ctx, "hive-i184", "agent-env", corev1.SecretTypeOpaque, map[string]string{"A": "one"}); err != nil {
		t.Fatal(err)
	}
	before := len(p.k8s.(*fake.Clientset).Actions())
	if err := p.replaceSecret(ctx, "hive-i184", "agent-env", corev1.SecretTypeOpaque, map[string]string{"A": "one"}); err != nil {
		t.Fatal(err)
	}
	actions := p.k8s.(*fake.Clientset).Actions()[before:]
	for _, action := range actions {
		if action.GetVerb() == "update" {
			t.Fatal("identical Secret data caused an Update")
		}
	}
}
