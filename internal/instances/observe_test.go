package instances

import (
	"context"
	"errors"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func observeTestInstance(t *testing.T, p *Provisioner, client *fake.Clientset, spec StoredSpec, steps []v1alpha1.Step) {
	t.Helper()
	ctx := context.Background()
	createTestCR(t, p, spec, 1, "req-1")
	if err := p.store.UpdateStatus(ctx, spec.ID, func(s *v1alpha1.AgentInstanceStatus) {
		now := metav1.Now()
		s.CreatedAt, s.ObservedRequest, s.ObservedGeneration, s.Steps = &now, "req-1", 1, steps
		s.TaskStatus = spec.TaskStatus
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

// observe writes the workload's phase, the combined phase, the Applied and
// Ready conditions, finishes the apply's pod-ready step, and labels a
// StatefulSet created before the chart set the instance-ID label.
func TestObservePersistentInstance(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, WorkloadName: "claude-01"}
	observeTestInstance(t, p, client, spec, []v1alpha1.Step{{Name: stepRelease, State: v1alpha1.StepDone}, {Name: stepPodReady, State: v1alpha1.StepRunning}})
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: spec.Namespace},
		Spec:       appsv1.StatefulSetSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "claude"}}},
		Status: appsv1.StatefulSetStatus{
			Replicas:        1,
			UpdatedReplicas: 1,
			ReadyReplicas:   0,
		},
	}
	if _, err := client.AppsV1().StatefulSets(spec.Namespace).Create(ctx, sts, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := p.observe(ctx, spec.ID); err != nil {
		t.Fatal(err)
	}
	cr, _ := p.store.GetCR(ctx, spec.ID)
	if cr.Status.WorkloadPhase != string(PhaseDegraded) || cr.Status.Phase != string(PhaseDegraded) {
		t.Fatalf("not ready yet: workload %q, phase %q", cr.Status.WorkloadPhase, cr.Status.Phase)
	}
	if c := meta.FindStatusCondition(cr.Status.Conditions, ConditionReady); c == nil || c.Status != metav1.ConditionFalse {
		t.Fatalf("Ready = %+v, want False", c)
	}
	if c := meta.FindStatusCondition(cr.Status.Conditions, ConditionApplied); c == nil || c.Status != metav1.ConditionTrue {
		t.Fatalf("Applied = %+v, want True", c)
	}
	got, _ := client.AppsV1().StatefulSets(spec.Namespace).Get(ctx, "claude-01", metav1.GetOptions{})
	if got.Labels[instanceIDLabel] != spec.ID {
		t.Fatalf("StatefulSet labels = %v, want the instance ID", got.Labels)
	}

	got.Status.ReadyReplicas = 1
	got.Status.ObservedGeneration = got.Generation
	if _, err := client.AppsV1().StatefulSets(spec.Namespace).UpdateStatus(ctx, got, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.observe(ctx, spec.ID); err != nil {
		t.Fatal(err)
	}
	cr, _ = p.store.GetCR(ctx, spec.ID)
	if cr.Status.Phase != string(PhaseRunning) {
		t.Fatalf("phase = %q, want Running", cr.Status.Phase)
	}
	if c := meta.FindStatusCondition(cr.Status.Conditions, ConditionReady); c.Status != metav1.ConditionTrue {
		t.Fatalf("Ready = %+v, want True", c)
	}
	if st := cr.Status.Steps[1]; st.State != v1alpha1.StepDone || st.FinishedAt == nil {
		t.Fatalf("pod-ready step = %+v, want Done", st)
	}

	// The API reads the phase from status: no cluster lookup needed.
	inst, err := p.Get(ctx, spec.ID)
	if err != nil || inst.Phase != PhaseRunning || len(inst.Steps) != 2 || len(inst.Conditions) != 3 {
		t.Fatalf("Get = %+v, %v", inst, err)
	}
	empty := &Provisioner{k8s: fake.NewSimpleClientset()} // no namespace, no StatefulSet
	if phase, _ := computeStatus(ctx, empty.k8s, crToSpec(cr)); phase != PhaseRunning {
		t.Fatalf("computeStatus from status = %s, want Running", phase)
	}
}

// A task's result is captured when its Job finishes, from the Job and its
// pod's log -- what TaskWatcher used to poll for.
func TestObserveCapturesTaskResult(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "job", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "task", TaskStatus: "Running", WorkloadName: "claude-01"}
	observeTestInstance(t, p, client, spec, []v1alpha1.Step{{Name: stepPodStarting, State: v1alpha1.StepDone}, {Name: stepTaskRunning, State: v1alpha1.StepRunning}})
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace}, Status: batchv1.JobStatus{Succeeded: 1}}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "task-pod", Namespace: spec.Namespace, Labels: map[string]string{"job-name": spec.taskJobName()}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{StartedAt: metav1.Now()}}}}}}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := p.observe(ctx, spec.ID); err != nil {
		t.Fatal(err)
	}
	got, err := p.store.Get(ctx, "job")
	if err != nil {
		t.Fatal(err)
	}
	// The fake clientset's pod log is the fixed string "fake logs".
	if got.TaskStatus != "Succeeded" || got.TaskOutput != "fake logs" || got.TaskCompletedAt == nil {
		t.Fatalf("task result = %q / %q / %v", got.TaskStatus, got.TaskOutput, got.TaskCompletedAt)
	}
	cr, _ := p.store.GetCR(ctx, spec.ID)
	if cr.Status.Phase != string(PhaseSucceeded) || cr.Status.Steps[0].State != v1alpha1.StepDone {
		t.Fatalf("phase %q, step %+v", cr.Status.Phase, cr.Status.Steps[0])
	}
	j, _ := client.BatchV1().Jobs(spec.Namespace).Get(ctx, job.Name, metav1.GetOptions{})
	if j.Labels[instanceIDLabel] != spec.ID {
		t.Fatalf("Job labels = %v", j.Labels)
	}
}

