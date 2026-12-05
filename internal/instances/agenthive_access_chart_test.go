package instances

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

func TestAgentHiveAccessChartEnv(t *testing.T) {
	values := baseValues()
	values["instanceId"] = "bcdfghjklmnp"
	values["agenthiveAccess"] = map[string]interface{}{
		"enabled": true, "apiURL": "https://agenthive.agenthive.svc",
		"secretName": "agenthive-access", "maxChildren": 3,
	}
	rendered := renderInstanceChart(t, values)
	var statefulSet appsv1.StatefulSet
	for name, manifest := range rendered {
		if strings.HasSuffix(name, "statefulset.yaml") && strings.TrimSpace(manifest) != "" {
			if err := yaml.Unmarshal([]byte(manifest), &statefulSet); err != nil {
				t.Fatalf("decode StatefulSet: %v", err)
			}
		}
	}
	if statefulSet.Name == "" {
		t.Fatal("StatefulSet not rendered")
	}
	var foundURL, foundKey, foundID bool
	for _, env := range statefulSet.Spec.Template.Spec.Containers[0].Env {
		switch env.Name {
		case "AGENTHIVE_URL":
			foundURL = env.Value == "https://agenthive.agenthive.svc"
		case "AGENTHIVE_API_KEY":
			foundKey = env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil && env.ValueFrom.SecretKeyRef.Name == "agenthive-access" && env.ValueFrom.SecretKeyRef.Key == "api-key"
		case "AGENTHIVE_INSTANCE_ID":
			foundID = env.Value == "bcdfghjklmnp"
		}
	}
	if !foundURL || !foundKey || !foundID {
		t.Fatalf("access env missing or wrong: URL=%v key=%v ID=%v", foundURL, foundKey, foundID)
	}

	values["agenthiveAccess"] = map[string]interface{}{"enabled": false}
	rendered = renderInstanceChart(t, values)
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "statefulset.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		statefulSet = appsv1.StatefulSet{}
		if err := yaml.Unmarshal([]byte(manifest), &statefulSet); err != nil {
			t.Fatalf("decode disabled StatefulSet: %v", err)
		}
		for _, env := range statefulSet.Spec.Template.Spec.Containers[0].Env {
			switch env.Name {
			case "AGENTHIVE_URL", "AGENTHIVE_API_KEY", "AGENTHIVE_INSTANCE_ID":
				t.Fatalf("disabled capability rendered %s", env.Name)
			}
		}
	}
}

func TestAgentHiveAccessSkillContinuationsAndExample(t *testing.T) {
	values := baseValues()
	values["skills"] = map[string]interface{}{"agenthive-access": map[string]interface{}{"enabled": true}}
	rendered := renderInstanceChart(t, values)
	for name, manifest := range rendered {
		if !strings.HasSuffix(name, "skill-configmaps.yaml") || strings.TrimSpace(manifest) == "" {
			continue
		}
		if !strings.Contains(manifest, "PARENT=$(ahcurl") || !strings.Contains(manifest, "llmBaseUrl") || !strings.Contains(manifest, "task or persistent child can start") {
			t.Fatal("AgentHive access skill should show a viable child setup and saved-config support for both modes")
		}
		for _, line := range strings.Split(manifest, "\n") {
			if strings.HasSuffix(strings.TrimRight(line, " \t"), `\\`) {
				t.Fatalf("skill line ends with a doubled shell continuation: %q", line)
			}
		}
		return
	}
	t.Fatal("agenthive-access skill ConfigMap was not rendered")
}
