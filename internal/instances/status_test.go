package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

// TestComputePersistentWorkloadsReady covers the table from the plan's
// Tests section minus the pod-label/backfill-without-restart cases, plus
// the reviewer's additional cases (#395).
func TestComputePersistentWorkloadsReady(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	buildPending := func() *appsv1.Deployment {
		d := int32(1)
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-buildkitd", Namespace: "hive-bcdfghjklmnp-build", Generation: 1, CreationTimestamp: metav1.NewTime(now)},
			Spec: appsv1.DeploymentSpec{
				Replicas: &d,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "buildkitd"}},
			},
			Status: appsv1.DeploymentStatus{
				Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 0, ObservedGeneration: 1,
			},
		}
	}

	agentSTS := func(ready bool) *appsv1.StatefulSet {
		r := int32(1)
		rr := int32(0)
		if ready {
			rr = 1
		}
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "dev-01", Namespace: "hive-bcdfghjklmnp", Generation: 1},
			Spec: appsv1.StatefulSetSpec{
				Replicas: &r,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}},
			},
			Status: appsv1.StatefulSetStatus{
				Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: rr, ObservedGeneration: 1,
			},
		}
	}

	baseSpec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	cases := []struct {
		name           string
		spec           StoredSpec
		objects        []interface{}
		wantPhase      Phase
		wantMsgSub     string
		wantAgentReady bool
	}{
		{
			name:      "all ready -> Running",
			spec:      baseSpec,
			objects:   []interface{}{agentSTS(true)},
			wantPhase: PhaseRunning,
		},
		{
			name:      "agent not ready -> Degraded",
			spec:      baseSpec,
			objects:   []interface{}{agentSTS(false)},
			wantPhase: PhaseDegraded,
		},
		{
			name: "buildkitd 0/1 -> Provisioning",
			spec: StoredSpec{
				Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
				AgentType: AgentOpenCode, WorkloadName: "dev-01",
				BuildkitEnabled: true,
				CreatedAt:       now, UpdatedAt: now,
			},
			objects: []interface{}{
				agentSTS(true),
				buildPending(),
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-build"}},
			},
			wantPhase:  PhaseProvisioning,
			wantMsgSub: "starting: buildkitd",
		},
		{
			name: "buildkitd ImagePullBackOff -> Degraded",
			spec: StoredSpec{
				Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
				AgentType: AgentOpenCode, WorkloadName: "dev-01",
				BuildkitEnabled: true,
				CreatedAt:       now, UpdatedAt: now,
			},
			objects: []interface{}{
				agentSTS(true),
				buildPending(),
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-build"}},
				&corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "dev-buildkitd-abc123",
						Namespace:         "hive-bcdfghjklmnp-build",
						Labels:            map[string]string{"app": "buildkitd"},
						CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Minute)),
					},
					Status: corev1.PodStatus{
						ContainerStatuses: []corev1.ContainerStatus{
							{
								Name:  "buildkitd",
								Image: "nonexistent-image:latest",
								State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
							},
						},
					},
				},
			},
			wantPhase:      PhaseDegraded,
			wantMsgSub:     "buildkitd: ImagePullBackOff",
			wantAgentReady: true,
		},
		{
			name: "observedGeneration lag -> Provisioning",
			spec: baseSpec,
			objects: []interface{}{
				func() interface{} {
					r := int32(1)
					return &appsv1.StatefulSet{
						ObjectMeta: metav1.ObjectMeta{Name: "dev-01", Namespace: "hive-bcdfghjklmnp", Generation: 2, CreationTimestamp: metav1.NewTime(now.Add(-1 * time.Minute))},
						Spec: appsv1.StatefulSetSpec{
							Replicas: &r,
							Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}},
						},
						Status: appsv1.StatefulSetStatus{
							Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, ObservedGeneration: 1,
						},
					}
				}(),
			},
			wantPhase:  PhaseProvisioning,
			wantMsgSub: "starting: agent",
		},
		{
			name: "missing build namespace -> Provisioning",
			spec: StoredSpec{
				Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
				AgentType: AgentOpenCode, WorkloadName: "dev-01",
				BuildkitEnabled: true,
				CreatedAt:       now, UpdatedAt: now,
			},
			objects: []interface{}{
				agentSTS(true),
			},
			wantPhase:  PhaseProvisioning,
			wantMsgSub: "buildkitd namespace not created yet",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			for _, obj := range c.objects {
				switch o := obj.(type) {
				case *appsv1.Deployment:
					if _, err := client.AppsV1().Deployments(o.Namespace).Create(ctx, o, metav1.CreateOptions{}); err != nil {
						t.Fatal(err)
					}
				case *appsv1.StatefulSet:
					if _, err := client.AppsV1().StatefulSets(o.Namespace).Create(ctx, o, metav1.CreateOptions{}); err != nil {
						t.Fatal(err)
					}
				case *corev1.Namespace:
					if _, err := client.CoreV1().Namespaces().Create(ctx, o, metav1.CreateOptions{}); err != nil {
						t.Fatal(err)
					}
				case *corev1.Pod:
					if _, err := client.CoreV1().Pods(o.Namespace).Create(ctx, o, metav1.CreateOptions{}); err != nil {
						t.Fatal(err)
					}
				}
			}
			phase, msg := computePersistentWorkloadsReady(ctx, client, c.spec)
			if phase != c.wantPhase {
				t.Errorf("phase = %s, want %s (message: %s)", phase, c.wantPhase, msg)
			}
			if c.wantMsgSub != "" && !strings.Contains(msg, c.wantMsgSub) {
				t.Errorf("message %q does not contain %q", msg, c.wantMsgSub)
			}
			if c.wantAgentReady && !computeAgentReady(ctx, client, c.spec) {
				t.Error("agentReady = false, want true")
			}
		})
	}
}

