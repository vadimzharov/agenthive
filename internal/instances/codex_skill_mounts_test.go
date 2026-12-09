package instances

import (
	"os"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"

	"github.com/vadimzharov/agenthive/charts"
)

// codexSkillValues returns base values with agentType=codex and the given
// skills enabled (on top of the defaults). The skills map is merged into
// the chart's default values by ToRenderValues, so we only need to set
// the skills we want to enable.
func codexSkillValues(extraSkills map[string]bool) map[string]interface{} {
	v := baseValues()
	v["agentType"] = "codex"
	if extraSkills != nil && len(extraSkills) > 0 {
		// Read the chart's default skills from values.yaml so we can
		// enable specific ones. The chart merge will overlay our values
		// onto the defaults.
		skills := map[string]interface{}{}
		for name := range extraSkills {
			skills[name] = map[string]interface{}{"enabled": true}
		}
		v["skills"] = skills
	}
	return v
}

// skillMounts extracts skill-related volume mounts from the agent container.
// Returns a map[skillName][]fileName for mounts under the skills directory.
func skillMounts(mounts []corev1.VolumeMount, skillsPrefix string) map[string][]string {
	result := map[string][]string{}
	for _, m := range mounts {
		if strings.HasPrefix(m.MountPath, skillsPrefix) && strings.HasPrefix(m.Name, "skill-") {
			skillName := strings.TrimPrefix(m.Name, "skill-")
			rel := strings.TrimPrefix(m.MountPath, skillsPrefix+"/")
			parts := strings.SplitN(rel, "/", 2)
			if len(parts) == 2 {
				result[skillName] = append(result[skillName], parts[1])
			}
		}
	}
	return result
}

// TestCodexSkillPerFileMountsStatefulSet verifies that Codex in persistent
// mode gets one subPath mount per skill file (not a directory mount).
func TestCodexSkillPerFileMountsStatefulSet(t *testing.T) {
	values := codexSkillValues(map[string]bool{"browser": true})
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}

		agent := containerByName(sts.Spec.Template.Spec, "agent")
		if agent == nil {
			t.Fatal("agent container not found")
		}

		mounts := skillMounts(agent.VolumeMounts, "/home/codex/.agents/skills")

		// Check buildkitd: should have SKILL.md only (no helper files)
		if files, ok := mounts["buildkitd"]; !ok {
			t.Error("missing buildkitd skill mounts")
		} else {
			if !slices.Contains(files, "SKILL.md") {
				t.Error("buildkitd missing SKILL.md mount")
			}
			if len(files) != 1 {
				t.Errorf("buildkitd has %d mounts, want 1 (SKILL.md): %v", len(files), files)
			}
			for _, vm := range agent.VolumeMounts {
				if vm.Name == "skill-buildkitd" {
					if vm.SubPath == "" {
						t.Error("buildkitd skill mount must have subPath set (per-file, not directory)")
					}
				}
			}
		}

		// Check browser: should have SKILL.md and cdpshot.mjs
		if files, ok := mounts["browser"]; !ok {
			t.Error("missing browser skill mounts")
		} else {
			if !slices.Contains(files, "SKILL.md") {
				t.Error("browser missing SKILL.md mount")
			}
			if !slices.Contains(files, "cdpshot.mjs") {
				t.Error("browser missing cdpshot.mjs mount")
			}
			if len(files) != 2 {
				t.Errorf("browser has %d mounts, want 2 (SKILL.md, cdpshot.mjs): %v", len(files), files)
			}
			for _, vm := range agent.VolumeMounts {
				if vm.Name == "skill-browser" && vm.SubPath == "" {
					t.Errorf("browser skill mount at %s must have subPath set", vm.MountPath)
				}
			}
		}

		// Check uploads: should have SKILL.md only
		if files, ok := mounts["uploads"]; !ok {
			t.Error("missing uploads skill mounts")
		} else {
			if !slices.Contains(files, "SKILL.md") {
				t.Error("uploads missing SKILL.md mount")
			}
		}

		// Verify NO directory mount (mountPath ending at skill name, no subPath)
		for _, vm := range agent.VolumeMounts {
			if strings.HasPrefix(vm.Name, "skill-") && vm.SubPath == "" && vm.MountPath != "" {
				t.Errorf("Codex should not have directory skill mounts: %s -> %s", vm.Name, vm.MountPath)
			}
		}
	}
}