func TestUpdateTaskStartupStepStates(t *testing.T) {
	runningPod := &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodPending}}
	failedPod := &corev1.Pod{Status: corev1.PodStatus{Phase: corev1.PodFailed, Reason: "InitFailed"}}
	items := []v1alpha1.StepItem{{Name: "agent-tools-copy", State: v1alpha1.StepRunning}}
	tests := []struct {
		name        string
		pod         *corev1.Pod
		items       []v1alpha1.StepItem
		started     bool
		wantPod     v1alpha1.StepState
		wantTask    v1alpha1.StepState
		wantError   string
		wantItemLen int
		workload    Phase
		workloadMsg string
	}{
		{name: "job active while init is running", pod: runningPod, items: items, wantPod: v1alpha1.StepRunning, wantTask: v1alpha1.StepPending, wantItemLen: 1},
		{name: "agent started", pod: runningPod, items: items, started: true, wantPod: v1alpha1.StepDone, wantTask: v1alpha1.StepDone, wantItemLen: 1},
		{name: "init failed", pod: failedPod, items: []v1alpha1.StepItem{{Name: "agent-tools-copy", State: v1alpha1.StepFailed, Error: "CopyFailed"}}, wantPod: v1alpha1.StepFailed, wantTask: v1alpha1.StepSkipped, wantError: "CopyFailed", wantItemLen: 1},
		{name: "pod absent", wantPod: v1alpha1.StepRunning, wantTask: v1alpha1.StepPending},
		{name: "job failed without a pod", workload: PhaseFailed, workloadMsg: "Job exceeded its active deadline", wantPod: v1alpha1.StepFailed, wantTask: v1alpha1.StepSkipped, wantError: "Job exceeded its active deadline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			steps := []v1alpha1.Step{{Name: stepPodStarting, State: v1alpha1.StepRunning}, {Name: stepTaskRunning, State: v1alpha1.StepPending}}
			updateTaskStartupStepStates(steps, tt.items, tt.pod, tt.started, tt.workload, tt.workloadMsg)
			if steps[0].State != tt.wantPod || steps[1].State != tt.wantTask || steps[0].Error != tt.wantError || len(steps[0].Items) != tt.wantItemLen {
				t.Fatalf("steps = %+v, want pod=%s task=%s error=%q items=%d", steps, tt.wantPod, tt.wantTask, tt.wantError, tt.wantItemLen)
			}
		})
	}

	if names := updateStepNames("persistent"); names[len(names)-1] != stepPodReady {
		t.Fatalf("persistent final step = %q, want %q", names[len(names)-1], stepPodReady)
	}
	for _, name := range updateStepNames("persistent") {
		if name == stepPodStarting || name == stepTaskRunning {
			t.Fatalf("persistent steps unexpectedly include task step %q", name)
		}
	}
}

