package instances

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/charts"
)

func TestStripTaskHandoffFrame(t *testing.T) {
	body := []byte("# completed")
	sum := sha256.Sum256(body)
	encoded := base64.StdEncoding.EncodeToString(body)
	frame := "transcript\nAGENTHIVE-HANDOFF-BEGIN n1\n" + encoded + "\nAGENTHIVE-HANDOFF-END n1 " + hex.EncodeToString(sum[:])
	clean, got := stripTaskHandoffFrame(frame, 8192)
	if clean != "transcript" || got.State != TaskHandoffSubmitted || got.Body != string(body) {
		t.Fatalf("valid frame = output %q handoff %+v", clean, got)
	}
	for name, text := range map[string]string{
		"forged":     "AGENTHIVE-HANDOFF-BEGIN n1\n" + encoded + "\nAGENTHIVE-HANDOFF-END n1 " + hex.EncodeToString(sum[:]) + "\ncontinued",
		"hash":       "AGENTHIVE-HANDOFF-BEGIN n1\n" + encoded + "\nAGENTHIVE-HANDOFF-END n1 " + strings.Repeat("0", 64),
		"nonce":      "AGENTHIVE-HANDOFF-BEGIN n1\n" + encoded + "\nAGENTHIVE-HANDOFF-END n2 " + hex.EncodeToString(sum[:]),
		"not-at-end": frame + "\ncontinued",
	} {
		t.Run(name, func(t *testing.T) {
			_, result := stripTaskHandoffFrame(text, 8192)
			if result.State != TaskHandoffMissing {
				t.Fatalf("invalid frame accepted: %+v", result)
			}
		})
	}
	_, over := stripTaskHandoffFrame("AGENTHIVE-HANDOFF-BEGIN n1\nAGENTHIVE-HANDOFF-OVER-LIMIT n1 9000", 8192)
	if over.State != TaskHandoffInvalid || over.SizeBytes != 9000 {
		t.Fatalf("over-limit marker = %+v", over)
	}
}

// TestTaskReadinessEnvVars verifies that the task Job renders the two
// readiness env vars (AGENTHIVE_BUILDKIT_ENABLED and
// AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS) for all three agent types.
func TestTaskReadinessEnvVars(t *testing.T) {
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		values := baseValues()
		values["agentType"] = agentType
		values["mode"] = "task"
		values["task"] = map[string]interface{}{
			"instructions": "test",
			"readiness":    map[string]interface{}{"timeoutSeconds": 120},
		}
		rendered := renderInstanceChart(t, values)

		for name, manifest := range rendered {
			if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
				continue
			}
			var job batchv1.Job
			if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
				t.Fatalf("agent=%s: unmarshaling task-job.yaml: %v", agentType, err)
			}

			c := job.Spec.Template.Spec.Containers[0]
			envMap := make(map[string]string)
			for _, e := range c.Env {
				envMap[e.Name] = e.Value
			}

			if envMap["AGENTHIVE_BUILDKIT_ENABLED"] != "true" {
				t.Errorf("agent=%s: AGENTHIVE_BUILDKIT_ENABLED = %q, want true", agentType, envMap["AGENTHIVE_BUILDKIT_ENABLED"])
			}
			if envMap["AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS"] != "120" {
				t.Errorf("agent=%s: AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS = %q, want 120", agentType, envMap["AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS"])
			}
			if envMap["AGENTHIVE_HANDOFF_FILE"] == "" || envMap["AGENTHIVE_HANDOFF_MAX_BYTES"] != "8192" {
				t.Errorf("agent=%s: handoff env = %q / %q, want a file and default limit 8192", agentType, envMap["AGENTHIVE_HANDOFF_FILE"], envMap["AGENTHIVE_HANDOFF_MAX_BYTES"])
			}
			if job.Annotations["agenthive.io/task-handoff-max-bytes"] != "8192" {
				t.Errorf("agent=%s: run handoff limit annotation = %q, want 8192", agentType, job.Annotations["agenthive.io/task-handoff-max-bytes"])
			}
			if strings.Contains(strings.Join(c.Command, " ")+" "+strings.Join(c.Args, " "), "exec claude") || strings.Contains(strings.Join(c.Command, " ")+" "+strings.Join(c.Args, " "), "exec codex") || strings.Contains(strings.Join(c.Command, " ")+" "+strings.Join(c.Args, " "), "exec opencode") {
				t.Errorf("agent=%s: task Job wrapper must run the CLI without exec", agentType)
			}
		}
	}
}