// TestCodexSkillPerFileMountsTaskJob verifies that Codex in task mode gets
// one subPath mount per skill file.
func TestCodexSkillPerFileMountsTaskJob(t *testing.T) {
	values := codexSkillValues(map[string]bool{"browser": true})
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

		agent := containerByName(job.Spec.Template.Spec, "agent")
		if agent == nil {
			t.Fatal("agent container not found")
		}

		mounts := skillMounts(agent.VolumeMounts, "/home/codex/.agents/skills")

		if files, ok := mounts["buildkitd"]; !ok {
			t.Error("missing buildkitd skill mounts in task job")
		} else {
			if !slices.Contains(files, "SKILL.md") {
				t.Error("buildkitd missing SKILL.md mount in task job")
			}
		}

		if files, ok := mounts["browser"]; !ok {
			t.Error("missing browser skill mounts in task job")
		} else {
			if !slices.Contains(files, "SKILL.md") {
				t.Error("browser missing SKILL.md mount in task job")
			}
			if !slices.Contains(files, "cdpshot.mjs") {
				t.Error("browser missing cdpshot.mjs mount in task job")
			}
		}

		for _, vm := range agent.VolumeMounts {
			if strings.HasPrefix(vm.Name, "skill-") && vm.SubPath == "" && vm.MountPath != "" {
				t.Errorf("Codex task job should not have directory skill mounts: %s -> %s", vm.Name, vm.MountPath)
			}
		}
	}
}

// TestClaudeSkillDirectoryMountsUnchanged verifies that Claude Code still
// gets directory mounts for skills (not per-file subPath mounts).
func TestClaudeSkillDirectoryMountsUnchanged(t *testing.T) {
	values := baseValues()
	values["agentType"] = "claude"
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}

		agent := containerByName(sts.Spec.Template.Spec, "agent")
		if agent == nil {
			t.Fatal("agent container not found")
		}

		foundBuildkitd := false
		for _, vm := range agent.VolumeMounts {
			if vm.Name == "skill-buildkitd" {
				foundBuildkitd = true
				if vm.SubPath != "" {
					t.Errorf("Claude skill mount should NOT have subPath: %s", vm.MountPath)
				}
				if vm.MountPath != "/home/claude/.claude/skills/buildkitd" {
					t.Errorf("Claude buildkitd mountPath = %q, want /home/claude/.claude/skills/buildkitd", vm.MountPath)
				}
			}
		}
		if !foundBuildkitd {
			t.Error("Claude missing buildkitd skill mount")
		}
	}
}

// TestOpencodeSkillDirectoryMountsUnchanged verifies that opencode still
// gets directory mounts for skills.
func TestOpencodeSkillDirectoryMountsUnchanged(t *testing.T) {
	values := baseValues()
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}

		agent := containerByName(sts.Spec.Template.Spec, "agent")
		if agent == nil {
			t.Fatal("agent container not found")
		}

		foundBuildkitd := false
		for _, vm := range agent.VolumeMounts {
			if vm.Name == "skill-buildkitd" {
				foundBuildkitd = true
				if vm.SubPath != "" {
					t.Errorf("opencode skill mount should NOT have subPath: %s", vm.MountPath)
				}
				if vm.MountPath != "/home/opencode/.config/opencode/skills/buildkitd" {
					t.Errorf("opencode buildkitd mountPath = %q, want /home/opencode/.config/opencode/skills/buildkitd", vm.MountPath)
				}
			}
		}
		if !foundBuildkitd {
			t.Error("opencode missing buildkitd skill mount")
		}
	}
}

// TestSkillConfigMapContainsAllFiles verifies that the skill ConfigMap
// contains SKILL.md and all helper files from files/skills/<name>/.
func TestSkillConfigMapContainsAllFiles(t *testing.T) {
	values := codexSkillValues(map[string]bool{"browser": true})
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "skill-configmaps.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		// Use string matching (not YAML parse) because SKILL.md content
		// contains "---" frontmatter delimiters that confuse document splitting.
		if strings.Contains(manifest, "test-skill-browser") {
			if !strings.Contains(manifest, "SKILL.md:") {
				t.Error("browser ConfigMap missing SKILL.md key")
			}
			if !strings.Contains(manifest, "cdpshot.mjs:") {
				t.Error("browser ConfigMap missing cdpshot.mjs key")
			}
		}
		if strings.Contains(manifest, "test-skill-buildkitd") {
			if !strings.Contains(manifest, "SKILL.md:") {
				t.Error("buildkitd ConfigMap missing SKILL.md key")
			}
			// buildkitd has no helper files, so should only have SKILL.md
			// (no other key: lines in that ConfigMap)
			buildkitdIdx := strings.Index(manifest, "test-skill-buildkitd")
			if buildkitdIdx < 0 {
				continue
			}
			// Find the next ConfigMap or end of manifest
			nextCM := strings.Index(manifest[buildkitdIdx+1:], "kind: ConfigMap")
			section := manifest[buildkitdIdx:]
			if nextCM > 0 {
				section = section[:nextCM]
			}
			// Count "key:" lines in the data section (after "data:")
			dataIdx := strings.Index(section, "data:")
			if dataIdx < 0 {
				continue
			}
			dataSection := section[dataIdx:]
			// Should only have SKILL.md: as a key
			if strings.Contains(dataSection, "cdpshot.mjs:") {
				t.Error("buildkitd ConfigMap should not have cdpshot.mjs")
			}
		}
	}
}