func TestComputeAgentReady(t *testing.T) {
	ctx := context.Background()
	ready := int32(1)
	zero := int32(0)
	base := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", WorkloadName: "dev-01"}
	sts := func(replicas, readyReplicas int32) *appsv1.StatefulSet {
		return &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: base.workloadName(), Namespace: base.Namespace}, Spec: appsv1.StatefulSetSpec{Replicas: &replicas}, Status: appsv1.StatefulSetStatus{ReadyReplicas: readyReplicas}}
	}
	t.Run("ready agent despite degraded capability", func(t *testing.T) {
		client := fake.NewSimpleClientset(sts(ready, ready))
		if !computeAgentReady(ctx, client, base) {
			t.Fatal("agentReady = false, want true")
		}
	})
	t.Run("agent not ready", func(t *testing.T) {
		client := fake.NewSimpleClientset(sts(ready, zero))
		if computeAgentReady(ctx, client, base) {
			t.Fatal("agentReady = true, want false")
		}
	})
	t.Run("stopped replicas", func(t *testing.T) {
		client := fake.NewSimpleClientset(sts(zero, zero))
		if computeAgentReady(ctx, client, base) {
			t.Fatal("agentReady = true, want false")
		}
	})
	t.Run("reconcile error does not hide ready pod", func(t *testing.T) {
		spec := base
		spec.ReconcileError = "apply failed"
		client := fake.NewSimpleClientset(sts(ready, ready))
		phase, _ := phaseFor(spec, PhaseRunning, "")
		if phase != PhaseDegraded || !computeAgentReady(ctx, client, spec) {
			t.Fatalf("phase=%s agentReady=%v", phase, computeAgentReady(ctx, client, spec))
		}
	})
	t.Run("stopped instance", func(t *testing.T) {
		spec := base
		spec.Stopped = true
		client := fake.NewSimpleClientset(sts(ready, ready))
		if computeAgentReady(ctx, client, spec) {
			t.Fatal("agentReady = true, want false")
		}
	})
	t.Run("task running and ready", func(t *testing.T) {
		spec := base
		spec.Mode = "task"
		job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace}, Status: batchv1.JobStatus{Active: 1}}
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "task-pod", Namespace: spec.Namespace, Labels: map[string]string{"job-name": spec.taskJobName()}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
		client := fake.NewSimpleClientset(job, pod)
		if !computeAgentReady(ctx, client, spec) {
			t.Fatal("agentReady = false, want true")
		}
	})
	t.Run("task finished", func(t *testing.T) {
		spec := base
		spec.Mode, spec.TaskStatus = "task", "Succeeded"
		client := fake.NewSimpleClientset()
		if computeAgentReady(ctx, client, spec) {
			t.Fatal("agentReady = true, want false")
		}
	})
}

// TestWorkloadLessDeterministicOrder verifies that workload sorting is
// deterministic: agent first, then buildkitd, then capability workloads
// sorted by capability name then workload name (#395).
func TestWorkloadLessDeterministicOrder(t *testing.T) {
	workloads := []workloadKind{
		{name: "dev-01", namespace: "hive-x", kind: "StatefulSet"},
		{name: "dev-buildkitd", namespace: "hive-x-build", kind: "Deployment"},
		{name: "registry", namespace: "hive-x-registry", kind: "Deployment", capability: "registry"},
	}
	for i := 0; i < len(workloads)-1; i++ {
		for j := i + 1; j < len(workloads); j++ {
			if !workloadLess(workloads[i], workloads[j]) {
				t.Errorf("workloadLess(%s, %s) = false, want true", workloads[i].name, workloads[j].name)
			}
		}
	}
}

