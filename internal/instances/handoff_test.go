package instances

import (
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
	contract := TaskHandoffContract("include tests", 8192)
	if !strings.Contains(contract, "AGENTHIVE_HANDOFF_FILE") || !strings.Contains(contract, "8192 bytes") || !strings.HasSuffix(contract, "include tests") {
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
	if contract := TaskHandoffContract("include tests", 8192); !strings.Contains(contract, "AGENTHIVE_HANDOFF_FILE") || !strings.HasSuffix(contract, "include tests") {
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
