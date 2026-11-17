package instances

import (
	"context"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func stuckTestSTS(ns string, strategy appsv1.StatefulSetUpdateStrategyType) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: ns, Generation: 3},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: strategy},
			Selector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "claude-01"}},
		},
		Status: appsv1.StatefulSetStatus{
			ObservedGeneration: 3,
			CurrentRevision:    "r-old", UpdateRevision: "r-new",
		},
	}
}

func stuckTestPod(ns, rev string, status corev1.PodStatus) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "claude-01-0", Namespace: ns,
			CreationTimestamp: metav1.NewTime(time.Now().Add(-time.Minute)),
			Labels:            map[string]string{"app": "claude-01", controllerRevisionHashLabel: rev},
		},
		Status: status,
	}
}

func waitingStatus(reason string) corev1.PodStatus {
	return corev1.PodStatus{
		Phase: corev1.PodPending,
		ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "agent",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}},
		}},
	}
}

func TestStuckOldRevisionPods(t *testing.T) {
	const ns = "ah-stuck"
	now := time.Now()
	readyRunning := corev1.PodStatus{
		Phase:      corev1.PodRunning,
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "agent",
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
		}},
	}
	cloning := corev1.PodStatus{
		Phase: corev1.PodPending,
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name:  "clone-repos",
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}},
		}},
	}
	unschedulable := corev1.PodStatus{
		Phase: corev1.PodPending,
		Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
		}},
	}

	cases := []struct {
		name     string
		strategy appsv1.StatefulSetUpdateStrategyType
		rev      string
		status   corev1.PodStatus
		age      time.Duration
		mutate   func(*appsv1.StatefulSet, *corev1.Pod)
		want     string // "" = not replaced
	}{
		{name: "image pull backoff", rev: "r-old", status: waitingStatus("ImagePullBackOff"), want: "container agent: ImagePullBackOff"},
		{name: "create container error", rev: "r-old", status: waitingStatus("CreateContainerError"), want: "container agent: CreateContainerError"},
		{name: "crash loop", rev: "r-old", status: waitingStatus("CrashLoopBackOff"), want: "container agent: CrashLoopBackOff"},
		{name: "unschedulable", rev: "r-old", status: unschedulable, want: "Unschedulable"},
		{name: "pending too long", rev: "r-old", status: corev1.PodStatus{Phase: corev1.PodPending}, age: 10 * time.Minute, want: "Pending for over 5m0s"},
		{name: "pending briefly", rev: "r-old", status: corev1.PodStatus{Phase: corev1.PodPending}},
		{name: "init container still running", rev: "r-old", status: cloning, age: 10 * time.Minute},
		{name: "ready pod is never touched", rev: "r-old", status: readyRunning},
		{name: "already on new revision", rev: "r-new", status: waitingStatus("ImagePullBackOff")},
		{name: "just starting", rev: "r-old", status: waitingStatus("ContainerCreating")},
		{name: "rolling update strategy", strategy: appsv1.RollingUpdateStatefulSetStrategyType, rev: "r-old", status: waitingStatus("ImagePullBackOff")},
		{
			name: "controller hasn't processed new spec", rev: "r-old", status: waitingStatus("ImagePullBackOff"),
			mutate: func(s *appsv1.StatefulSet, _ *corev1.Pod) { s.Status.ObservedGeneration = 2 },
		},
		{
			name: "terminating", rev: "r-old", status: waitingStatus("ImagePullBackOff"),
			mutate: func(_ *appsv1.StatefulSet, p *corev1.Pod) { ts := metav1.Now(); p.DeletionTimestamp = &ts },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			strategy := tc.strategy
			if strategy == "" {
				strategy = appsv1.OnDeleteStatefulSetStrategyType
			}
			sts := stuckTestSTS(ns, strategy)
			pod := stuckTestPod(ns, tc.rev, tc.status)
			if tc.age > 0 {
				pod.CreationTimestamp = metav1.NewTime(now.Add(-tc.age))
			}
			if tc.mutate != nil {
				tc.mutate(sts, pod)
			}
			got := stuckOldRevisionPods(sts, []corev1.Pod{*pod}, now)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("want no replacement, got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Pod != "claude-01-0" || got[0].Reason != tc.want {
				t.Fatalf("want claude-01-0 (%s), got %+v", tc.want, got)
			}
		})
	}
}

func TestReplaceStuckAgentPodsDeletes(t *testing.T) {
	const ns = "ah-stuck"
	spec := StoredSpec{Name: ns, ID: "testid01", Namespace: ns, WorkloadName: "claude-01", AgentType: AgentClaude, Mode: "persistent"}
	sts := stuckTestSTS(ns, appsv1.OnDeleteStatefulSetStrategyType)
	pod := stuckTestPod(ns, "r-old", waitingStatus("ImagePullBackOff"))
	client := fake.NewSimpleClientset(sts, pod)
	p := &Provisioner{k8s: client}
	ctx := context.Background()

	got := p.replaceStuckAgentPods(ctx, spec)
	if len(got) != 1 || got[0].Pod != "claude-01-0" {
		t.Fatalf("want claude-01-0 replaced, got %+v", got)
	}
	if _, err := client.CoreV1().Pods(ns).Get(ctx, "claude-01-0", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("pod should be deleted, got: %v", err)
	}
}

func TestReplaceStuckAgentPodsLeavesHealthyPod(t *testing.T) {
	const ns = "ah-stuck"
	spec := StoredSpec{Name: ns, ID: "testid01", Namespace: ns, WorkloadName: "claude-01", AgentType: AgentClaude, Mode: "persistent"}
	sts := stuckTestSTS(ns, appsv1.OnDeleteStatefulSetStrategyType)
	pod := stuckTestPod(ns, "r-old", corev1.PodStatus{
		Phase:      corev1.PodRunning,
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
	})
	client := fake.NewSimpleClientset(sts, pod)
	p := &Provisioner{k8s: client}
	ctx := context.Background()

	if got := p.replaceStuckAgentPods(ctx, spec); len(got) != 0 {
		t.Fatalf("healthy pod must not be replaced, got %+v", got)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() == "delete" {
			t.Fatalf("unexpected delete: %v", a)
		}
	}
}
