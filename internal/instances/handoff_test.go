package instances

import (
	"os"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestParseTaskHandoffFrontMatter(t *testing.T) {
	got, err := ParseTaskHandoff([]byte("---\noutcome: completed\nartifacts:\n  - one\nignored: true\n---\n# Done\n"), 8192)
	if err != nil || got.State != TaskHandoffSubmitted || got.Outcome != TaskHandoffCompleted || got.Body != "# Done\n" || len(got.Artifacts) != 1 || got.Artifacts[0] != "one" {
		t.Fatalf("ParseTaskHandoff() = %+v, %v", got, err)
	}
	got, err = ParseTaskHandoff([]byte("plain"), 8192)
	if err != nil || got.Outcome != TaskHandoffUnspecified || got.Body != "plain" {
		t.Fatalf("plain handoff = %+v, %v", got, err)
	}
}

func TestParseTaskHandoffRejectsInvalidFiles(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		max  int
	}{
		{"too large", []byte(strings.Repeat("x", 8193)), 8192},
		{"invalid utf8", []byte{0xff}, 8192},
		{"nul", []byte{'x', 0}, 8192},
		{"too many artifacts", []byte("---\nartifacts:\n" + strings.Repeat("  - x\n", 21) + "---\nbody"), 8192},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTaskHandoff(tc.data, tc.max)
			if err != nil || got.State != TaskHandoffInvalid || got.Body != "" || got.Reason == "" {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestTaskHandoffContractAndRequestLimit(t *testing.T) {
	if err := ValidateTaskHandoffRequest(strings.Repeat("x", MaxTaskHandoffRequestBytes+1)); err == nil {
		t.Fatal("oversized request accepted")
	}
	if err := ValidateTaskHandoffRequest(string([]byte{0xff})); err == nil {
		t.Fatal("invalid UTF-8 request accepted")
	}
	contract := TaskHandoffContract("include tests", 8192, "/workspace/.agenthive/tasks/abc123/handoff.md")
	if !strings.Contains(contract, "AGENTHIVE_HANDOFF_FILE") || !strings.Contains(contract, "8192 bytes") || !strings.Contains(contract, "stop every background job and process you started") || !strings.HasSuffix(contract, "include tests") {
		t.Fatalf("unexpected contract: %q", contract)
	}
}

func TestTaskHandoffStateDefaultsAndOptOut(t *testing.T) {
	pending := taskHandoffSummary(TaskRequest{})
	if pending.State != TaskHandoffPending || pending.Outcome != TaskHandoffUnspecified {
		t.Fatalf("default state = %+v", pending)
	}
	disabled := false
	optedOut := taskHandoffSummary(TaskRequest{Handoff: &TaskHandoffRequest{Enabled: &disabled}})
	if optedOut.State != TaskHandoffDisabled {
		t.Fatalf("opt-out state = %+v", optedOut)
	}
}

func TestTaskModeOptOutOmitsRuntimeContract(t *testing.T) {
	disabled := false
	if taskHandoffEnabled(&TaskHandoffRequest{Enabled: &disabled}) {
		t.Fatal("explicit opt-out is enabled")
	}
	got := taskModeHandoffResult(false, TaskHandoff{State: TaskHandoffSubmitted, Outcome: TaskHandoffCompleted, Body: "ignored"})
	if got.State != TaskHandoffDisabled || got.Body != "" {
		t.Fatalf("disabled result = %+v", got)
	}
	if contract := TaskHandoffContract("include tests", 8192, "/workspace/.agenthive/tasks/abc123/handoff.md"); !strings.Contains(contract, "AGENTHIVE_HANDOFF_FILE") || !strings.HasSuffix(contract, "include tests") {
		t.Fatalf("unexpected enabled contract: %q", contract)
	}
}

func TestTaskModeHandoffLimitComesFromRunAnnotation(t *testing.T) {
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"agenthive.io/task-handoff-max-bytes": "16384"}}}
	if got := taskModeHandoffLimitFromJob(job); got != 16384 {
		t.Fatalf("recorded limit = %d, want 16384", got)
	}
	job.Annotations["agenthive.io/task-handoff-max-bytes"] = "invalid"
	if got := taskModeHandoffLimitFromJob(job); got != DefaultTaskHandoffMaxBytes {
		t.Fatalf("legacy limit = %d, want default %d", got, DefaultTaskHandoffMaxBytes)
	}
}

func TestTaskHandoffContractContainsRunPath(t *testing.T) {
	contract := TaskHandoffContract("", 8192, "/workspace/.agenthive/tasks/task123/handoff.md")
	if !strings.Contains(contract, "/workspace/.agenthive/tasks/task123/handoff.md") {
		t.Fatalf("contract missing run path: %q", contract)
	}
	if !strings.Contains(contract, "AGENTHIVE_HANDOFF_FILE") {
		t.Fatal("contract missing AGENTHIVE_HANDOFF_FILE reference")
	}
	if !strings.Contains(contract, "stop every background job and process you started") {
		t.Fatal("contract does not tell the agent to stop background work")
	}
	if !strings.Contains(contract, "different for every task run") {
		t.Fatal("contract missing path-uniqueness note")
	}
}

func TestTaskHandoffPathHelper(t *testing.T) {
	got := taskHandoffPath("task123")
	want := "/workspace/.agenthive/tasks/task123/handoff.md"
	if got != want {
		t.Fatalf("taskHandoffPath = %q, want %q", got, want)
	}
}

func TestTaskModeHandoffPathConstant(t *testing.T) {
	want := "/workspace/.agenthive-handoff.md"
	if TaskModeHandoffPath != want {
		t.Fatalf("TaskModeHandoffPath = %q, want %q", TaskModeHandoffPath, want)
	}
}

func TestTaskHandoffInstructionNewAndContinuedTask(t *testing.T) {
	// New task: instructions contain this task's own path
	newInstr := taskHandoffInstruction(TaskRequest{Instructions: "do work"}, 8192, "task-new")
	if !strings.Contains(newInstr, "/workspace/.agenthive/tasks/task-new/handoff.md") {
		t.Fatalf("new task instructions missing own path: %q", newInstr)
	}

	// Continued task: instructions contain the continued task's own path,
	// not the parent's path
	contInstr := taskHandoffInstruction(TaskRequest{Instructions: "do more", ContinueTask: "parent-task"}, 8192, "task-cont")
	if !strings.Contains(contInstr, "/workspace/.agenthive/tasks/task-cont/handoff.md") {
		t.Fatalf("continued task instructions missing own path: %q", contInstr)
	}
	if strings.Contains(contInstr, "parent-task") {
		t.Fatalf("continued task instructions must not contain parent path: %q", contInstr)
	}
}

func TestTaskModeHandoffContractContainsChartPath(t *testing.T) {
	contract := TaskHandoffContract("", 8192, TaskModeHandoffPath)
	if !strings.Contains(contract, TaskModeHandoffPath) {
		t.Fatalf("task-mode contract missing chart path: %q", contract)
	}
}

func TestTaskModeHandoffPathMatchesChartTemplate(t *testing.T) {
	data, err := os.ReadFile("../../charts/agenthive-instance/templates/task-job.yaml")
	if err != nil {
		t.Fatalf("reading the instance chart's task-job template: %v", err)
	}
	// The chart template must use the same handoff path as TaskModeHandoffPath
	if !strings.Contains(string(data), "value: "+TaskModeHandoffPath) {
		t.Fatalf("chart template AGENTHIVE_HANDOFF_FILE value does not match TaskModeHandoffPath (%q)", TaskModeHandoffPath)
	}
}
