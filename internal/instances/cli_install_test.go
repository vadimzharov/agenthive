package instances

import (
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// TestCLIInstallInitContainer: npm definitions (Claude Code, Codex) get the
// agent-cli-install init container and their CLI's bin/ on PATH (#640);
// image definitions (opencode) don't.
func TestCLIInstallInitContainer(t *testing.T) {
	cases := []struct {
		agent   AgentType
		pkg     string
		version string
		bin     string
	}{
		{AgentClaude, "@anthropic-ai/claude-code", "2.1.341", "claude"},
		{AgentCodex, "@openai/codex", "0.177.0", "codex"},
		{AgentOpenCode, "", "", ""},
	}
	for _, tc := range cases {
		for _, mode := range []string{"persistent", "task"} {
			for _, readOnly := range []bool{false, true} {
				values := baseValues()
				values["agentType"] = string(tc.agent)
				values["mode"] = mode
				values["readOnlyRootFilesystem"] = readOnly
				values["npmRegistry"] = "https://npm.mirror.example/"
				if mode == "task" {
					values["task"] = map[string]interface{}{"instructions": "probe", "jobName": "probe", "run": "once"}
				}
				spec := podSpecOf(t, renderInstanceChart(t, values), mode)
				install := containerByName(spec, "agent-cli-install")
				agent := containerByName(spec, "agent")
				if tc.pkg == "" {
					if install != nil {
						t.Fatalf("%s/%s: image definition got an install init container", tc.agent, mode)
					}
					continue
				}
				if install == nil {
					t.Fatalf("%s/%s: no agent-cli-install init container", tc.agent, mode)
				}
				if install.Image != "node:22-alpine" || install.TerminationMessagePolicy != corev1.TerminationMessageFallbackToLogsOnError {
					t.Errorf("%s/%s: image %q, termination policy %q", tc.agent, mode, install.Image, install.TerminationMessagePolicy)
				}
				env := envMap(install.Env)
				data := "/home/" + string(tc.agent) + "/.cache"
				for k, v := range map[string]string{"CLI_PACKAGE": tc.pkg, "CLI_VERSION": tc.version, "CLI_BIN": tc.bin, "AGENT_CLI_DIR": data + "/agent-cli", "NPM_CONFIG_REGISTRY": "https://npm.mirror.example/"} {
					if env[k] != v {
						t.Errorf("%s/%s: %s=%q want %q", tc.agent, mode, k, env[k], v)
					}
				}
				if !strings.HasPrefix(env["CLI_INTEGRITY"], "sha512-") {
					t.Errorf("%s/%s: CLI_INTEGRITY=%q", tc.agent, mode, env["CLI_INTEGRITY"])
				}
				if got := install.SecurityContext.ReadOnlyRootFilesystem != nil && *install.SecurityContext.ReadOnlyRootFilesystem; got != readOnly {
					t.Errorf("%s/%s: readOnlyRootFilesystem=%v want %v", tc.agent, mode, got, readOnly)
				}
				if !hasVolume(spec, "cli-install-tmp") {
					t.Errorf("%s/%s: no cli-install-tmp volume", tc.agent, mode)
				}
				wantBin := data + "/agent-cli/" + tc.pkg + "@" + tc.version + "/bin"
				path := envMap(agent.Env)["PATH"]
				if !strings.Contains(path, ":"+wantBin+":") || strings.Contains(path, "-cli/bin") {
					t.Errorf("%s/%s: PATH %q lacks %s or still has the runtime CLI", tc.agent, mode, path, wantBin)
				}
			}
		}
	}
}

func TestImagePullSecretsOnAgentPods(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		values := baseValues()
		values["imagePullSecrets"] = []map[string]string{{"name": "registry-auth"}}
		if mode == "task" {
			values["mode"] = mode
			values["task"] = map[string]interface{}{"instructions": "probe", "jobName": "probe", "run": "once"}
		}
		got := podSpecOf(t, renderInstanceChart(t, values), mode).ImagePullSecrets
		want := []corev1.LocalObjectReference{{Name: "registry-auth"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s imagePullSecrets = %#v, want %#v", mode, got, want)
		}
	}
}

func podSpecOf(t *testing.T, rendered map[string]string, mode string) corev1.PodSpec {
	t.Helper()
	for name, doc := range rendered {
		if mode == "task" && strings.HasSuffix(name, "task-job.yaml") {
			var job batchv1.Job
			if err := yaml.Unmarshal([]byte(doc), &job); err != nil {
				t.Fatal(err)
			}
			return job.Spec.Template.Spec
		}
		if mode != "task" && strings.HasSuffix(name, "statefulset.yaml") {
			var sts appsv1.StatefulSet
			if err := yaml.Unmarshal([]byte(doc), &sts); err != nil {
				t.Fatal(err)
			}
			return sts.Spec.Template.Spec
		}
	}
	t.Fatalf("no workload rendered for mode %s", mode)
	return corev1.PodSpec{}
}

func envMap(env []corev1.EnvVar) map[string]string {
	m := map[string]string{}
	for _, e := range env {
		m[e.Name] = e.Value
	}
	return m
}

func hasVolume(spec corev1.PodSpec, name string) bool {
	for _, v := range spec.Volumes {
		if v.Name == name {
			return true
		}
	}
	return false
}
