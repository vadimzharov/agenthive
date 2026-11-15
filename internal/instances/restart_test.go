package instances

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestComputeRestartState(t *testing.T) {
	const ns = "ah-test"
	started := time.Date(2026, 11, 15, 4, 9, 0, 0, time.UTC)
	spec := StoredSpec{Name: ns, WorkloadName: "claude-01", AgentType: AgentClaude}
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

	if state := p.computeRestartState(context.Background(), StoredSpec{Name: ns, Mode: "task"}); state.RestartPending || state.Restarting {
		t.Fatalf("task mode should never be pending: %+v", state)
	}
}

func TestPendingReasonWorkloadSuffix(t *testing.T) {
	spec := StoredSpec{Name: "ah-x", WorkloadName: "claude-01"}
	got := pendingReason(objectRef{"Secret", "ah-x-docker-config"}, spec, "ah-x-buildkitd")
	if got != "Registry credentials changed (buildkitd)" {
		t.Fatalf("got %q", got)
	}
	if got := pendingReason(objectRef{"ConfigMap", "ah-x-skill-registry"}, spec, "claude-01"); got != "Skill registry changed" {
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
