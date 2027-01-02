package instances

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

// These whole-chart render digests were recorded from origin/main. Keeping
// proxy disabled must preserve each agent type and mode even with capabilities
// enabled and a user-supplied HTTPS_PROXY in customEnv.
func TestEgressProxyDisabledChartMatchesMainGoldens(t *testing.T) {
	want := map[string]string{
		"opencode-persistent": "0a7d1331309efae0184753ae020ffbb3a5231033eab31838199e21364fcc0a16",
		"opencode-task":       "9f6ae566f40fc8538817566448d25a1451c1038265005ef1a5792e73673db83d",
		"claude-persistent":   "0cd5f0a057d19f6fdc9c94bf525a065a30ef9b146264c16a28df32f1d3bad954",
		"claude-task":         "a0610d9c663f8390ce4e1ab8d30caba851ec2f639192e8d6a0a99f1be37bb453",
		"codex-persistent":    "3c5bb94a1c96b279c74542451589f5179ecd8f14869663ef9ef7c29097b01fae",
		"codex-task":          "c38d6d4b9033e2c51b984609dca7fe345c6338e3ec975170cf48c0a5bcbad32e",
	}
	chart, err := loader.LoadDir("../../charts/agenthive-instance")
	if err != nil {
		t.Fatal(err)
	}
	for _, agentType := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			name := agentType + "-" + mode
			t.Run(name, func(t *testing.T) {
				values, err := chartutil.ToRenderValues(chart, map[string]any{
					"agentType": agentType, "mode": mode,
					"opencodeTerminal": map[string]any{"enabled": false},
					"runtimeImage":     map[string]any{"repository": "example/runtime", "tag": "test"},
					"toolsImage":       map[string]any{"repository": "example/tools", "tag": "test"},
					"buildkit":         map[string]any{"enabled": true, "namespace": "hive-test"},
					"browser":          map[string]any{"enabled": true}, "browserHeadless": map[string]any{"enabled": true},
					"cloneRepo":       map[string]any{"enabled": true, "repos": []any{map[string]any{"url": "ssh://git@example.org/repo"}}},
					"agenthiveAccess": map[string]any{"enabled": true, "cliImage": map[string]any{"repository": "example/agenthive", "tag": "test"}},
					"agenthiveDocs":   map[string]any{"enabled": true, "docsURL": "https://docs.example.org"},
					"agenthiveCA":     map[string]any{"enabled": true},
					"k8sSandbox":      map[string]any{"enabled": true, "namespace": "hive-test-sandbox"},
					"restoreConfig":   map[string]any{"enabled": true},
					"llm":             map[string]any{"enabled": true, "baseUrl": "https://llm.example.org", "model": "test-model"},
					"customEnv":       []any{map[string]any{"name": "HTTPS_PROXY", "value": "http://company-proxy:8080"}},
				}, chartutil.ReleaseOptions{Name: "golden", Namespace: "hive-test"}, nil)
				if err != nil {
					t.Fatal(err)
				}
				chartValues := values["Values"].(chartutil.Values)
				if skills, ok := chartValues["skills"].(map[string]interface{}); ok {
					for _, raw := range skills {
						if entry, ok := raw.(map[string]interface{}); ok {
							entry["enabled"] = true
						}
					}
				}
				rendered, err := engine.Render(chart, values)
				if err != nil {
					t.Fatal(err)
				}
				keys := make([]string, 0, len(rendered))
				for key := range rendered {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				hash := sha256.New()
				for _, key := range keys {
					_, _ = fmt.Fprintf(hash, "%s\x00%s\x00", key, rendered[key])
				}
				if got := fmt.Sprintf("%x", hash.Sum(nil)); got != want[name] {
					t.Fatalf("whole-chart render changed with egressProxy disabled: got %s, want main golden %s", got, want[name])
				}
			})
		}
	}
}
