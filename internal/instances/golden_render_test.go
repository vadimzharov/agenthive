package instances

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

var updateGoldenBefore = flag.Bool("update-golden-before", false, "regenerate unchanged instance chart golden fixtures")

// TestGoldenBeforeInstanceChart records the rendered Kubernetes objects before
// the generic agent chart migration. Keep these fixtures immutable afterward.
func TestGoldenBeforeInstanceChart(t *testing.T) {
	for _, agent := range []string{"opencode", "claude", "codex"} {
		for _, mode := range []string{"persistent", "task"} {
			for _, browser := range []bool{false, true} {
				for _, readOnly := range []bool{false, true} {
					name := fmt.Sprintf("%s-%s-browser_%t-readonly_%t", agent, mode, browser, readOnly)
					values := baseValues()
					values["agentType"], values["mode"] = agent, mode
					values["browser"] = map[string]interface{}{"enabled": browser}
					values["readOnlyRootFilesystem"] = readOnly
					if mode == "task" {
						values["task"] = map[string]interface{}{"instructions": "baseline instructions", "jobName": "baseline-task", "run": "once"}
					}
					got := canonicalObjects(t, renderInstanceChart(t, values))
					path := filepath.Join("testdata", "golden-before", name+".json")
					if *updateGoldenBefore {
						if err := os.WriteFile(path, got, 0o644); err != nil {
							t.Fatal(err)
						}
						continue
					}
					want, err := os.ReadFile(path)
					if err != nil {
						t.Fatalf("read %s: %v (run with -update-golden-before to create baselines)", path, err)
					}
					if string(got) != string(want) {
						t.Errorf("render differs from baseline %s", path)
					}
				}
			}
		}
	}
}

func canonicalObjects(t *testing.T, manifests map[string]string) []byte {
	t.Helper()
	keys := make([]string, 0, len(manifests))
	for k := range manifests {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	objects := make([]map[string]interface{}, 0)
	for _, key := range keys {
		if strings.HasSuffix(key, "NOTES.txt") {
			continue
		}
		reader := utilyaml.NewYAMLReader(bufio.NewReader(strings.NewReader(manifests[key])))
		for {
			doc, readErr := reader.Read()
			if readErr != nil && len(doc) == 0 {
				break
			}
			docText := string(doc)
			if strings.TrimSpace(docText) == "" {
				if readErr != nil {
					break
				}
				continue
			}
			var obj map[string]interface{}
			b, err := yaml.YAMLToJSON(doc)
			if err != nil {
				t.Fatalf("parse %s: %v", key, err)
			}
			if err := json.Unmarshal(b, &obj); err != nil {
				t.Fatalf("decode %s document %q: %v", key, strings.TrimSpace(docText)[:min(80, len(strings.TrimSpace(docText)))], err)
			}
			if meta, ok := obj["metadata"].(map[string]interface{}); ok {
				for _, field := range []string{"resourceVersion", "uid", "selfLink", "managedFields", "creationTimestamp"} {
					delete(meta, field)
				}
			}
			objects = append(objects, obj)
			if readErr != nil {
				break
			}
		}
	}
	b, err := json.MarshalIndent(objects, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}