// TestWorkloadStatePhase covers the phase/message rules for a single
// workload: ready, not ready, hard failure, young pod grace period (#395).
func TestWorkloadStatePhase(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	young := metav1.NewTime(now.Add(-1 * time.Minute))
	old := metav1.NewTime(now.Add(-10 * time.Minute))

	client := fake.NewSimpleClientset()

	st := workloadState{
		workloadKind: workloadKind{name: "test", namespace: "ns", kind: "Deployment"},
		replicas:     1, generation: 1, observedGeneration: 1,
		updatedReplicas: 1, readyReplicas: 1, createdAt: metav1.Now(),
		selector: map[string]string{"app": "test"},
	}

	// All ready.
	phase, _ := workloadStatePhase(ctx, client, st)
	if phase != PhaseRunning {
		t.Errorf("all ready: phase = %s, want Running", phase)
	}

	// Not ready, young pod (within grace period).
	st2 := st
	st2.readyReplicas = 0
	st2.createdAt = young
	st2.selector = map[string]string{}
	phase, msg := workloadStatePhase(ctx, client, st2)
	if phase != PhaseProvisioning {
		t.Errorf("young not ready: phase = %s, want Provisioning (msg: %s)", phase, msg)
	}

	// Not ready, old pod (past grace period).
	st3 := st
	st3.readyReplicas = 0
	st3.createdAt = old
	st3.selector = map[string]string{}
	phase, _ = workloadStatePhase(ctx, client, st3)
	if phase != PhaseDegraded {
		t.Errorf("old not ready: phase = %s, want Degraded", phase)
	}

	// Zero replicas counts as ready.
	st4 := st
	st4.replicas = 0
	st4.readyReplicas = 0
	phase, _ = workloadStatePhase(ctx, client, st4)
	if phase != PhaseRunning {
		t.Errorf("zero replicas: phase = %s, want Running", phase)
	}
}

func TestWorkloadStatePhaseDuringRollout(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	old := metav1.NewTime(now.Add(-10 * time.Minute))
	new := metav1.NewTime(now.Add(-30 * time.Second))
	deleting := metav1.NewTime(now.Add(-time.Minute))

	for _, kind := range []string{"Deployment", "StatefulSet"} {
		for _, tc := range []struct {
			name  string
			pods  []*corev1.Pod
			phase Phase
		}{
			{
				name: "terminating old pod", phase: PhaseProvisioning,
				pods: []*corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "old", Namespace: "ns", Labels: map[string]string{"app": "test"}, CreationTimestamp: old, DeletionTimestamp: &deleting}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}}}},
			},
			{
				name: "old surge pod and new starting pod", phase: PhaseProvisioning,
				pods: []*corev1.Pod{
					{ObjectMeta: metav1.ObjectMeta{Name: "old", Namespace: "ns", Labels: map[string]string{"app": "test"}, CreationTimestamp: old}, Status: corev1.PodStatus{Phase: corev1.PodRunning}},
					{ObjectMeta: metav1.ObjectMeta{Name: "new", Namespace: "ns", Labels: map[string]string{"app": "test"}, CreationTimestamp: new}, Status: corev1.PodStatus{Phase: corev1.PodPending}},
				},
			},
			{
				name: "new pod crash looping past grace", phase: PhaseDegraded,
				pods: []*corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "new", Namespace: "ns", Labels: map[string]string{"app": "test"}, CreationTimestamp: old}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}}}},
			},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				client := fake.NewSimpleClientset()
				for _, pod := range tc.pods {
					if _, err := client.CoreV1().Pods("ns").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
						t.Fatal(err)
					}
				}
				state := workloadState{workloadKind: workloadKind{name: "test", namespace: "ns", kind: kind}, replicas: 1, generation: 2, observedGeneration: 1, updatedReplicas: 0, createdAt: old, selector: map[string]string{"app": "test"}}
				phase, _ := workloadStatePhase(ctx, client, state)
				if phase != tc.phase {
					t.Errorf("phase = %s, want %s", phase, tc.phase)
				}
			})
		}
	}
}

func TestDeploymentRolloutWithoutPods(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	state := workloadState{workloadKind: workloadKind{name: "test", namespace: "ns", kind: "Deployment"}, replicas: 1, generation: 2, observedGeneration: 1, createdAt: metav1.NewTime(time.Now().Add(-10 * time.Minute)), selector: map[string]string{"app": "test"}}

	phase, _ := workloadStatePhase(ctx, client, state)
	if phase != PhaseProvisioning {
		t.Fatalf("without deadline condition: phase = %s, want Provisioning", phase)
	}

	state.progressDeadlineMessage = deploymentProgressDeadlineMessage([]appsv1.DeploymentCondition{{
		Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse,
		Reason: "ProgressDeadlineExceeded", Message: "deployment exceeded its progress deadline",
	}})
	phase, message := workloadStatePhase(ctx, client, state)
	if phase != PhaseDegraded || !strings.Contains(message, state.progressDeadlineMessage) {
		t.Errorf("with progress deadline: phase/message = %s / %q, want Degraded with deadline message", phase, message)
	}
}