func TestStepRecorder(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	createTestCR(t, p, spec, 1, "req-1")

	steps := p.newSteps(ctx, spec.ID, "req-1", false, stepCapabilityNamespaces, stepCredentials, stepRelease)
	cr, _ := p.store.GetCR(ctx, spec.ID)
	if cr.Status.Phase != string(PhaseUpdating) || cr.Status.StepsRequest != "req-1" || len(cr.Status.Steps) != 3 || cr.Status.Steps[0].State != v1alpha1.StepPending {
		t.Fatalf("start: phase %q, steps %+v", cr.Status.Phase, cr.Status.Steps)
	}
	steps.skip(stepCapabilityNamespaces)
	if err := steps.run(ctx, stepCredentials, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := steps.run(ctx, stepRelease, func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("run err = %v", err)
	}
	cr, _ = p.store.GetCR(ctx, spec.ID)
	want := []v1alpha1.StepState{v1alpha1.StepSkipped, v1alpha1.StepDone, v1alpha1.StepFailed}
	for i, st := range cr.Status.Steps {
		if st.State != want[i] {
			t.Fatalf("step %d = %+v, want %s", i, st, want[i])
		}
	}
	if cr.Status.Steps[2].Error != "boom" || cr.Status.Steps[2].StartedAt == nil || cr.Status.Steps[2].FinishedAt == nil {
		t.Fatalf("failed step = %+v", cr.Status.Steps[2])
	}
}

// A status update that changes nothing isn't written: observe runs on
// every workload event, and each write would otherwise bump the CR.
func TestUpdateStatusSkipsNoOp(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude}
	createTestCR(t, p, spec, 1, "")
	set := func(s *v1alpha1.AgentInstanceStatus) { s.Phase = "Running" }
	if err := p.store.UpdateStatus(ctx, spec.ID, set); err != nil {
		t.Fatal(err)
	}
	dyn := p.store.dyn.(*dynamicfake.FakeDynamicClient)
	dyn.ClearActions()
	if err := p.store.UpdateStatus(ctx, spec.ID, set); err != nil {
		t.Fatal(err)
	}
	for _, a := range dyn.Actions() {
		if a.GetVerb() == "update" {
			t.Fatalf("a no-op status update was written: %v", a)
		}
	}
}

func TestWorkloadToInstance(t *testing.T) {
	p, _ := newReconcileTestProvisioner(t)
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "claude-01", Namespace: "hive-x", Labels: map[string]string{instanceIDLabel: "bcdfghjklmnp"}}}
	got := p.instanceFor(sts)
	if len(got) != 1 || got[0].Name != "bcdfghjklmnp" || got[0].Namespace != storeTestNS {
		t.Fatalf("mapped to %+v", got)
	}
	unlabelled := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "x"}}
	if got := p.instanceFor(unlabelled); got != nil {
		t.Fatalf("unlabelled object mapped to %+v", got)
	}
}

func TestObserveTaskPodProgressWritesChangesAndClears(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	spec := StoredSpec{Name: "job", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "task", TaskStatus: "Running", WorkloadName: "claude-01"}
	observeTestInstance(t, p, client, spec, nil)
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace}, Status: batchv1.JobStatus{Active: 1}}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	startedAt := metav1.NewTime(metav1.Now().Add(-time.Minute))
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "task-pod", Namespace: spec.Namespace, CreationTimestamp: metav1.Now(), Labels: map[string]string{"job-name": spec.taskJobName()}},
		Spec:       corev1.PodSpec{InitContainers: []corev1.Container{{Name: "agent-tools-copy"}}},
		Status:     corev1.PodStatus{InitContainerStatuses: []corev1.ContainerStatus{{Name: "agent-tools-copy", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: startedAt}}}}},
	}
	if _, err := client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := p.observe(ctx, spec.ID); err != nil {
		t.Fatal(err)
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil || cr.Status.TaskPod == nil || cr.Status.TaskPod.CurrentInitContainer != "agent-tools-copy" {
		t.Fatalf("first observation taskPod = %+v, err %v", cr.Status.TaskPod, err)
	}
	dyn := p.store.dyn.(*dynamicfake.FakeDynamicClient)
	countTaskPodStatusWrites := func() int {
		n := 0
		for _, action := range dyn.Actions() {
			if action.GetVerb() == "update" && action.GetSubresource() == "status" {
				n++
			}
		}
		return n
	}
	firstWrites := countTaskPodStatusWrites()
	if firstWrites == 0 {
		t.Fatal("first task pod progress observation did not write status")
	}
	dyn.ClearActions()
	if err := p.observe(ctx, spec.ID); err != nil {
		t.Fatal(err)
	}
	if writes := countTaskPodStatusWrites(); writes != 1 {
		t.Fatalf("unchanged progress status writes = %d, want only the regular observer write", writes)
	}

	pod, err = client.CoreV1().Pods(spec.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}}}}
	if _, err := client.CoreV1().Pods(spec.Namespace).UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.observe(ctx, spec.ID); err != nil {
		t.Fatal(err)
	}
	cr, err = p.store.GetCR(ctx, spec.ID)
	if err != nil || cr.Status.TaskPod != nil || cr.Status.TaskStartedAt == nil {
		t.Fatalf("after agent start taskPod = %+v, taskStartedAt = %v, err %v", cr.Status.TaskPod, cr.Status.TaskStartedAt, err)
	}
}

func TestObserveResultRequeuesTaskUntilAgentStarts(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	spec := StoredSpec{Name: "job", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", AgentType: AgentClaude, Mode: "task", TaskStatus: "Running", WorkloadName: "claude-01"}
	observeTestInstance(t, p, client, spec, nil)
	res, err := p.observeResult(context.Background(), spec.ID)
	if err != nil || res.RequeueAfter != unhealthyRecheck {
		t.Fatalf("task without pod requeue = %v, %v; want %v", res.RequeueAfter, err, unhealthyRecheck)
	}
}
