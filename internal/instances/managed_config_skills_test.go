package instances

import (
	"os"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
)

// The managed-config skills (issue #67) are looked up by these constants
// in buildValues; a rename on either side would silently mount an empty
// SKILL.md.
func TestManagedConfigSkillsExistInChart(t *testing.T) {
	defaults, err := defaultSkillContent()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{opencodeConfigSkill, codexConfigSkill} {
		content, ok := defaults[name]
		if !ok {
			t.Errorf("chart values.yaml has no skills.%s", name)
			continue
		}
		// opencode's skill spec: frontmatter name matches the folder name
		// (the skills.<key> the chart mounts it under).
		if !strings.HasPrefix(content, "---\nname: "+name+"\n") || !strings.Contains(content, "\ndescription: ") {
			t.Errorf("skills.%s frontmatter must start with name: %s and have a description:\n%.200s", name, name, content)
		}
	}
}

func TestCodexConfigUsesSystemLayer(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	values, err := chartutil.ToRenderValues(chart, map[string]interface{}{
		"agentType": "codex",
		"runtimeImage": map[string]interface{}{
			"repository": "example/runtime",
			"tag":        "test",
		},
		"toolbox": map[string]interface{}{"enabled": false},
		"codexConfig": map[string]interface{}{
			"enabled": true,
			"content": "model = \"gateway-default\"\n",
		},
	}, chartutil.ReleaseOptions{Name: "codex-system", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"persistent", "task"} {
		values["mode"] = mode
		if mode == "task" {
			values["task"] = map[string]interface{}{"instructions": "probe"}
		}
		rendered, err := engine.Render(chart, values)
		if err != nil {
			t.Fatalf("rendering %s Codex chart: %v", mode, err)
		}
		var manifest string
		for name, content := range rendered {
			if strings.HasSuffix(name, "statefulset.yaml") || strings.HasSuffix(name, "task-job.yaml") {
				manifest += content
			}
		}
		if !strings.Contains(manifest, "mountPath: /etc/codex/config.toml") {
			t.Errorf("%s Codex workload does not mount the system config:\n%s", mode, manifest)
		}
		if strings.Contains(manifest, "mountPath: /home/codex/.codex/config.toml") || strings.Contains(manifest, "subPath: config.toml\n              readOnly: true\n              mountPath: /home/codex/.codex") {
			t.Errorf("%s Codex workload still overlays the user config:\n%s", mode, manifest)
		}
	}
}

func TestIsBuiltinSkillName(t *testing.T) {
	for name, want := range map[string]bool{
		opencodeConfigSkill: true,
		codexConfigSkill:    true,
		"buildkitd":         true,
		"my-skill":          false,
	} {
		if got := isBuiltinSkillName(name); got != want {
			t.Errorf("isBuiltinSkillName(%q) = %v, want %v", name, got, want)
		}
	}
	if err := validateCustomSkill(opencodeConfigSkill, "d", "b"); err == nil {
		t.Errorf("custom skill named %q was accepted", opencodeConfigSkill)
	}
}
