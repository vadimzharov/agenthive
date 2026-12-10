package instances

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"
)

// TestCustomDefinitionRendersGenericPod is the point of #639: an agent type
// that isn't one of the built-ins, defined only as data, renders a working
// pod through the generic chart and entrypoint.
func TestCustomDefinitionRendersGenericPod(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	var claudeYAML string
	for _, seed := range agentseeds.Seeds() {
		if seed.ID == "claude" {
			claudeYAML = seed.YAML
		}
	}
	// A copy of the Claude Code definition under another name, user and home.
	custom := strings.NewReplacer("/home/claude", "/home/agent", "name: claude\n", "name: my-agent\n", "{name: claude, home:", "{name: agent, home:").Replace(claudeYAML)
	var d v1alpha1.AgentDefinition
	if err := yaml.Unmarshal([]byte(custom), &d); err != nil {
		t.Fatal(err)
	}
	if d.Name != "my-agent" || d.Spec.User.Home != "/home/agent" {
		t.Fatalf("test setup: definition %q home %q", d.Name, d.Spec.User.Home)
	}
	d.Namespace = "agenthive"
	if err := c.Create(context.Background(), &d); err != nil {
		t.Fatal(err)
	}
	d.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	if err := c.Status().Update(context.Background(), &d); err != nil {
		t.Fatal(err)
	}

	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	p.SetDefinitionClient(c, "agenthive")
	t.Cleanup(func() { definitionLookup.Store(nil) })
	if err := p.validateAgentDefinition(context.Background(), "my-agent"); err != nil {
		t.Fatalf("custom definition rejected: %v", err)
	}
	if !isTerminalAgent("my-agent") || uploadsDirectory("my-agent") != "/home/agent/.cache/agenthive-uploads" {
		t.Fatalf("definition fields not resolved: terminal=%v uploads=%q", isTerminalAgent("my-agent"), uploadsDirectory("my-agent"))
	}

	spec := fullSpec()
	spec.AgentType = "my-agent"
	spec.WorkloadName = "my-agent-dev"
	spec.Mode = "persistent"
	spec.TaskInstructions, spec.TaskRecords = "", nil
	spec.ImageRepository, spec.ImageTag = "", ""
	spec.OpencodeConfigJSON = ""
	spec.OpencodeTerminalEnabled = false
	// Sidecars need capability resource defaults this test doesn't load.
	spec.BrowserEnabled, spec.BrowserHeadlessEnabled, spec.CodeServerEnabled = false, false, false
	spec.RestoredConfigFrom, spec.RestoredConfigFromID = "", ""
	spec.Capabilities = buildCapabilitiesMap(&spec)
	inputs := renderInputs{runtimeImage: RuntimeImage{Repository: "example.com/agent-runtime", Tag: "v1"}, builtinSkills: map[string]HarnessSkill{uploadsSkill: {Content: "uploads skill"}}}
	values, err := p.buildValues(context.Background(), spec, inputs, "server-password", "", nil)
	if err != nil {
		t.Fatalf("buildValues: %v", err)
	}
	rendered := renderInstanceChart(t, values)

	var sts appsv1.StatefulSet
	var cm corev1.ConfigMap
	for name, doc := range rendered {
		switch {
		case strings.HasSuffix(name, "statefulset.yaml"):
			if err := yaml.Unmarshal([]byte(doc), &sts); err != nil {
				t.Fatal(err)
			}
		case strings.HasSuffix(name, "agent-entrypoint-configmap.yaml"):
			if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
				t.Fatal(err)
			}
		}
	}
	agent := containerByName(sts.Spec.Template.Spec, "agent")
	if agent == nil {
		t.Fatal("agent container missing")
	}
	if got := agent.Command[len(agent.Command)-1]; got != "/etc/agent-entrypoint/agent-entrypoint.sh" {
		t.Errorf("entrypoint = %q", got)
	}
	env := map[string]string{}
	for _, e := range agent.Env {
		env[e.Name] = e.Value
	}
	for name, want := range map[string]string{"HOME": "/home/agent", "AGENTHIVE_UPLOADS_DIR": "/home/agent/.cache/agenthive-uploads", "AGENTHIVE_AGENT_NAME": "dev", "AGENTHIVE_AGENT_TYPE": "my-agent", "CLAUDE_CONFIG_DIR": "/home/agent/.claude", "GIT_CONFIG_GLOBAL": "/home/agent/.claude/.gitconfig"} {
		if env[name] != want {
			t.Errorf("env %s = %q, want %q", name, env[name], want)
		}
	}
	mounts := map[string]string{}
	for _, m := range agent.VolumeMounts {
		mounts[m.MountPath] = m.Name
	}
	for path, volume := range map[string]string{"/home/agent": "home", "/home/agent/.claude": "config", "/home/agent/.cache": "data", "/home/agent/.ssh": "ssh-staging", "/home/agent/.claude/skills/" + uploadsSkill: "skill-" + uploadsSkill} {
		if mounts[path] != volume {
			t.Errorf("mount %s = %q, want volume %q", path, mounts[path], volume)
		}
	}
	if !strings.Contains(cm.Data["agent-commands.sh"], `agent_kind="terminal"`) || !strings.Contains(cm.Data["agent-commands.sh"], `exec "claude" "--add-dir" "$AGENTHIVE_UPLOADS_DIR"`) {
		t.Errorf("agent-commands.sh:\n%s", cm.Data["agent-commands.sh"])
	}
	if !strings.Contains(cm.Data["setup.sh"], "/home/agent/.claude") {
		t.Errorf("setup.sh doesn't use the definition's home:\n%s", cm.Data["setup.sh"])
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		for _, name := range []string{"agent-entrypoint.sh", "agent-commands.sh", "setup.sh"} {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, []byte(cm.Data[name]), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(sh, "-n", path).CombinedOutput(); err != nil {
				t.Errorf("%s: %v\n%s", name, err, out)
			}
		}
	}
}
