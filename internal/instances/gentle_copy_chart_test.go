package instances

import (
	"strings"
	"testing"
)

func TestGentleCopyScriptRenderedForRuntimeAndToolbox(t *testing.T) {
	for _, mode := range []string{"persistent", "task"} {
		values := goldenBeforeValues(t, AgentOpenCode, mode, false, false)
		rendered := renderInstanceChart(t, values)
		var runtimeFound, toolboxFound bool
		for name, manifest := range rendered {
			if !strings.Contains(name, "statefulset.yaml") && !strings.Contains(name, "task-job.yaml") {
				continue
			}
			if strings.Contains(manifest, "agent-runtime-copy") {
				if !strings.Contains(manifest, "COPY_STEP_MIB=32") || !strings.Contains(manifest, "--blocking-factor=20") || !strings.Contains(manifest, "copy_tree /opt/agent-runtime /mnt/agent-runtime") {
					t.Errorf("%s: runtime init container is missing the shared 32 MiB copy script", name)
				}
				runtimeFound = true
			}
			if strings.Contains(manifest, "agent-tools-copy") {
				if !strings.Contains(manifest, "COPY_STEP_MIB=32") || !strings.Contains(manifest, "--blocking-factor=20") || !strings.Contains(manifest, "copy_tree /opt/agent-tools /mnt/agent-tools") {
					t.Errorf("%s: toolbox init container is missing the shared 32 MiB copy script", name)
				}
				toolboxFound = true
			}
		}
		if !runtimeFound || !toolboxFound {
			t.Errorf("%s render missing runtime or toolbox copy init container", mode)
		}
	}
}