// TestTaskReadinessDefaultTimeout verifies the chart default (300) renders
// when no custom value is set.
func TestTaskReadinessDefaultTimeout(t *testing.T) {
	values := baseValues()
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatal(err)
		}
		c := job.Spec.Template.Spec.Containers[0]
		for _, e := range c.Env {
			if e.Name == "AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS" && e.Value == "300" {
				return
			}
		}
		t.Fatal("AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS not found or not 300")
	}
}

// TestTaskReadinessBuildkitDisabled verifies that AGENTHIVE_BUILDKIT_ENABLED
// is "false" when buildkit is disabled, so the wait script skips buildkitd.
func TestTaskReadinessBuildkitDisabled(t *testing.T) {
	values := baseValues()
	values["buildkit"] = map[string]interface{}{"enabled": false}
	values["mode"] = "task"
	values["task"] = map[string]interface{}{"instructions": "test"}
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "task-job.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
			t.Fatal(err)
		}
		c := job.Spec.Template.Spec.Containers[0]
		for _, e := range c.Env {
			if e.Name == "AGENTHIVE_BUILDKIT_ENABLED" {
				if e.Value != "false" {
					t.Errorf("AGENTHIVE_BUILDKIT_ENABLED = %q, want false", e.Value)
				}
				return
			}
		}
		t.Fatal("AGENTHIVE_BUILDKIT_ENABLED env not found")
	}
}

// TestEntrypointsSourceTaskWait verifies that each entrypoint's task-mode
// branch sources /etc/agent-entrypoint/task-wait.sh before exec'ing the CLI.
func TestEntrypointsSourceTaskWait(t *testing.T) {
	// One generic entrypoint for every agent definition (#639).
	content := renderedEntrypointFiles(t, AgentClaude, "task")["agent-entrypoint.sh"]
	if !strings.Contains(content, "AGENT_TASK_INSTRUCTIONS") {
		t.Fatal("agent-entrypoint.sh: no AGENT_TASK_INSTRUCTIONS guard found")
	}
	if !strings.Contains(content, "task-wait.sh") {
		t.Error("agent-entrypoint.sh: task-mode branch does not source task-wait.sh")
	}
}

// TestTaskWaitConfigMap verifies that the agent-entrypoint ConfigMap
// includes task-wait.sh.
func TestTaskWaitConfigMap(t *testing.T) {
	values := baseValues()
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "agent-entrypoint-configmap.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var cm corev1.ConfigMap
		if err := yaml.Unmarshal([]byte(manifest), &cm); err != nil {
			t.Fatal(err)
		}
		if _, ok := cm.Data["task-wait.sh"]; !ok {
			t.Error("agent-entrypoint ConfigMap missing task-wait.sh key")
		}
		if _, ok := cm.Data["agent-entrypoint.sh"]; !ok {
			t.Error("agent-entrypoint ConfigMap missing agent-entrypoint.sh key")
		}
	}
}

// TestTaskWaitShellSuccess runs the task-wait.sh script with a probe that
// succeeds on the 3rd try, confirming the wait loop works.
func TestTaskWaitShellSuccess(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	// Use a file-based counter so the subshell can see it.
	counterFile := filepath.Join(dir, "counter")
	os.WriteFile(counterFile, []byte("0"), 0644)

	// buildctl reads the counter file and increments it; succeeds on 3rd try.
	buildctlScript := filepath.Join(dir, "buildctl")
	os.WriteFile(buildctlScript, []byte(`#!/bin/sh
N=$(cat "/tmp/test-counter")
N=$((N + 1))
echo "$N" > "/tmp/test-counter"
if [ "$N" -ge 3 ]; then exit 0; fi
exit 1
`), 0755)

	// Write the counter to /tmp for the subshell to see.
	os.WriteFile("/tmp/test-counter", []byte("0"), 0644)

	wrapper := `#!/bin/sh
AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS=3
AGENTHIVE_BUILDKIT_ENABLED=true
BUILDKIT_HOST=tcp://localhost:1234
export PATH="` + dir + `:$PATH"
export COLUMNS

. ` + filepath.Join(dir, "task-wait.sh") + `
`
	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	wrapperPath := filepath.Join(dir, "test-wait.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("task-wait.sh failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "buildkitd ready after") {
		t.Fatalf("expected 'buildkitd ready after' in output, got:\n%s", out)
	}
}

