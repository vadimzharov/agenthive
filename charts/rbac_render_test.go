package charts

import (
	"os/exec"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

func TestRenderedAgentTemplateCRDAndRBAC(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed")
	}
	cmd := exec.Command("helm", "template", "agenthive", "agenthive", "--set", "auth.mode=none")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}
	var foundCRD, foundRole bool
	for _, doc := range strings.Split(string(raw), "\n---") {
		var meta struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		}
		if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
			continue
		}
		switch {
		case meta.Kind == "CustomResourceDefinition" && meta.Metadata.Name == "agenttemplates.agenthive.io":
			var crd apiextensionsv1.CustomResourceDefinition
			if err := yaml.Unmarshal([]byte(doc), &crd); err != nil {
				t.Fatal(err)
			}
			if crd.Spec.Scope != apiextensionsv1.NamespaceScoped {
				t.Fatalf("AgentTemplate scope=%s", crd.Spec.Scope)
			}
			foundCRD = true
		case meta.Kind == "Role" && meta.Metadata.Name == "agenthive":
			var role rbacv1.Role
			if err := yaml.Unmarshal([]byte(doc), &role); err != nil {
				t.Fatal(err)
			}
			for _, rule := range role.Rules {
				if contains(rule.APIGroups, "agenthive.io") && contains(rule.Resources, "agenttemplates") {
					for _, verb := range []string{"get", "list", "watch", "create", "update", "patch", "delete"} {
						if !contains(rule.Verbs, verb) {
							t.Errorf("agenttemplates role missing %s", verb)
						}
					}
					foundRole = true
				}
			}
		}
	}
	if !foundCRD {
		t.Fatal("rendered chart omitted AgentTemplate CRD")
	}
	if !foundRole {
		t.Fatal("rendered AgentHive Role omitted AgentTemplate permissions")
	}
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