// TestCodexSkillVolumesUseConfigMap verifies that skill volumes reference
// the correct ConfigMap names.
func TestCodexSkillVolumesUseConfigMap(t *testing.T) {
	values := codexSkillValues(nil)
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		var sts appsv1.StatefulSet
		if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
			t.Fatal(err)
		}

		for _, vol := range sts.Spec.Template.Spec.Volumes {
			if strings.HasPrefix(vol.Name, "skill-") {
				if vol.ConfigMap == nil {
					t.Errorf("volume %s should be a ConfigMap volume", vol.Name)
				} else {
					expectedCM := "test-" + vol.Name
					if vol.ConfigMap.Name != expectedCM {
						t.Errorf("volume %s ConfigMap name = %q, want %q", vol.Name, vol.ConfigMap.Name, expectedCM)
					}
				}
			}
		}
	}
}

// TestCodexSkillFilesHelperTemplate verifies the skillFiles helper template
// produces the correct file list for skills with and without helper files.
func TestCodexSkillFilesHelperTemplate(t *testing.T) {
	values := codexSkillValues(map[string]bool{"browser": true, "browser-headless": true})
	rendered := renderInstanceChart(t, values)

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "skill-configmaps.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		for _, cmName := range []string{"test-skill-browser", "test-skill-browser-headless"} {
			if !strings.Contains(manifest, cmName) {
				continue
			}
			idx := strings.Index(manifest, cmName)
			if idx < 0 {
				continue
			}
			// Find the data section for this ConfigMap
			dataIdx := strings.Index(manifest[idx:], "data:")
			if dataIdx < 0 {
				continue
			}
			// Find the next ConfigMap or end
			rest := manifest[idx+dataIdx:]
			nextCM := strings.Index(rest[5:], "kind: ConfigMap")
			section := rest
			if nextCM > 0 {
				section = rest[:5+nextCM]
			}
			if !strings.Contains(section, "SKILL.md:") {
				t.Errorf("%s ConfigMap missing SKILL.md", cmName)
			}
			if !strings.Contains(section, "cdpshot.mjs:") {
				t.Errorf("%s ConfigMap missing cdpshot.mjs", cmName)
			}
		}
	}
}

// TestCodexNoDirectorySkillMount verifies that no skill volume mount for
// Codex is a directory mount (regression test for #733).
func TestCodexNoDirectorySkillMount(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		t.Run(mode, func(t *testing.T) {
			values := codexSkillValues(map[string]bool{"browser": true})
			if mode == "task" {
				values["mode"] = "task"
				values["task"] = map[string]interface{}{"instructions": "test"}
			}
			rendered := renderInstanceChart(t, values)

			template := workloadTemplate(mode)
			for name, manifest := range rendered {
				if !strings.HasSuffix(name, template) || strings.TrimSpace(manifest) == "" {
					continue
				}

				var mounts []corev1.VolumeMount
				switch mode {
				case "persistent":
					var sts appsv1.StatefulSet
					if err := yaml.Unmarshal([]byte(manifest), &sts); err != nil {
						t.Fatal(err)
					}
					agent := containerByName(sts.Spec.Template.Spec, "agent")
					if agent != nil {
						mounts = agent.VolumeMounts
					}
				case "task":
					var job batchv1.Job
					if err := yaml.Unmarshal([]byte(manifest), &job); err != nil {
						t.Fatal(err)
					}
					agent := containerByName(job.Spec.Template.Spec, "agent")
					if agent != nil {
						mounts = agent.VolumeMounts
					}
				}

				for _, vm := range mounts {
					if strings.HasPrefix(vm.Name, "skill-") {
						if vm.SubPath == "" {
							t.Errorf("Codex %s: skill mount %s -> %s has no subPath (directory mount)",
								mode, vm.Name, vm.MountPath)
						}
					}
				}
			}
		})
	}
}

// TestSkillConfigMapRender verifies that skill ConfigMaps render correctly
// with the shared skillFiles helper template (regression for the template
// refactor in #733).
func TestSkillConfigMapRender(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, charts.AgentHiveInstanceFS); err != nil {
		t.Fatal(err)
	}

	chart, err := loader.LoadDir(dir + "/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}

	values := codexSkillValues(map[string]bool{"browser": true})
	rv, err := chartutil.ToRenderValues(chart, withAgentValues(values), chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := engine.Render(chart, rv)
	if err != nil {
		t.Fatal(err)
	}

	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "skill-configmaps.yaml") {
			continue
		}
		if !strings.Contains(manifest, "test-skill-buildkitd") {
			t.Error("skill-configmaps should contain test-skill-buildkitd")
		}
		if !strings.Contains(manifest, "test-skill-browser") {
			t.Error("skill-configmaps should contain test-skill-browser")
		}
		if !strings.Contains(manifest, "test-skill-uploads") {
			t.Error("skill-configmaps should contain test-skill-uploads")
		}
	}
}
