package instances

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestHomeSizeAndTemporaryTaskStorageRender(t *testing.T) {
	for _, tc := range []struct {
		name, mode, workspaceVolume, workspaceSize, homeSize, request, limit string
	}{
		{name: "persistent agent", mode: "persistent", homeSize: "8Gi"},
		{name: "task with persistent workspace", mode: "task", workspaceVolume: "persistent", homeSize: "8Gi"},
		{name: "task with temporary workspace", mode: "task", workspaceVolume: "ephemeral", workspaceSize: "40Gi", homeSize: "10Gi", request: "40Gi", limit: "50Gi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := goldenBeforeValues(t, AgentOpenCode, tc.mode, false, false)
			persistence := values["persistence"].(map[string]interface{})
			home := persistence["home"].(map[string]interface{})
			home["size"] = tc.homeSize
			if tc.workspaceVolume != "" {
				values["workspaceVolume"] = tc.workspaceVolume
			}
			if tc.workspaceSize != "" {
				workspace := persistence["workspace"].(map[string]interface{})
				workspace["size"] = tc.workspaceSize
				workspace["ephemeralStorageLimit"] = tc.limit
			}
			pod := renderedAgentPod(t, values, tc.mode)
			var homeVolume *corev1.Volume
			for i := range pod.Volumes {
				if pod.Volumes[i].Name == "home" {
					homeVolume = &pod.Volumes[i]
				}
			}
			if homeVolume == nil || homeVolume.EmptyDir == nil || homeVolume.EmptyDir.SizeLimit == nil || homeVolume.EmptyDir.SizeLimit.String() != tc.homeSize {
				t.Fatalf("home emptyDir = %#v, want sizeLimit %s", homeVolume, tc.homeSize)
			}
			if tc.request == "" {
				return
			}
			agent := findContainer(pod, "agent")
			if agent == nil {
				t.Fatal("task agent container missing")
			}
			assertQuantity(t, agent.Resources.Requests, corev1.ResourceEphemeralStorage, tc.request)
			assertQuantity(t, agent.Resources.Limits, corev1.ResourceEphemeralStorage, tc.limit)
		})
	}

	t.Run("user ephemeral storage settings retain precedence", func(t *testing.T) {
		values := goldenBeforeValues(t, AgentOpenCode, "task", false, false)
		values["workspaceVolume"] = "ephemeral"
		persistence := values["persistence"].(map[string]interface{})
		workspace := persistence["workspace"].(map[string]interface{})
		workspace["size"] = "40Gi"
		workspace["ephemeralStorageLimit"] = "50Gi"
		values["resources"] = map[string]interface{}{
			"requests": map[string]interface{}{"ephemeral-storage": "3Gi"},
			"limits":   map[string]interface{}{"ephemeral-storage": "60Gi"},
		}
		pod := renderedAgentPod(t, values, "task")
		agent := findContainer(pod, "agent")
		assertQuantity(t, agent.Resources.Requests, corev1.ResourceEphemeralStorage, "3Gi")
		assertQuantity(t, agent.Resources.Limits, corev1.ResourceEphemeralStorage, "60Gi")
	})
}

func TestDefinitionCacheEnvKeepsUserOverrideAndGoBinOnPath(t *testing.T) {
	values := goldenBeforeValues(t, AgentOpenCode, "persistent", false, false)
	values["customEnv"] = []map[string]string{{"name": "GOPATH", "value": "/custom/go"}}
	pod := renderedAgentPod(t, values, "persistent")
	agent := findContainer(pod, "agent")
	if agent == nil {
		t.Fatal("agent container missing")
	}
	var gotGoPath, gotPath string
	for _, env := range agent.Env {
		if env.Name == "GOPATH" {
			gotGoPath = env.Value
		}
		if env.Name == "PATH" {
			gotPath = env.Value
		}
	}
	if gotGoPath != "/custom/go" {
		t.Fatalf("user GOPATH = %q, want override", gotGoPath)
	}
	if !strings.Contains(gotPath, "/home/opencode/.local/share/opencode/go/bin") {
		t.Fatalf("PATH %q does not include the data-volume GOPATH/bin", gotPath)
	}
}

func assertQuantity(t *testing.T, values corev1.ResourceList, name corev1.ResourceName, want string) {
	t.Helper()
	got, ok := values[name]
	if !ok || got.Cmp(resource.MustParse(want)) != 0 {
		t.Fatalf("%s = %v, want %s", name, got, want)
	}
}
