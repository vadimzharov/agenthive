package instances

import (
	"strconv"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

func TestAgentIdentityEnvOnBuiltInWorkloads(t *testing.T) {
	for _, agentType := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, mode := range []string{"persistent", "task"} {
			for _, access := range []bool{false, true} {
				t.Run(string(agentType)+"/"+mode+"/access="+strings.ToLower(strconv.FormatBool(access)), func(t *testing.T) {
					values := goldenBeforeValues(t, agentType, mode, false, false)
					if access {
						values["agenthiveAccess"] = map[string]interface{}{
							"enabled": true, "apiURL": "https://agenthive.example.svc",
							"secretName": "access", "maxChildren": 3,
						}
					}
					manifests := renderInstanceChart(t, values)
					var podSpec corev1.PodSpec
					for name, manifest := range manifests {
						if strings.TrimSpace(manifest) == "" {
							continue
						}
						if mode == "persistent" && strings.HasSuffix(name, "statefulset.yaml") {
							var workload appsv1.StatefulSet
							if err := yaml.Unmarshal([]byte(manifest), &workload); err != nil {
								t.Fatal(err)
							}
							podSpec = workload.Spec.Template.Spec
						}
						if mode == "task" && strings.HasSuffix(name, "task-job.yaml") {
							var workload batchv1.Job
							if err := yaml.Unmarshal([]byte(manifest), &workload); err != nil {
								t.Fatal(err)
							}
							podSpec = workload.Spec.Template.Spec
						}
					}
					agent := containerByName(podSpec, "agent")
					if agent == nil {
						t.Fatal("agent container missing")
					}
					env := map[string]string{}
					identityCount := map[string]int{}
					for _, variable := range agent.Env {
						env[variable.Name] = variable.Value
						if variable.Name == "AGENTHIVE_AGENT_NAME" || variable.Name == "AGENTHIVE_AGENT_TYPE" {
							identityCount[variable.Name]++
						}
					}
					if env["AGENTHIVE_AGENT_NAME"] != "dev" || env["AGENTHIVE_AGENT_TYPE"] != string(agentType) {
						t.Fatalf("identity env = %q/%q", env["AGENTHIVE_AGENT_NAME"], env["AGENTHIVE_AGENT_TYPE"])
					}
					for _, name := range []string{"AGENTHIVE_AGENT_NAME", "AGENTHIVE_AGENT_TYPE"} {
						if identityCount[name] != 1 {
							t.Errorf("%s appears %d times, want exactly once", name, identityCount[name])
						}
					}
					for _, sidecar := range podSpec.Containers {
						if sidecar.Name == "agent" {
							continue
						}
						for _, variable := range sidecar.Env {
							if variable.Name == "AGENTHIVE_AGENT_NAME" || variable.Name == "AGENTHIVE_AGENT_TYPE" {
								t.Errorf("identity env leaked to sidecar %q", sidecar.Name)
							}
						}
					}
					accessPresent := env["AGENTHIVE_URL"] != ""
					if accessPresent != access {
						t.Errorf("AgentHive access env present=%v, want %v", accessPresent, access)
					}
				})
			}
		}
	}
}