func TestDeploymentRolloutKeepsOldReadyPodProvisioning(t *testing.T) {
	ctx := context.Background()
	old := metav1.NewTime(time.Now().Add(-10 * time.Minute))
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "old", Namespace: "ns", Labels: map[string]string{"app": "test"}, CreationTimestamp: old}, Status: corev1.PodStatus{Phase: corev1.PodRunning, Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	client := fake.NewSimpleClientset(pod)
	state := workloadState{workloadKind: workloadKind{name: "test", namespace: "ns", kind: "Deployment"}, replicas: 1, generation: 2, observedGeneration: 1, updatedReplicas: 0, readyReplicas: 1, createdAt: old, selector: map[string]string{"app": "test"}}

	phase, _ := workloadStatePhase(ctx, client, state)
	if phase != PhaseProvisioning {
		t.Errorf("phase = %s, want Provisioning", phase)
	}
}

// TestDisplayWorkloadName checks that the display names match the spec:
// "agent" for the agent StatefulSet, "buildkitd" for buildkitd, and the
// workload name for everything else (#395).
func TestDisplayWorkloadName(t *testing.T) {
	cases := []struct {
		w    workloadKind
		want string
	}{
		{workloadKind{name: "dev-01", namespace: "hive-x", kind: "StatefulSet"}, "agent"},
		{workloadKind{name: "dev-buildkitd", namespace: "hive-x-build", kind: "Deployment"}, "buildkitd"},
		{workloadKind{name: "registry", namespace: "hive-x-registry", kind: "Deployment", capability: "registry"}, "registry"},
		{workloadKind{name: "my-cap-deploy", namespace: "hive-x-cap", kind: "Deployment", capability: "my-cap"}, "my-cap-deploy"},
	}
	for _, c := range cases {
		if got := displayWorkloadName(c.w); got != c.want {
			t.Errorf("displayWorkloadName(%+v) = %q, want %q", c.w, got, c.want)
		}
	}
}

// TestPhaseForWorkload checks the phaseFor function with the new workload
// phases, ensuring Updating is applied after an edit, and Provisioning
// during initial create (#395).
func TestPhaseForWorkload(t *testing.T) {
	now := time.Now()
	updated := now.Add(-1 * time.Minute)
	created := now.Add(-10 * time.Minute)

	// Initial create: Provisioning from workload.
	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		CreatedAt: created, UpdatedAt: created,
	}
	phase, msg := phaseFor(spec, PhaseProvisioning, "starting: agent 0/1 ready")
	if phase != PhaseProvisioning {
		t.Errorf("initial create: phase = %s, want Provisioning (msg: %s)", phase, msg)
	}

	// After edit: Updating from workload.
	spec.UpdatedAt = updated
	phase, msg = phaseFor(spec, PhaseProvisioning, "starting: buildkitd 0/1 ready")
	if phase != PhaseUpdating {
		t.Errorf("after edit: phase = %s, want Updating (msg: %s)", phase, msg)
	}

	// All workloads ready.
	phase, msg = phaseFor(spec, PhaseRunning, "")
	if phase != PhaseRunning {
		t.Errorf("all ready: phase = %s, want Running (msg: %s)", phase, msg)
	}

	// Hard failure: Degraded.
	phase, msg = phaseFor(spec, PhaseDegraded, "buildkitd: ImagePullBackOff")
	if phase != PhaseDegraded {
		t.Errorf("degraded: phase = %s, want Degraded (msg: %s)", phase, msg)
	}
}