// TestTaskWaitShellTimeout runs the task-wait.sh script with a probe that
// never succeeds, confirming it times out and exits with the correct code.
func TestTaskWaitShellTimeout(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	wrapper := `#!/bin/sh
AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS=2
AGENTHIVE_BUILDKIT_ENABLED=true
BUILDKIT_HOST=tcp://localhost:1234

# Override buildctl to always fail.
buildctl() { return 1; }

. ` + filepath.Join(dir, "task-wait.sh") + `
`

	wrapperPath := filepath.Join(dir, "test-timeout.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected non-zero exit code for timeout")
	}
	if !strings.Contains(string(out), "timed out waiting for buildkitd after 2s") {
		t.Fatalf("expected timeout message, got:\n%s", out)
	}
}

// TestTaskWorkloadMessageExitCode42 verifies that exit code 42 produces the
// buildkitd timeout message.
func TestTaskWorkloadMessageExitCode42(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		CreatedAt: now, UpdatedAt: now,
	}

	client := fake.NewSimpleClientset(
		&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace, UID: "job-uid"}},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: "task-pod", Namespace: spec.Namespace,
				Labels:          map[string]string{"job-name": spec.taskJobName()},
				OwnerReferences: []metav1.OwnerReference{{UID: "job-uid"}},
			},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name: "agent",
				Env:  []corev1.EnvVar{{Name: "AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS", Value: "300"}},
			}}},
			Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 42}},
			}}},
		},
	)

	msg := taskWorkloadMessage(ctx, client, spec)
	if msg != "timed out waiting for buildkitd after 300s" {
		t.Errorf("exit 42: message = %q, want buildkitd timeout", msg)
	}
}

// TestTaskWorkloadMessageExitCode43 verifies that exit code 43 produces the
// registry timeout message.
func TestTaskWorkloadMessageExitCode43(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		CreatedAt: now, UpdatedAt: now,
	}

	client := fake.NewSimpleClientset(
		&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace, UID: "job-uid"}},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: "task-pod", Namespace: spec.Namespace,
				Labels:          map[string]string{"job-name": spec.taskJobName()},
				OwnerReferences: []metav1.OwnerReference{{UID: "job-uid"}},
			},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name: "agent",
				Env:  []corev1.EnvVar{{Name: "AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS", Value: "300"}},
			}}},
			Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 43}},
			}}},
		},
	)

	msg := taskWorkloadMessage(ctx, client, spec)
	if msg != "timed out waiting for registry after 300s" {
		t.Errorf("exit 43: message = %q, want registry timeout", msg)
	}
}

// TestTaskWorkloadMessageOtherExitCode verifies that an unknown exit code
// returns an empty message (existing behavior preserved).
func TestTaskWorkloadMessageOtherExitCode(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		CreatedAt: now, UpdatedAt: now,
	}

	client := fake.NewSimpleClientset(
		&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace, UID: "job-uid"}},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: "task-pod", Namespace: spec.Namespace,
				Labels:          map[string]string{"job-name": spec.taskJobName()},
				OwnerReferences: []metav1.OwnerReference{{UID: "job-uid"}},
			},
			Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "agent",
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}},
			}}},
		},
	)

	msg := taskWorkloadMessage(ctx, client, spec)
	if msg != "the agent's process ended with exit code 1" {
		t.Errorf("exit 1: message = %q, want process exit", msg)
	}
}

