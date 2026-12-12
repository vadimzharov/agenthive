package instances

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/platformenv"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	fakekube "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"
)

func TestAgentHiveDocsCapabilityAndCatalog(t *testing.T) {
	capability := agenthiveDocsCapability{}
	spec := StoredSpec{Capabilities: map[string]json.RawMessage{"agenthive-docs": json.RawMessage(`{}`)}, ParentID: "parent"}
	if !capability.Enabled(spec) || capability.RequiresToolbox() != true {
		t.Fatal("docs capability should be enabled and require the toolbox")
	}
	if err := capability.Validate(spec, AgentType("claude")); err != nil {
		t.Fatalf("docs capability should be valid on child instances: %v", err)
	}
	values := map[string]interface{}{}
	capability.ApplyValues(capabilityContext{spec: spec, agenthiveURL: "https://hive.example/base/"}, values)
	if got := values["agenthiveDocs"].(map[string]interface{})["docsURL"]; got != "https://hive.example/base/docs" {
		t.Fatalf("docsURL = %v", got)
	}
	if platformenv.IsManaged("AGENTHIVE_DOCS_URL") != true {
		t.Fatal("AGENTHIVE_DOCS_URL must be a managed platform variable")
	}
	for _, entry := range AllCatalogCapabilities() {
		if entry.ID() != "agenthive-docs" {
			continue
		}
		for _, authMode := range []string{"none", "local", "proxy", "oidc"} {
			info := entry.DescribeForCatalog(false, UserFieldGatingSettings{AuthMode: authMode}, HarnessCapabilityLabels{}, nil)
			if info.DisplayName != "AgentHive docs" || info.HiveLabel != "DOCS" || !info.Available || info.Skill == nil || info.Skill.Name != "agenthive-docs" || len(info.Settings) != 0 || len(info.FleetSettings) != 0 {
				t.Fatalf("unexpected catalog metadata in auth mode %s: %+v", authMode, info)
			}
		}
		override := entry.DescribeForCatalog(true, UserFieldGatingSettings{}, HarnessCapabilityLabels{}, map[string]HarnessSkill{"agenthive-docs": {Content: "edited", IsOverride: true, Default: "default"}})
		if override.Skill == nil || override.Skill.Content != "edited" || !override.Skill.Edited || override.Skill.Default != "default" {
			t.Fatalf("skill override missing from catalog response: %+v", override.Skill)
		}
		return
	}
	t.Fatal("agenthive-docs missing from capability catalog")
}

func TestAgentHiveDocsNamespaceLabelOnAndOff(t *testing.T) {
	ctx := context.Background()
	kube := fakekube.NewSimpleClientset()
	p := &Provisioner{k8s: kube}
	spec := StoredSpec{Name: "docs", ID: "bcdfghjklmnp", Namespace: "hive-docs", Capabilities: map[string]json.RawMessage{"agenthive-docs": json.RawMessage(`{}`)}}
	if err := p.createNamespace(ctx, spec); err != nil {
		t.Fatal(err)
	}
	ns, err := kube.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["agenthive.io/agenthive-docs"] != "true" {
		t.Fatalf("docs namespace label missing: namespace=%+v err=%v", ns, err)
	}
	spec.Capabilities = nil
	if err := p.ensureNamespace(ctx, spec); err != nil {
		t.Fatal(err)
	}
	ns, err = kube.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := ns.Labels["agenthive.io/agenthive-docs"]; exists {
		t.Fatal("docs namespace label remained after capability was disabled")
	}
}

func TestAgentHiveDocsChartWorkloadsAndSkillOverride(t *testing.T) {
	for _, agentType := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, mode := range []string{"persistent", "task"} {
			t.Run(string(agentType)+"/"+mode, func(t *testing.T) {
				values := goldenBeforeValues(t, agentType, mode, false, false)
				values["agenthiveDocs"] = map[string]interface{}{"enabled": true, "docsURL": "https://hive.example/docs"}
				values["agenthiveCA"] = map[string]interface{}{"enabled": true}
				values["skills"] = map[string]interface{}{"agenthive-docs": map[string]interface{}{"enabled": true}}
				manifests := renderInstanceChart(t, values)
				var podSpec corev1.PodSpec
				var skill string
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
					if strings.HasSuffix(name, "skill-configmaps.yaml") {
						skill = manifest
					}
				}
				agent := containerByName(podSpec, "agent")
				if agent == nil {
					t.Fatal("agent container missing")
				}
				var docsURL bool
				for _, env := range agent.Env {
					if env.Name == "AGENTHIVE_DOCS_URL" && env.Value == "https://hive.example/docs" {
						docsURL = true
					}
					if env.Name == "AGENTHIVE_URL" || env.Name == "AGENTHIVE_API_KEY" {
						t.Errorf("docs capability rendered access-only variable %s", env.Name)
					}
				}
				if !docsURL {
					t.Fatal("AGENTHIVE_DOCS_URL missing")
				}
				for _, volume := range podSpec.Volumes {
					if volume.Secret != nil && volume.Secret.SecretName == "agenthive-access" {
						t.Fatal("docs capability rendered the agenthive-access secret")
					}
				}
				if !strings.Contains(skill, `"$AGENTHIVE_CA_FILE"`) || !strings.Contains(skill, "$AGENTHIVE_DOCS_URL/llms.txt") || !strings.Contains(skill, "Name the documentation page") {
					t.Fatalf("default docs skill missing retrieval guidance: %s", skill)
				}
				values["skills"] = map[string]interface{}{"agenthive-docs": map[string]interface{}{"enabled": true, "content": "custom docs skill"}}
				overridden := renderInstanceChart(t, values)
				foundOverride := false
				for name, manifest := range overridden {
					if strings.HasSuffix(name, "skill-configmaps.yaml") && strings.TrimSpace(manifest) != "" {
						foundOverride = strings.Contains(manifest, "custom docs skill")
					}
				}
				if !foundOverride {
					t.Fatal("skill override was not rendered")
				}
			})
		}
	}
}
