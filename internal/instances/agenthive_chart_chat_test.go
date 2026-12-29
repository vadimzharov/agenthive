package instances

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

// AgentHive creates the Secret agenthive-chat after it has started, so its
// own pod must not wait for it. Only the chat pod mounts it.
func TestAgentHivePodDoesNotWaitForChatSecret(t *testing.T) {
	chart, err := loader.LoadDir("../../charts/agenthive")
	if err != nil {
		t.Fatal(err)
	}
	vals := map[string]any{"auth": map[string]any{"mode": "none"}, "chat": map[string]any{"enabled": true}}
	values, err := chartutil.ToRenderValues(chart, vals, chartutil.ReleaseOptions{Name: "agenthive", Namespace: "agenthive"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := engine.Render(chart, values)
	if err != nil {
		t.Fatal(err)
	}
	mounts := map[string]bool{}
	for name, doc := range out {
		if !strings.HasSuffix(name, "/deployment.yaml") && !strings.HasSuffix(name, "/chat-deployment.yaml") {
			continue
		}
		var d appsv1.Deployment
		if err := yaml.Unmarshal([]byte(doc), &d); err != nil {
			t.Fatal(err)
		}
		mounts[d.Name] = false
		for _, v := range d.Spec.Template.Spec.Volumes {
			if v.Secret != nil && v.Secret.SecretName == "agenthive-chat" && (v.Secret.Optional == nil || !*v.Secret.Optional) {
				mounts[d.Name] = true
			}
		}
	}
	if len(mounts) != 2 || mounts["agenthive"] || !mounts["agenthive-chat"] {
		t.Fatalf("Deployments that need the Secret agenthive-chat to start: %v", mounts)
	}
}
