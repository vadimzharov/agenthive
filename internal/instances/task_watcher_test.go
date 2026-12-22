package instances

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/yaml"
)

// TestTaskJobHandoffWatcherRendering verifies the task Job renders with the
// task-start init container, the TASK_TIMEOUT_SECONDS env var, and the
// task-start volume + volumeMount.
func TestTaskJobHandoffWatcherRendering(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		t.Run(string(agent), func(t *testing.T) {
			values := goldenBeforeValues(t, agent, "task", false, false)
			manifests := renderInstanceChart(t, values)
			job, err := findTaskJob(manifests)
			if err != nil {
				t.Fatalf("find task Job: %v", err)
			}
			spec := job.Spec.Template.Spec

			// Check task-start init container.
			foundInit := false
			for _, ic := range spec.InitContainers {
				if ic.Name == "task-start" {
					foundInit = true
					if ic.Command == nil || len(ic.Command) != 3 || ic.Command[0] != "sh" || ic.Command[1] != "-c" {
						t.Fatalf("task-start init container command: %v", ic.Command)
					}
					if !strings.Contains(ic.Command[2], "date +%s") {
						t.Fatalf("task-start init container does not write epoch: %s", ic.Command[2])
					}
					break
				}
			}
			if !foundInit {
				t.Fatal("task-start init container not found")
			}

			// Check task-start volume.
			foundVol := false
			for _, v := range spec.Volumes {
				if v.Name == "task-start" {
					foundVol = true
					break
				}
			}
			if !foundVol {
				t.Fatal("task-start volume not found")
			}

			// Check agent container env and volumeMount.
			foundAgent := false
			for _, c := range spec.Containers {
				if c.Name != "agent" {
					continue
				}
				foundAgent = true
				foundTimeout := false
				for _, e := range c.Env {
					if e.Name == "TASK_TIMEOUT_SECONDS" {
						foundTimeout = true
						break
					}
				}
				if !foundTimeout {
					t.Fatal("TASK_TIMEOUT_SECONDS env not found on agent container")
				}
				foundMount := false
				for _, m := range c.VolumeMounts {
					if m.Name == "task-start" {
						foundMount = true
						if !m.ReadOnly {
							t.Fatal("task-start volumeMount should be readOnly")
						}
						break
					}
				}
				if !foundMount {
					t.Fatal("task-start volumeMount not found on agent container")
				}
				break
			}
			if !foundAgent {
				t.Fatal("agent container not found")
			}
		})
	}
}

func findTaskJob(manifests map[string]string) (*batchv1.Job, error) {
	for _, content := range manifests {
		var job batchv1.Job
		if err := yaml.Unmarshal([]byte(content), &job); err != nil {
			continue
		}
		if job.Kind == "Job" && job.Labels["agenthive.io/role"] == "agent" {
			return &job, nil
		}
	}
	return nil, os.ErrNotExist
}

// TestStripTaskEndedByMarker tests the marker parser used by the controller.
func TestStripTaskEndedByMarker(t *testing.T) {
	tests := []struct {
		input      string
		wantOutput string
		wantReason string
	}{
		{
			input:      "AGENTHIVE-ENDED-BY handoff abc123",
			wantOutput: "",
			wantReason: "handoff",
		},
		{
			input:      "some output\nAGENTHIVE-ENDED-BY handoff xyz789",
			wantOutput: "some output",
			wantReason: "handoff",
		},
		{
			input:      "some output\nAGENTHIVE-ENDED-BY handoff abc\nmore output",
			wantOutput: "some output\nmore output",
			wantReason: "handoff",
		},
		{
			input:      "no marker here",
			wantOutput: "no marker here",
			wantReason: "",
		},
		{
			input:      "",
			wantOutput: "",
			wantReason: "",
		},
		{
			input:      "AGENTHIVE-ENDED-BY",
			wantOutput: "AGENTHIVE-ENDED-BY",
			wantReason: "",
		},
	}
	for _, tc := range tests {
		output, reason := stripTaskEndedByMarker(tc.input)
		if output != tc.wantOutput {
			t.Errorf("input=%q: output=%q, want %q", tc.input, output, tc.wantOutput)
		}
		if reason != tc.wantReason {
			t.Errorf("input=%q: reason=%q, want %q", tc.input, reason, tc.wantReason)
		}
	}
}

// TestTaskHandoffWatcherScriptExists verifies the watcher script is embedded
// in the chart and readable by Go.
func TestTaskHandoffWatcherScriptExists(t *testing.T) {
	if taskHandoffWatcherScript == "" {
		t.Fatal("taskHandoffWatcherScript is empty")
	}
	// Basic sanity: should contain the argument parsing line.
	if !strings.Contains(taskHandoffWatcherScript, "pgid=$1") {
		t.Fatal("watcher script does not contain expected argument parsing")
	}
}

// TestTaskRunnerGoldenScriptsUpdated verifies the golden scripts are
// still valid after any changes (existing test, included for completeness).
func TestAgentTaskMarkerParsingWithStripOrder(t *testing.T) {
	// Marker before handoff frame.
	input := "line1\nAGENTHIVE-ENDED-BY handoff nonce123\nAGENTHIVE-HANDOFF-BEGIN abc\nb64data\nAGENTHIVE-HANDOFF-END abc d41d8cd98f00b204e9800998ecf8427e"
	output, endedBy := stripTaskEndedByMarker(input)
	if endedBy != "handoff" {
		t.Fatalf("endedBy=%q, want handoff", endedBy)
	}
	if !strings.Contains(output, "AGENTHIVE-HANDOFF-BEGIN") {
		t.Fatal("handoff frame should remain after marker strip")
	}
	if strings.Contains(output, "AGENTHIVE-ENDED-BY") {
		t.Fatal("marker should be stripped")
	}
}

// TestTaskJobInitContainerOrder verifies the task-start init container
// comes before the passwd init container (it must run first to write the
// epoch before the agent container starts).
func TestTaskJobInitContainerOrder(t *testing.T) {
	values := goldenBeforeValues(t, AgentClaude, "task", false, false)
	manifests := renderInstanceChart(t, values)
	job, err := findTaskJob(manifests)
	if err != nil {
		t.Fatalf("find task Job: %v", err)
	}
	spec := job.Spec.Template.Spec
	taskStartIdx := -1
	passwdIdx := -1
	for i, ic := range spec.InitContainers {
		if ic.Name == "task-start" {
			taskStartIdx = i
		}
		if strings.Contains(ic.Name, "passwd") {
			passwdIdx = i
		}
	}
	if taskStartIdx < 0 {
		t.Fatal("task-start init container not found")
	}
	if passwdIdx < 0 {
		t.Fatal("passwd init container not found")
	}
	if taskStartIdx > passwdIdx {
		t.Errorf("task-start init container (idx %d) should come before passwd (idx %d)", taskStartIdx, passwdIdx)
	}
}

// TestTaskHandoffWatcherGoldenFiles verifies the golden runner scripts
// still contain the watcher invocation.
func TestTaskHandoffWatcherGoldenFiles(t *testing.T) {
	dir := filepath.Join("testdata", "taskrunner")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("testdata/taskrunner not found: %v", err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sh") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		content := string(data)
		if !strings.Contains(content, "watcher_pid") {
			t.Errorf("%s: missing watcher_pid (watcher not started)", entry.Name())
		}
		if !strings.Contains(content, "wait \"$watcher_pid\"") {
			t.Errorf("%s: missing wait for watcher", entry.Name())
		}
	}
}