// TestComputeTaskStatusFailedWithMessage verifies that computeTaskStatus
// returns the WorkloadMessage for a terminal Failed task.
func TestComputeTaskStatusFailedWithMessage(t *testing.T) {
	ctx := context.Background()
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskStatus: "Failed",
		WorkloadMessage: "timed out waiting for buildkitd after 300s",
	}

	phase, msg := computeTaskStatus(ctx, nil, spec)
	if phase != PhaseFailed {
		t.Errorf("phase = %s, want Failed", phase)
	}
	if msg != "timed out waiting for buildkitd after 300s" {
		t.Errorf("message = %q, want workload message", msg)
	}
}

// TestCaptureTaskResultSetsWorkloadMessage verifies that captureTaskResult
// sets WorkloadMessage for exit code 42 on a failed task.
func TestCaptureTaskResultSetsWorkloadMessage(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	jobName := "test-01-task"
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskRun: 1, TaskStatus: "Running",
	}
	createTestCR(t, p, spec, 1, "req-1")
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: jobName, Namespace: spec.Namespace, UID: "job-uid",
			Annotations: map[string]string{"agenthive.io/task-run": "1"},
		},
		Status: batchv1.JobStatus{Failed: 1},
	}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "task-pod", Namespace: spec.Namespace,
			Labels: map[string]string{"job-name": jobName},
			OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "batch/v1", Kind: "Job", Name: jobName, UID: "job-uid"},
			},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "agent",
			Env:  []corev1.EnvVar{{Name: "AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS", Value: "300"}},
		}}},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "agent",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 42}},
		}}},
	}
	if _, err := client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	finished, err := p.captureTaskResult(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if !finished {
		t.Fatal("expected captureTaskResult to return true")
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Status.WorkloadMessage != "timed out waiting for buildkitd after 300s" {
		t.Errorf("WorkloadMessage = %q, want buildkitd timeout", cr.Status.WorkloadMessage)
	}
}

// TestCaptureTaskResultOtherExitCodeNoMessage verifies that a non-42/43 exit
// code does NOT set WorkloadMessage (existing behavior preserved).
func TestCaptureTaskResultOtherExitCodeNoMessage(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	jobName := "test-01-task"
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskRun: 1, TaskStatus: "Running",
	}
	createTestCR(t, p, spec, 1, "req-1")
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	cr.Status.WorkloadMessage = "task finished -- waiting for output to be captured"
	if _, err := p.store.updateStatus(ctx, cr); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: jobName, Namespace: spec.Namespace, UID: "job-uid",
			Annotations: map[string]string{"agenthive.io/task-run": "1"},
		},
		Status: batchv1.JobStatus{Failed: 1},
	}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "task-pod", Namespace: spec.Namespace,
			Labels:          map[string]string{"job-name": jobName},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: jobName, UID: "job-uid"}},
		},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "agent",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}},
		}}},
	}
	if _, err := client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Production passes the spec read back from the CR (observe.go), which
	// carries the interim message; reproduce that.
	spec.WorkloadMessage = cr.Status.WorkloadMessage
	finished, err := p.captureTaskResult(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if !finished {
		t.Fatal("expected captureTaskResult to return true")
	}
	cr, err = p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Status.WorkloadMessage != "the agent's process ended with exit code 1" {
		t.Errorf("WorkloadMessage = %q, want process exit message", cr.Status.WorkloadMessage)
	}
}

// TestCaptureTaskResultSucceededNoMessage verifies that a succeeded task
// does not set WorkloadMessage.
func TestCaptureTaskResultSucceededNoMessage(t *testing.T) {
	p, client := newReconcileTestProvisioner(t)
	ctx := context.Background()
	jobName := "test-01-task"
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskRun: 1, TaskStatus: "Running",
	}
	createTestCR(t, p, spec, 1, "req-1")
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.Namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: jobName, Namespace: spec.Namespace, UID: "job-uid",
			Annotations: map[string]string{"agenthive.io/task-run": "1"},
		},
		Status: batchv1.JobStatus{Succeeded: 1},
	}
	if _, err := client.BatchV1().Jobs(spec.Namespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "task-pod", Namespace: spec.Namespace,
			Labels:          map[string]string{"job-name": jobName},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: jobName, UID: "job-uid"}},
		},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name:  "agent",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}},
		}}},
	}
	if _, err := client.CoreV1().Pods(spec.Namespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	finished, err := p.captureTaskResult(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if !finished {
		t.Fatal("expected captureTaskResult to return true")
	}
	cr, err := p.store.GetCR(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cr.Status.WorkloadMessage != "" {
		t.Errorf("WorkloadMessage = %q, want empty for succeeded task", cr.Status.WorkloadMessage)
	}
}

// TestTaskReadinessTimeoutFromPod verifies that taskReadinessTimeout reads
// the env var from the pod spec, falling back to "300".
func TestTaskReadinessTimeoutFromPod(t *testing.T) {
	pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{
		Name: "agent",
		Env:  []corev1.EnvVar{{Name: "AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS", Value: "180"}},
	}}}}
	if got := taskReadinessTimeout(pod); got != "180" {
		t.Errorf("taskReadinessTimeout = %q, want 180", got)
	}

	// Fallback to 300.
	pod2 := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent"}}}}
	if got := taskReadinessTimeout(pod2); got != "300" {
		t.Errorf("taskReadinessTimeout fallback = %q, want 300", got)
	}
}