// TestDegradedToRunningRecovery verifies that an instance that was Running,
// whose buildkitd goes CrashLoopBackOff, turns Degraded, then Running again
// once buildkitd recovers (decision 7, #395).
func TestDegradedToRunningRecovery(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		BuildkitEnabled: true,
		CreatedAt:       now.Add(-10 * time.Minute), UpdatedAt: now.Add(-10 * time.Minute),
	}

	client := fake.NewSimpleClientset()

	// Agent STS ready.
	agentReady := func() *appsv1.StatefulSet {
		r := int32(1)
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "dev-01", Namespace: "hive-bcdfghjklmnp", Generation: 1, CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Minute))},
			Spec: appsv1.StatefulSetSpec{
				Replicas: &r,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}},
			},
			Status: appsv1.StatefulSetStatus{Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, ObservedGeneration: 1},
		}
	}
	if _, err := client.AppsV1().StatefulSets("hive-bcdfghjklmnp").Create(ctx, agentReady(), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-build"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// buildkitd ready -> Running.
	buildReady := func() *appsv1.Deployment {
		d := int32(1)
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-buildkitd", Namespace: "hive-bcdfghjklmnp-build", Generation: 1, CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Minute))},
			Spec:       appsv1.DeploymentSpec{Replicas: &d, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "buildkitd"}}},
			Status:     appsv1.DeploymentStatus{Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, ObservedGeneration: 1},
		}
	}
	if _, err := client.AppsV1().Deployments("hive-bcdfghjklmnp-build").Create(ctx, buildReady(), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	phase, _ := computePersistentWorkloadsReady(ctx, client, spec)
	if phase != PhaseRunning {
		t.Errorf("initial: phase = %s, want Running", phase)
	}

	// Simulate CrashLoopBackOff: update Deployment to 0 ready, add a pod with the failure.
	buildDegraded := func() *appsv1.Deployment {
		d := int32(1)
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-buildkitd", Namespace: "hive-bcdfghjklmnp-build", Generation: 1, CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Minute))},
			Spec:       appsv1.DeploymentSpec{Replicas: &d, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "buildkitd"}}},
			Status:     appsv1.DeploymentStatus{Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 0, ObservedGeneration: 1},
		}
	}
	if _, err := client.AppsV1().Deployments("hive-bcdfghjklmnp-build").Update(ctx, buildDegraded(), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods("hive-bcdfghjklmnp-build").Create(ctx, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "buildkitd-pod",
			Namespace:         "hive-bcdfghjklmnp-build",
			Labels:            map[string]string{"app": "buildkitd"},
			CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Minute)),
		},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "buildkitd",
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
		}}},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	phase, msg := computePersistentWorkloadsReady(ctx, client, spec)
	if phase != PhaseDegraded {
		t.Errorf("crash: phase = %s, want Degraded (msg: %s)", phase, msg)
	}

	// Recover: update Deployment back to ready.
	if _, err := client.AppsV1().Deployments("hive-bcdfghjklmnp-build").Update(ctx, buildReady(), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Delete the degraded pod.
	if err := client.CoreV1().Pods("hive-bcdfghjklmnp-build").Delete(ctx, "buildkitd-pod", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	phase, _ = computePersistentWorkloadsReady(ctx, client, spec)
	if phase != PhaseRunning {
		t.Errorf("recovered: phase = %s, want Running", phase)
	}
}

// TestEditWhileRolling verifies that buildkitd with updatedReplicas < replicas
// after an edit gives Updating with the message (#395).
func TestEditWhileRolling(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	created := now.Add(-10 * time.Minute)
	updated := now.Add(-1 * time.Minute)
	youngPod := now.Add(-30 * time.Second)

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		BuildkitEnabled: true,
		CreatedAt:       created, UpdatedAt: updated,
	}

	client := fake.NewSimpleClientset()

	r := int32(1)
	d := int32(2)

	// Agent ready.
	if _, err := client.AppsV1().StatefulSets("hive-bcdfghjklmnp").Create(ctx, &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "dev-01", Namespace: "hive-bcdfghjklmnp", Generation: 1, CreationTimestamp: metav1.NewTime(created)},
		Spec:       appsv1.StatefulSetSpec{Replicas: &r, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}}},
		Status:     appsv1.StatefulSetStatus{Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, ObservedGeneration: 1},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-build"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// buildkitd rolling: updatedReplicas < replicas, observedGen < generation,
	// young pod (within grace period).
	if _, err := client.AppsV1().Deployments("hive-bcdfghjklmnp-build").Create(ctx, &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-buildkitd", Namespace: "hive-bcdfghjklmnp-build", Generation: 2, CreationTimestamp: metav1.NewTime(youngPod)},
		Spec:       appsv1.DeploymentSpec{Replicas: &d, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "buildkitd"}}},
		Status:     appsv1.DeploymentStatus{Replicas: 2, UpdatedReplicas: 1, ReadyReplicas: 1, ObservedGeneration: 1},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Young pod: no pods in fake client yet, so pod age falls back to
	// Deployment.CreationTimestamp which is young -> Provisioning.
	phase, msg := computePersistentWorkloadsReady(ctx, client, spec)
	if phase != PhaseProvisioning {
		t.Errorf("workload phase = %s, want Provisioning (msg: %s)", phase, msg)
	}
	// phaseFor should elevate to Updating since UpdatedAt > CreatedAt.
	finalPhase, finalMsg := phaseFor(spec, phase, msg)
	if finalPhase != PhaseUpdating {
		t.Errorf("phaseFor: phase = %s, want Updating (msg: %s)", finalPhase, finalMsg)
	}
}

