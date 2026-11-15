package instances

import "fmt"

// Agent workload naming (issue #38) -- the Go counterpart of
// charts/agenthive-instance/templates/_helpers.tpl's
// agenthive-instance.agentName. Go resolves the name once and passes it to
// the chart explicitly (agentInstance.name), so the two can never disagree
// about which StatefulSet/Service/Secret an instance owns.

// legacyWorkloadName/legacyTaskJobName are the fixed names every instance
// created before issue #38 still runs under -- StatefulSet names and the
// PVC names derived from them are immutable, so those instances keep them
// rather than orphaning their config/data volumes.
const (
	legacyWorkloadName = "opencode"
	legacyTaskJobName  = "task-run"
)

// firstAgentIndex is the index every instance gets today -- one agent per
// namespace. A future multi-agent hive would hand out 2, 3, ... alongside.
const firstAgentIndex = 1

// agentWorkloadName is <agentType>-<NN>, NN zero-padded to two digits
// ("opencode-01", "claude-01", "codex-01").
func agentWorkloadName(agentType AgentType, index int) string {
	return fmt.Sprintf("%s-%02d", agentType, index)
}

// workloadName is the base name this instance's StatefulSet, pod,
// Service, server-auth Secret and `app` label were rendered with.
func (s StoredSpec) workloadName() string {
	if s.WorkloadName == "" {
		return legacyWorkloadName
	}
	return s.WorkloadName
}

// podName is the StatefulSet's one replica.
func (s StoredSpec) podName() string { return s.workloadName() + "-0" }

// serverAuthSecretName is templates/secret.yaml's Secret.
func (s StoredSpec) serverAuthSecretName() string { return s.workloadName() + "-server-auth" }

// terminalServiceName is templates/opencode-terminal-service.yaml's
// Service (opencode only).
func (s StoredSpec) terminalServiceName() string { return s.workloadName() + "-terminal" }

// taskJobName is templates/task-job.yaml's Job (mode: task only).
func (s StoredSpec) taskJobName() string {
	if s.WorkloadName == "" {
		return legacyTaskJobName
	}
	return s.WorkloadName + "-task"
}