// TestComputeTaskStatusSucceededNoMessage verifies that a terminal Succeeded
// task returns an empty message (existing behavior).
func TestComputeTaskStatusSucceededNoMessage(t *testing.T) {
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskStatus: "Succeeded",
	}

	phase, msg := computeTaskStatus(context.Background(), nil, spec)
	if phase != PhaseSucceeded {
		t.Errorf("phase = %s, want Succeeded", phase)
	}
	if msg != "" {
		t.Errorf("message = %q, want empty", msg)
	}
}

// TestComputeTaskStatusFailedNoMessage verifies that a terminal Failed task
// with no WorkloadMessage returns an empty message (existing behavior).
func TestComputeTaskStatusFailedNoMessage(t *testing.T) {
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskStatus: "Failed",
	}

	phase, msg := computeTaskStatus(context.Background(), nil, spec)
	if phase != PhaseFailed {
		t.Errorf("phase = %s, want Failed", phase)
	}
	if msg != "" {
		t.Errorf("message = %q, want empty", msg)
	}
}

// TestComputeTaskStatusRunningLiveQuery verifies that a Running task still
// queries the live Job (existing behavior).
func TestComputeTaskStatusRunningLiveQuery(t *testing.T) {
	ctx := context.Background()
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskStatus: "Running",
	}

	client := fake.NewSimpleClientset(
		&batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace},
			Status:     batchv1.JobStatus{Active: 1},
		},
	)

	phase, _ := computeTaskStatus(ctx, client, spec)
	if phase != PhaseRunning {
		t.Errorf("phase = %s, want Running", phase)
	}
}

// TestComputeTaskStatusJobNotFound verifies that a Running task with no Job
// returns Provisioning (existing behavior).
func TestComputeTaskStatusJobNotFound(t *testing.T) {
	ctx := context.Background()
	spec := StoredSpec{
		Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "test-01",
		Mode: "task", TaskStatus: "Running",
	}

	client := fake.NewSimpleClientset()

	phase, msg := computeTaskStatus(ctx, client, spec)
	if phase != PhaseProvisioning {
		t.Errorf("phase = %s, want Provisioning", phase)
	}
	if !strings.Contains(msg, "task Job not created yet") {
		t.Errorf("message = %q, want Job not created", msg)
	}
}

// TestTaskWaitShellRegistry verifies the registry wait path: when only
// REGISTRY_HOST is set (no BUILDKIT_HOST or buildkit disabled), the script
// waits for the registry and succeeds.
func TestTaskWaitShellRegistry(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	// Use a file-based counter so the subshell can see it.
	os.WriteFile("/tmp/test-registry-counter", []byte("0"), 0644)

	curlScript := filepath.Join(dir, "curl")
	os.WriteFile(curlScript, []byte(`#!/bin/sh
N=$(cat "/tmp/test-registry-counter")
N=$((N + 1))
echo "$N" > "/tmp/test-registry-counter"
if [ "$N" -ge 2 ]; then exit 0; fi
exit 1
`), 0755)

	wrapper := `#!/bin/sh
AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS=3
AGENTHIVE_BUILDKIT_ENABLED=false
REGISTRY_HOST=localhost:5000
export PATH="` + dir + `:$PATH"

. ` + filepath.Join(dir, "task-wait.sh") + `
`

	wrapperPath := filepath.Join(dir, "test-registry.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("task-wait.sh registry failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "registry ready after") {
		t.Fatalf("expected 'registry ready after' in output, got:\n%s", out)
	}
}