// TestStatefulSetUpdatedReplicas: OnDelete StatefulSets (the agent) don't gate
// readiness on updatedReplicas -- a pending restart is reported separately --
// while RollingUpdate StatefulSets (capability charts) must be fully updated.
func TestStatefulSetUpdatedReplicas(t *testing.T) {
	onDelete := &appsv1.StatefulSet{
		Spec:   appsv1.StatefulSetSpec{UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType}},
		Status: appsv1.StatefulSetStatus{UpdatedReplicas: 0, ReadyReplicas: 1},
	}
	if got := statefulSetUpdatedReplicas(onDelete, 1); got != 1 {
		t.Errorf("OnDelete with a pending restart: updatedReplicas = %d, want 1 (not gating)", got)
	}
	rolling := &appsv1.StatefulSet{
		Spec:   appsv1.StatefulSetSpec{UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: appsv1.RollingUpdateStatefulSetStrategyType}},
		Status: appsv1.StatefulSetStatus{UpdatedReplicas: 0, ReadyReplicas: 2},
	}
	if got := statefulSetUpdatedReplicas(rolling, 2); got != 0 {
		t.Errorf("RollingUpdate mid-rollout: updatedReplicas = %d, want 0", got)
	}
	state := workloadState{replicas: 2, generation: 3, observedGeneration: 3, updatedReplicas: statefulSetUpdatedReplicas(rolling, 2), readyReplicas: 2}
	if phase, _ := workloadStatePhase(context.Background(), fake.NewSimpleClientset(), state); phase == PhaseRunning {
		t.Errorf("RollingUpdate StatefulSet with 0/2 updated replicas reported Running")
	}
}

func newFakeClient(t *testing.T, objs ...runtime.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	return fakeclient.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(objs...).Build()
}

// TestControllerPersistentWorkloadsNoCachedNamespaceGet verifies that
// controllerPersistentWorkloads reads namespaces via the uncached clientset
// and not through the cached workloadClient (#419). The cached client here
// has no Namespace objects, so a cached Get would fail. The k8s clientset
// has the Namespace, so the test passes only if the uncached path is taken.
func TestControllerPersistentWorkloadsNoCachedNamespaceGet(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	agentReady := func() *appsv1.StatefulSet {
		r := int32(1)
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "dev-01", Namespace: "hive-bcdfghjklmnp", Generation: 1, CreationTimestamp: metav1.NewTime(now)},
			Spec: appsv1.StatefulSetSpec{
				Replicas: &r,
				Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}},
			},
			Status: appsv1.StatefulSetStatus{Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, ObservedGeneration: 1},
		}
	}

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	// k8s clientset has the namespace and the agent StatefulSet.
	k8sClient := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp"}},
		agentReady(),
	)

	// workloadClient (cached) has only the StatefulSet, no Namespace.
	// If the code path used p.workloadClient.Get() for the Namespace,
	// it would fail with a cache error. Since we use the uncached
	// clientset, the Namespace lookup succeeds.
	ctrlClient := newFakeClient(t, agentReady())

	p := &Provisioner{
		k8s:            k8sClient,
		workloadClient: ctrlClient,
	}

	states, missing, err := controllerPersistentWorkloads(ctx, p, spec)
	if err != nil {
		t.Fatalf("controllerPersistentWorkloads: %v", err)
	}
	if missing != "" {
		t.Fatalf("unexpected missing: %s", missing)
	}
	if len(states) != 1 {
		t.Fatalf("expected 1 workload state, got %d", len(states))
	}
	if states[0].workloadKind.name != "dev-01" {
		t.Errorf("workload name = %q, want %q", states[0].workloadKind.name, "dev-01")
	}
}

// TestControllerPersistentWorkloadsNotFoundNamespace verifies that when the
// namespace doesn't exist in the clientset either, the NotFound path returns
// the expected "namespace not created yet" message (#419).
func TestControllerPersistentWorkloadsNotFoundNamespace(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	// k8s clientset has nothing -- no namespace, no workloads.
	k8sClient := fake.NewSimpleClientset()

	p := &Provisioner{
		k8s: k8sClient,
	}

	_, missing, err := controllerPersistentWorkloads(ctx, p, spec)
	if err != nil {
		t.Fatalf("controllerPersistentWorkloads: %v", err)
	}
	if !strings.Contains(missing, "namespace not created yet") {
		t.Errorf("missing = %q, want substring %q", missing, "namespace not created yet")
	}
}