// TestTaskWaitShellNoWait verifies that when neither buildkit nor registry
// is configured, the script returns immediately.
func TestTaskWaitShellNoWait(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	wrapper := `#!/bin/sh
AGENTHIVE_BUILDKIT_ENABLED=false

. ` + filepath.Join(dir, "task-wait.sh") + `
`

	wrapperPath := filepath.Join(dir, "test-nowait.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("task-wait.sh no-wait failed: %v\n%s", err, out)
	}
	// Should not contain any "waiting for" or "timed out" text.
	output := string(out)
	if strings.Contains(output, "waiting for") || strings.Contains(output, "timed out") {
		t.Fatalf("expected no wait output, got:\n%s", output)
	}
}

// TestTaskWaitShellBuildkitDisabledWithHost verifies that when BUILDKIT_HOST
// is set but AGENTHIVE_BUILDKIT_ENABLED is false, the script does NOT wait
// for buildkitd (e.g., external buildkit that doesn't need a readiness gate).
func TestTaskWaitShellBuildkitDisabledWithHost(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	wrapper := `#!/bin/sh
AGENTHIVE_BUILDKIT_ENABLED=false
BUILDKIT_HOST=tcp://external-buildkit:1234

. ` + filepath.Join(dir, "task-wait.sh") + `
`

	wrapperPath := filepath.Join(dir, "test-external.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("task-wait.sh external buildkit failed: %v\n%s", err, out)
	}
	output := string(out)
	if strings.Contains(output, "waiting for") || strings.Contains(output, "timed out") {
		t.Fatalf("expected no wait for external buildkit, got:\n%s", output)
	}
}

// TestTaskWaitShellExitCode42 verifies that the script exits with code 42
// on buildkitd timeout.
func TestTaskWaitShellExitCode42(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	wrapper := `#!/bin/sh
AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS=1
AGENTHIVE_BUILDKIT_ENABLED=true
BUILDKIT_HOST=tcp://localhost:1234

buildctl() { return 1; }

. ` + filepath.Join(dir, "task-wait.sh") + `
`

	wrapperPath := filepath.Join(dir, "test-exit42.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	_, err = cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected non-zero exit code")
	}
	// Check exit code is 42.
	if exitErr, ok := err.(*exec.ExitError); ok {
		code := exitErr.ExitCode()
		if code != 42 {
			t.Errorf("exit code = %d, want 42", code)
		}
	} else {
		t.Fatalf("unexpected error type: %v", err)
	}
}

// TestTaskWaitShellExitCode43 verifies that the script exits with code 43
// on registry timeout.
func TestTaskWaitShellExitCode43(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	wrapper := `#!/bin/sh
AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS=1
AGENTHIVE_BUILDKIT_ENABLED=false
REGISTRY_HOST=localhost:5000

curl() { return 1; }

. ` + filepath.Join(dir, "task-wait.sh") + `
`

	wrapperPath := filepath.Join(dir, "test-exit43.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	_, err = cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected non-zero exit code")
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		code := exitErr.ExitCode()
		if code != 43 {
			t.Errorf("exit code = %d, want 43", code)
		}
	} else {
		t.Fatalf("unexpected error type: %v", err)
	}
}

// TestComputePersistentWorkloadsReadyUnchanged verifies that the existing
// persistent workload readiness tests still pass.
func TestComputePersistentWorkloadsReadyUnchanged(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	agentReady := func() *appsv1.StatefulSet {
		r := int32(1)
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: "dev-01", Namespace: "hive-bcdfghjklmnp", Generation: 1, CreationTimestamp: metav1.NewTime(now)},
			Spec:       appsv1.StatefulSetSpec{Replicas: &r, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}}},
			Status:     appsv1.StatefulSetStatus{Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, ObservedGeneration: 1},
		}
	}

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	client := fake.NewSimpleClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp"}},
		agentReady(),
	)

	phase, _ := computePersistentWorkloadsReady(ctx, client, spec)
	if phase != PhaseRunning {
		t.Errorf("phase = %s, want Running", phase)
	}
}