func TestControllerCapabilityWorkloadOwnership(t *testing.T) {
	ctx := context.Background()
	now := metav1.NewTime(time.Now().Add(-10 * time.Minute))
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentOpenCode, WorkloadName: "dev-01", Capabilities: map[string]json.RawMessage{"k8s-sandbox": json.RawMessage(`{}`)}}
	sandboxNS := spec.sandboxNamespace()
	replicas := int32(1)
	readyAgent := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: spec.workloadName(), Namespace: spec.Namespace, Generation: 1}, Spec: appsv1.StatefulSetSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "agent"}}}, Status: appsv1.StatefulSetStatus{ObservedGeneration: 1, UpdatedReplicas: 1, ReadyReplicas: 1}}

	newDeployment := func(name string, labels, annotations map[string]string) *appsv1.Deployment {
		replicas := int32(1)
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: sandboxNS, Labels: labels, Annotations: annotations, Generation: 1, CreationTimestamp: now},
			Spec:       appsv1.DeploymentSpec{Replicas: &replicas, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}}},
			Status:     appsv1.DeploymentStatus{ObservedGeneration: 1, UpdatedReplicas: 1},
		}
	}

	cases := []struct {
		name        string
		labels      map[string]string
		annotations map[string]string
		wantPhase   Phase
		wantReason  string
	}{
		{name: "agent-created with instance label", labels: map[string]string{instanceIDLabel: spec.ID}, wantPhase: PhaseRunning},
		{name: "agent-created without instance label", wantPhase: PhaseRunning},
		{name: "different Helm release", labels: map[string]string{instanceIDLabel: spec.ID}, annotations: map[string]string{"meta.helm.sh/release-name": "agent-release", "meta.helm.sh/release-namespace": sandboxNS}, wantPhase: PhaseRunning},
		{name: "AgentHive capability Helm release", labels: map[string]string{instanceIDLabel: spec.ID}, annotations: map[string]string{"meta.helm.sh/release-name": sandboxNS, "meta.helm.sh/release-namespace": sandboxNS}, wantPhase: PhaseDegraded, wantReason: "sandbox-workload: 0/1 replicas ready"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workload := newDeployment("sandbox-workload", tc.labels, tc.annotations)
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: sandboxNS, Labels: map[string]string{instanceIDLabel: spec.ID}}}
			agentNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}
			k8s := fake.NewSimpleClientset(agentNS, ns, readyAgent, workload)
			var sandboxCapability v1alpha1.AgentCapability
			for _, seed := range capabilityseeds.Seeds() {
				if seed.ID == "k8s-sandbox" {
					if err := yaml.Unmarshal([]byte(seed.YAML), &sandboxCapability); err != nil {
						t.Fatal(err)
					}
					break
				}
			}
			capabilityClient := newRendererClient(t, &sandboxCapability, readyAgent, workload)
			p := &Provisioner{k8s: k8s, workloadClient: capabilityClient, extensionRenderer: NewExtensionRenderer(capabilityClient, "agenthive")}
			phase, message := computePersistentWorkloadsReadyController(ctx, p, spec)
			if phase != tc.wantPhase {
				t.Fatalf("phase = %s, want %s (message: %s)", phase, tc.wantPhase, message)
			}
			if tc.wantReason != "" && !strings.Contains(message, tc.wantReason) {
				t.Errorf("message %q does not contain %q", message, tc.wantReason)
			}
			got, err := k8s.AppsV1().Deployments(sandboxNS).Get(ctx, workload.Name, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got.Labels[instanceIDLabel] != tc.labels[instanceIDLabel] {
				t.Errorf("instance label after status check = %q, want %q", got.Labels[instanceIDLabel], tc.labels[instanceIDLabel])
			}
		})
	}
}

// TestPhaseForStopped covers the stop/start phase transitions in phaseFor.
func TestPhaseForStopped(t *testing.T) {
	now := time.Now()
	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	// Running normally.
	phase, msg := phaseFor(spec, PhaseRunning, "")
	if phase != PhaseRunning {
		t.Errorf("running: phase = %s, want Running (msg: %s)", phase, msg)
	}

	// Request in-flight, Stopped=true → Stopping
	spec.RequestID = "req-stop"
	spec.ObservedRequest = ""
	spec.Stopped = true
	phase, msg = phaseFor(spec, PhaseRunning, "")
	if phase != PhaseStopping {
		t.Errorf("stopping: phase = %s, want Stopping (msg: %s)", phase, msg)
	}
	if msg != "shutting down" {
		t.Errorf("stopping message = %q, want %q", msg, "shutting down")
	}

	// Request observed, Stopped=true → Stopped
	spec.ObservedRequest = spec.RequestID
	phase, msg = phaseFor(spec, PhaseRunning, "")
	if phase != PhaseStopped {
		t.Errorf("stopped: phase = %s, want Stopped (msg: %s)", phase, msg)
	}
	if msg != "stopped" {
		t.Errorf("stopped message = %q, want %q", msg, "stopped")
	}

	// Stopped=false, workload Stopped → Starting (workload caught up)
	spec.Stopped = false
	spec.RequestID = "req-start"
	spec.ObservedRequest = ""
	phase, msg = phaseFor(spec, PhaseStopped, "")
	if phase != PhaseStarting {
		t.Errorf("starting (workload stopped): phase = %s, want Starting (msg: %s)", phase, msg)
	}
	if msg != "starting" {
		t.Errorf("starting message = %q, want %q", msg, "starting")
	}

	// Request in-flight, Stopped=false, workload Running → Updating (not Starting)
	phase, msg = phaseFor(spec, PhaseRunning, "")
	if phase != PhaseUpdating {
		t.Errorf("updating: phase = %s, want Updating (msg: %s)", phase, msg)
	}
}