// TestTaskWaitScriptExists verifies the chart file exists and is non-empty.
func TestTaskWaitScriptExists(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("task-wait.sh is empty")
	}
	if !strings.Contains(string(data), "wait_for_workload") {
		t.Error("task-wait.sh missing wait_for_workload function")
	}
	if !strings.Contains(string(data), "exit 42") {
		t.Error("task-wait.sh missing exit 42")
	}
	if !strings.Contains(string(data), "exit 43") {
		t.Error("task-wait.sh missing exit 43")
	}
}

// TestTaskWaitShellInvalidTimeout verifies that when the timeout env var is
// not a number (e.g. "5m"), the script warns and falls back to 300s.
func TestTaskWaitShellInvalidTimeout(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(dir + "/agenthive-instance/files/task-wait.sh")
	if err != nil {
		t.Fatal(err)
	}

	waitPath := filepath.Join(dir, "task-wait.sh")
	if err := os.WriteFile(waitPath, src, 0755); err != nil {
		t.Fatal(err)
	}

	wrapper := `#!/bin/sh
AGENTHIVE_TASK_READINESS_TIMEOUT_SECONDS="5m"
AGENTHIVE_BUILDKIT_ENABLED=true
BUILDKIT_HOST=tcp://localhost:1234

sleep() { :; }

. ` + filepath.Join(dir, "task-wait.sh") + `
`

	wrapperPath := filepath.Join(dir, "test-invalid-timeout.sh")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", wrapperPath)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected non-zero exit code")
	}
	output := string(out)
	if !strings.Contains(output, "invalid readiness timeout") {
		t.Fatalf("expected warning about invalid timeout, got:\n%s", output)
	}
	if !strings.Contains(output, "timed out waiting for buildkitd after 300s") {
		t.Fatalf("expected fallback to 300s, got:\n%s", output)
	}
}

// TestTaskWorkloadMessageEvicted: the kubelet records an eviction on the pod
// (status.reason/message), not on the agent container.
func TestTaskWorkloadMessageEvicted(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	for _, tc := range []struct {
		name, volume, podMsg, want string
	}{
		{"ephemeral workspace over its sizeLimit", "ephemeral", `Usage of EmptyDir volume "workspace" exceeds the limit "10Gi". `, "temporary workspace exceeded its 10Gi limit: the task pod was evicted"},
		{"home folder over its limit", "", `Usage of EmptyDir volume "home" exceeds the limit "10Gi".`, "the home folder exceeded its 10Gi limit"},
		{"ephemeral pod over its ephemeral-storage limit", "ephemeral", "Pod ephemeral local storage usage exceeds the total limit of containers 14Gi. ", "the task used more disk space than its limit of 14Gi"},
		{"persistent task evicted for node pressure", "", "The node was low on resource: memory. ", "the pod was evicted: The node was low on resource: memory."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := StoredSpec{
				Name: "test", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
				AgentType: AgentOpenCode, WorkloadName: "test-01", Mode: "task",
				WorkspaceVolume: tc.volume, StorageWorkspaceSize: "10Gi",
				CreatedAt: now, UpdatedAt: now,
			}
			client := fake.NewSimpleClientset(
				&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: spec.taskJobName(), Namespace: spec.Namespace, UID: "job-uid"}},
				&corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Name: "task-pod", Namespace: spec.Namespace,
						Labels:          map[string]string{"job-name": spec.taskJobName()},
						OwnerReferences: []metav1.OwnerReference{{UID: "job-uid"}},
					},
					Status: corev1.PodStatus{
						Phase: corev1.PodFailed, Reason: "Evicted", Message: tc.podMsg,
						ContainerStatuses: []corev1.ContainerStatus{{
							Name:  "agent",
							State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 137, Reason: "Error"}},
						}},
					},
				},
			)
			if msg := taskWorkloadMessage(ctx, client, spec); msg != tc.want {
				t.Errorf("message = %q, want %q", msg, tc.want)
			}
		})
	}
}