// TestPhaseForZeroReplicasNotRunning verifies that zero replicas on a
// non-stopped agent is never Running — it should be Starting (the workload
// phase is Stopped, so phaseFor returns Starting). This is the fix for the
// baseline bug where zero replicas was incorrectly reported as Running.
func TestPhaseForZeroReplicasNotRunning(t *testing.T) {
	now := time.Now()
	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
		Stopped: false,
	}

	// Workload phase is Stopped (zero replicas) but agent is not stopped → Starting
	phase, msg := phaseFor(spec, PhaseStopped, "")
	if phase != PhaseStarting {
		t.Errorf("zero replicas, not stopped: phase = %s, want Starting (msg: %s)", phase, msg)
	}
}

func TestComputeStatusCloneProgress(t *testing.T) {
	ctx := context.Background()
	ns := "hive-clone-progress"
	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: ns,
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		Provisioning: true, Repos: []RepoSpec{{URL: "git@github.com:example/repo.git"}},
	}
	started := metav1.NewTime(time.Now().Add(-80 * time.Second))

	tests := []struct {
		name      string
		podStatus corev1.PodStatus
		wantPhase Phase
		wantMsg   string
	}{
		{
			name: "waiting for volumes",
			podStatus: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{
				Type: corev1.PodScheduled, Status: corev1.ConditionFalse,
				Message: "0/1 nodes are available: pod has unbound immediate PersistentVolumeClaims",
			}}},
			wantPhase: PhaseProvisioning,
			wantMsg:   "creating: waiting for volumes",
		},
		{
			name: "pulling images",
			podStatus: corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: []corev1.ContainerStatus{{
				Name: "setup", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}},
			}}},
			wantPhase: PhaseProvisioning,
			wantMsg:   "creating: pulling images",
		},
		{
			name: "cloning",
			podStatus: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}},
			}}},
			wantPhase: PhaseProvisioning,
			wantMsg:   "creating: cloning repositories (1m2",
		},
		{
			name: "clone finished falls back to the generic message",
			podStatus: corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}},
			}}},
			wantPhase: PhaseProvisioning,
			wantMsg:   "being created",
		},
		{
			name: "clone failed",
			podStatus: corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 128}},
			}}},
			wantPhase: PhaseProvisioning,
			wantMsg:   "creating: failed (exit 128)",
		},
		{
			name: "image pull backoff",
			podStatus: corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
				Name: "clone", Image: "example/agent-tools:v1", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
			}}},
			wantPhase: PhaseProvisioning,
			wantMsg:   "creating: pulling images failed: ImagePullBackOff (example/agent-tools:v1)",
		},
		{
			name:      "no clone pod",
			podStatus: corev1.PodStatus{},
			wantPhase: PhaseProvisioning,
			wantMsg:   "being created",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var objects []runtime.Object
			if tt.podStatus.Phase != "" {
				objects = append(objects, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
					Name: "clone-pod", Namespace: ns,
					Labels: map[string]string{"job-name": ns + "-clone-repo"},
				}, Status: tt.podStatus})
			}
			client := fake.NewSimpleClientset(objects...)
			phase, msg := computeStatus(ctx, client, spec)
			if phase != tt.wantPhase {
				t.Errorf("phase = %s, want %s", phase, tt.wantPhase)
			}
			if !strings.Contains(msg, tt.wantMsg) {
				t.Errorf("message = %q, want it to contain %q", msg, tt.wantMsg)
			}
		})
	}
}

// An agent without repositories has no clone hook: computeStatus must not
// list pods for it at all (#834).
func TestComputeStatusNoReposSkipsCloneLookup(t *testing.T) {
	client := fake.NewSimpleClientset()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-norepo", AgentType: AgentOpenCode, WorkloadName: "dev-01", Provisioning: true}
	if _, msg := computeStatus(context.Background(), client, spec); !strings.Contains(msg, "being created") {
		t.Fatalf("message = %q, want the generic message", msg)
	}
	for _, a := range client.Actions() {
		if a.GetResource().Resource == "pods" {
			t.Fatalf("unexpected pod read for an agent without repositories: %v", a)
		}
	}
}
