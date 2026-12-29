package instances

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

var updateGoldenBefore = flag.Bool("update-golden-before", false, "regenerate unchanged instance chart golden fixtures")

// TestGoldenBeforeInstanceChart records the rendered Kubernetes objects before
// the generic agent chart migration (#639). The values come from the
// provisioner's real buildValues path for a representative agent (LLM
// gateway, toolbox, skills incl. the multi-file browser skill, credentials,
// custom env, buildkit, opencode's optional terminal), so the per-type parts
// the migration rewrites are covered. Keep these fixtures immutable
// afterwards; regenerate them only on an unchanged chart with
// `go test ./internal/instances -run TestGoldenBeforeInstanceChart -update-golden-before`.
func TestGoldenBeforeInstanceChart(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex} {
		for _, mode := range []string{"persistent", "task"} {
			for _, browser := range []bool{false, true} {
				for _, readOnly := range []bool{false, true} {
					name := fmt.Sprintf("%s-%s-browser_%t-readonly_%t", agent, mode, browser, readOnly)
					values := goldenBeforeValues(t, agent, mode, browser, readOnly)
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
						gotAllowed, wantAllowed := allowReviewedAgentFileDifferences(t, got), allowReviewedAgentFileDifferences(t, want)
						if string(gotAllowed) != string(wantAllowed) {
							diffs := firstJSONDiffs(t, gotAllowed, wantAllowed, 20)
							t.Errorf("render differs from baseline %s outside the agent-file allow-list:\n%s", path, strings.Join(diffs, "\n"))
						}
					}
				}
			}
		}
	}
}

// TestAgentsWithoutChatMatchMainGolden fixes the no-Chat workload render to
// the current main branch for all four built-in definitions. Chat-only files,
// keys and chart values must not alter an agent that does not have Chat.
func TestAgentsWithoutChatMatchMainGolden(t *testing.T) {
	for _, agent := range []AgentType{AgentOpenCode, AgentClaude, AgentCodex, AgentType("pi")} {
		t.Run(string(agent), func(t *testing.T) {
			values := goldenBeforeValues(t, agent, "persistent", false, false)
			got := canonicalObjects(t, renderInstanceChart(t, values))
			path := filepath.Join("testdata", "golden-chat-main", string(agent)+".json")
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read main render golden %s: %v", path, err)
			}
			if string(got) != string(want) {
				t.Errorf("no-Chat %s render differs from main", agent)
			}
		})
	}
}

func firstJSONDiffs(t *testing.T, got, want []byte, limit int) []string {
	t.Helper()
	var a, b interface{}
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &b); err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(string, interface{}, interface{})
	walk = func(path string, x, y interface{}) {
		if len(out) >= limit || reflect.DeepEqual(x, y) {
			return
		}
		xm, xok := x.(map[string]interface{})
		ym, yok := y.(map[string]interface{})
		if xok && yok {
			keys := map[string]bool{}
			for k := range xm {
				keys[k] = true
			}
			for k := range ym {
				keys[k] = true
			}
			ordered := make([]string, 0, len(keys))
			for k := range keys {
				ordered = append(ordered, k)
			}
			sort.Strings(ordered)
			for _, k := range ordered {
				walk(path+"."+k, xm[k], ym[k])
			}
			return
		}
		if xa, xok := x.([]interface{}); xok {
			if ya, yok := y.([]interface{}); yok {
				for i := 0; i < len(xa) || i < len(ya); i++ {
					var xv, yv interface{}
					if i < len(xa) {
						xv = xa[i]
					}
					if i < len(ya) {
						yv = ya[i]
					}
					walk(fmt.Sprintf("%s[%d]", path, i), xv, yv)
				}
				return
			}
		}
		out = append(out, fmt.Sprintf("%s: got=%v want=%v", path, x, y))
	}
	walk("$", a, b)
	return out
}

// allowReviewedAgentFileDifferences removes only the reviewed delivery changes:
// the unified ConfigMap and its mounts replace the two old managed-config maps.
// Everything else remains byte-compared against the baseline.
func allowReviewedAgentFileDifferences(t *testing.T, raw []byte) []byte {
	t.Helper()
	var objects []map[string]interface{}
	if err := json.Unmarshal(raw, &objects); err != nil {
		t.Fatalf("decode golden objects: %v", err)
	}
	allowedKeys := map[string]bool{
		"claude-entrypoint.sh": true, "codex-entrypoint.sh": true,
		"opencode-entrypoint.sh": true, "agent-entrypoint.sh": true,
		"agent-files.sh":    true,
		"agent-commands.sh": true, "setup.sh": true, "agenthive-session": true,
		"agent-cli-install.sh": true, // #640
	}
	for _, object := range objects {
		normalizeAgentContainerOrder(object)
		stripLiveStateLabels(object)
		stripAgentIdentityEnv(object)
		stripTaskHandoffChartChanges(object)
		stripBuildkitCacheChartChanges(object)
		stripToolchainCopyScripts(object)
		metadata, _ := object["metadata"].(map[string]interface{})
		name, _ := metadata["name"].(string)
		if strings.HasSuffix(name, "-agent-files") || strings.HasSuffix(name, "-opencode-config") || strings.HasSuffix(name, "-codex-config") {
			object["kind"] = "ReviewedAgentFileObject"
			object["metadata"] = map[string]interface{}{"name": "reviewed-agent-file-object"}
			delete(object, "data")
		}
		if strings.HasSuffix(name, "-clone-repo") {
			// The clone hook's script has focused parsed-object coverage in
			// TestCloneJobCarriesCloneDeadline. Keep these historical chart
			// fixtures checking every other rendered object without duplicating
			// the script in every baseline.
			spec, _ := object["spec"].(map[string]interface{})
			template, _ := spec["template"].(map[string]interface{})
			podSpec, _ := template["spec"].(map[string]interface{})
			containers, _ := podSpec["containers"].([]interface{})
			for _, item := range containers {
				container, _ := item.(map[string]interface{})
				if container["name"] == "clone" {
					container["args"] = []interface{}{"<clone script tested separately>"}
				}
			}
			continue
		}
		if !strings.HasSuffix(name, "-agent-entrypoint") {
			stripAgentFileMounts(object)
			continue
		}
		data, _ := object["data"].(map[string]interface{})
		delete(data, "agent-files.tsv")
		for key := range allowedKeys {
			delete(data, key)
		}
		stripAgentFileMounts(object)
	}
	filtered := objects[:0]
	for _, object := range objects {
		metadata, _ := object["metadata"].(map[string]interface{})
		if metadata["name"] == "reviewed-agent-file-object" {
			continue
		}
		filtered = append(filtered, object)
	}
	encoded, err := json.MarshalIndent(filtered, "", "  ")
	if err != nil {
		t.Fatalf("encode normalized golden objects: %v", err)
	}
	return encoded
}

// stripToolchainCopyScripts keeps historical chart fixtures focused on pod
// structure; TestGentleCopyScriptRenderedForRuntimeAndToolbox checks the
// current shared copy script directly.
func stripToolchainCopyScripts(object map[string]interface{}) {
	spec, _ := object["spec"].(map[string]interface{})
	template, _ := spec["template"].(map[string]interface{})
	podSpec, _ := template["spec"].(map[string]interface{})
	containers, _ := podSpec["initContainers"].([]interface{})
	for _, item := range containers {
		container, _ := item.(map[string]interface{})
		name, _ := container["name"].(string)
		if name != "agent-runtime-copy" && name != "agent-tools-copy" {
			continue
		}
		command, _ := container["command"].([]interface{})
		if len(command) >= 3 {
			command[2] = "<toolchain copy script tested separately>"
		}
	}
}

// stripBuildkitCacheChartChanges keeps the pre-change golden fixtures stable;
// focused parsed-object tests cover the fsGroup policy and BuildKit GC flags.
func stripBuildkitCacheChartChanges(object map[string]interface{}) {
	spec, _ := object["spec"].(map[string]interface{})
	template, _ := spec["template"].(map[string]interface{})
	podSpec, _ := template["spec"].(map[string]interface{})
	security, _ := podSpec["securityContext"].(map[string]interface{})
	delete(security, "fsGroupChangePolicy")
	containers, _ := podSpec["containers"].([]interface{})
	for _, item := range containers {
		container, _ := item.(map[string]interface{})
		args, _ := container["args"].([]interface{})
		filtered := args[:0]
		for _, arg := range args {
			value, _ := arg.(string)
			if value == "--oci-worker-gc" || strings.HasPrefix(value, "--oci-worker-gc-keepstorage=") {
				continue
			}
			filtered = append(filtered, arg)
		}
		container["args"] = filtered
	}
}

// stripTaskHandoffChartChanges keeps the pre-#730 chart baseline immutable
// while dedicated parsed-object tests cover the new task handoff env and wrapper.
func stripTaskHandoffChartChanges(object map[string]interface{}) {
	kind, _ := object["kind"].(string)
	if kind == "Job" {
		metadata, _ := object["metadata"].(map[string]interface{})
		annotations, _ := metadata["annotations"].(map[string]interface{})
		delete(annotations, "agenthive.io/task-handoff-max-bytes")
		spec, _ := object["spec"].(map[string]interface{})
		template, _ := spec["template"].(map[string]interface{})
		podSpec, _ := template["spec"].(map[string]interface{})
		// Strip the task-start init container added by the handoff watcher.
		initContainers, _ := podSpec["initContainers"].([]interface{})
		kept := initContainers[:0]
		for _, item := range initContainers {
			ic, _ := item.(map[string]interface{})
			if ic["name"] == "task-start" {
				continue
			}
			kept = append(kept, item)
		}
		podSpec["initContainers"] = kept
		// Strip new volumes added by the handoff watcher.
		volumes, _ := podSpec["volumes"].([]interface{})
		keptVol := volumes[:0]
		for _, item := range volumes {
			vol, _ := item.(map[string]interface{})
			if vol["name"] == "task-start" {
				continue
			}
			keptVol = append(keptVol, item)
		}
		podSpec["volumes"] = keptVol
		containers, _ := podSpec["containers"].([]interface{})
		for _, item := range containers {
			container, _ := item.(map[string]interface{})
			if container["name"] != "agent" {
				continue
			}
			env, _ := container["env"].([]interface{})
			kept := env[:0]
			for _, entry := range env {
				variable, _ := entry.(map[string]interface{})
				if variable["name"] == "AGENTHIVE_HANDOFF_FILE" || variable["name"] == "AGENTHIVE_HANDOFF_MAX_BYTES" || variable["name"] == "TASK_TIMEOUT_SECONDS" {
					continue
				}
				if variable["name"] == "AGENT_TASK_INSTRUCTIONS" {
					if value, ok := variable["value"].(string); ok {
						if at := strings.Index(value, "\n\n## Task handoff\n"); at >= 0 {
							variable["value"] = value[:at]
						}
					}
				}
				kept = append(kept, entry)
			}
			container["env"] = kept
			// Strip the task-start volumeMount.
			volumeMounts, _ := container["volumeMounts"].([]interface{})
			keptMounts := volumeMounts[:0]
			for _, entry := range volumeMounts {
				mount, _ := entry.(map[string]interface{})
				if mount["name"] == "task-start" {
					continue
				}
				keptMounts = append(keptMounts, entry)
			}
			container["volumeMounts"] = keptMounts
		}
	}
	// Task wrapper text is embedded in the agent-entrypoint ConfigMap's command file.
	metadata, _ := object["metadata"].(map[string]interface{})
	name, _ := metadata["name"].(string)
	if strings.HasSuffix(name, "-agent-entrypoint") {
		data, _ := object["data"].(map[string]interface{})
		for key, value := range data {
			if script, ok := value.(string); ok && (strings.Contains(script, "AGENTHIVE-HANDOFF-BEGIN") || strings.Contains(script, "AGENTHIVE-ENDED-BY") || strings.Contains(script, "Handoff watcher (#1166)")) {
				delete(data, key)
			}
		}
	}
}

// stripLiveStateLabels removes the reviewed #797 label additions (the
// instance-ID label on every object the agent list reads, and the
// live-labels authority marker) from every "labels" map, on both sides of
// the comparison. Selectors live under "matchLabels" and stay compared.
func stripLiveStateLabels(node interface{}) {
	switch v := node.(type) {
	case map[string]interface{}:
		for key, child := range v {
			if key == "labels" {
				if labels, ok := child.(map[string]interface{}); ok {
					delete(labels, "agenthive.io/instance-id")
					delete(labels, "agenthive.io/live-labels")
					if len(labels) == 0 {
						delete(v, key)
					}
					continue
				}
			}
			stripLiveStateLabels(child)
			// A pod template that gained only these labels gained a
			// metadata map; drop it once it's empty again.
			if m, ok := child.(map[string]interface{}); ok && key == "metadata" && len(m) == 0 {
				delete(v, key)
			}
		}
	case []interface{}:
		for _, child := range v {
			stripLiveStateLabels(child)
		}
	}
}

// stripAgentIdentityEnv keeps the immutable pre-migration chart baseline
// focused on existing output. The new public identity values are asserted
// against typed rendered workloads in dedicated tests.
func stripAgentIdentityEnv(object map[string]interface{}) {
	kind, _ := object["kind"].(string)
	if kind != "StatefulSet" && kind != "Job" {
		return
	}
	spec, _ := object["spec"].(map[string]interface{})
	template, _ := spec["template"].(map[string]interface{})
	podSpec, _ := template["spec"].(map[string]interface{})
	containers, _ := podSpec["containers"].([]interface{})
	for _, item := range containers {
		container, _ := item.(map[string]interface{})
		if container["name"] != "agent" {
			continue
		}
		env, _ := container["env"].([]interface{})
		kept := env[:0]
		for _, entry := range env {
			variable, _ := entry.(map[string]interface{})
			if variable["name"] != "AGENTHIVE_AGENT_NAME" && variable["name"] != "AGENTHIVE_AGENT_TYPE" {
				kept = append(kept, entry)
			}
		}
		container["env"] = kept
	}
}

func stripAgentFileMounts(object map[string]interface{}) {
	spec, _ := object["spec"].(map[string]interface{})
	if spec == nil {
		return
	}
	template, _ := spec["template"].(map[string]interface{})
	podSpec, _ := template["spec"].(map[string]interface{})
	if podSpec == nil {
		return
	}
	for _, key := range []string{"volumes"} {
		items, _ := podSpec[key].([]interface{})
		kept := items[:0]
		for _, item := range items {
			volume, _ := item.(map[string]interface{})
			if volume["name"] != "agent-files" && volume["name"] != "agent-files-stage" && volume["name"] != "opencode-config" && volume["name"] != "codex-config" {
				kept = append(kept, item)
			}
		}
		podSpec[key] = kept
	}
	containers, _ := podSpec["containers"].([]interface{})
	for _, item := range containers {
		container, _ := item.(map[string]interface{})
		mounts, _ := container["volumeMounts"].([]interface{})
		kept := mounts[:0]
		for _, item := range mounts {
			mount, _ := item.(map[string]interface{})
			if mount["name"] != "agent-files" && mount["name"] != "agent-files-stage" && mount["name"] != "opencode-config" && mount["name"] != "codex-config" {
				kept = append(kept, item)
			}
		}
		container["volumeMounts"] = kept
	}
}

func goldenBeforeValues(t *testing.T, agent AgentType, mode string, browser, readOnly bool) map[string]interface{} {
	t.Helper()
	p, _ := newTestProvisionerNP(t, "none", "open", "auto", false)
	spec := fullSpec()
	// This fixture represents an ordinary task agent, which has no webhook
	// deadline. Webhook-specific render behavior is covered separately.
	spec.TaskTimeoutSeconds = 0
	spec.AgentType = agent
	spec.WorkloadName = string(agent) + "-dev"
	spec.Mode = mode
	spec.IngressAuth = ""
	// The baselines are the default (persistent) workspace: fullSpec sets
	// ephemeral for round-trip coverage, which is only valid on tasks and
	// would drop the clone Job and the workspace PVC from every render.
	spec.WorkspaceVolume = ""
	spec.ReadOnlyRootFilesystem = readOnly
	spec.RuntimeClassName = ""
	spec.ImageRepository, spec.ImageTag = "", ""
	spec.ToolboxDisabled = false
	spec.ToolsDeliveryMode = "copy"
	spec.BrowserEnabled = browser
	spec.BrowserHeadlessEnabled = false
	spec.OpencodeTerminalEnabled = agent == AgentOpenCode && mode == "persistent"
	spec.RestoredConfigFrom, spec.RestoredConfigFromID = "", ""
	if agent != AgentOpenCode {
		spec.OpencodeConfigJSON = ""
	}
	if mode == "persistent" {
		spec.TaskInstructions = ""
		spec.TaskRecords = nil
	}
	spec.Capabilities = buildCapabilitiesMap(&spec)
	inputs := renderInputs{
		harness:      HarnessCapabilityImages{},
		runtimeImage: RuntimeImage{Repository: "example.com/agent-runtime", Tag: "v1"},
		builtinSkills: map[string]HarnessSkill{
			uploadsSkill: {Content: "uploads skill"},
			"browser":    {Content: "browser skill"},
		},
	}
	values, err := p.buildValues(context.Background(), spec, inputs, "server-password", "browser-password", map[string]string{"s1": "custom skill"})
	if err != nil {
		t.Fatalf("buildValues %s/%s: %v", agent, mode, err)
	}
	return values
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

// normalizeAgentContainerOrder sorts the "agent" container's env (by name)
// and volumeMounts (by mountPath, then subPath) in StatefulSets and Jobs.
// The generic container (#639) emits the per-type env vars and mounts in one
// fixed order instead of each old branch's own order. Order carries no
// meaning for either: no env value uses a $(VAR) reference (custom env
// escapes "$(", #556), and the container runtime sorts mounts by path depth.
// Values, names and the set of entries are still compared exactly.
func normalizeAgentContainerOrder(object map[string]interface{}) {
	kind, _ := object["kind"].(string)
	var podSpec map[string]interface{}
	spec, _ := object["spec"].(map[string]interface{})
	switch kind {
	case "StatefulSet":
		template, _ := spec["template"].(map[string]interface{})
		podSpec, _ = template["spec"].(map[string]interface{})
	case "Job":
		template, _ := spec["template"].(map[string]interface{})
		podSpec, _ = template["spec"].(map[string]interface{})
	default:
		return
	}
	// #640: the agent-cli-install init container and its scratch volume are
	// new for npm definitions; TestCLIInstallInitContainer covers them.
	if inits, ok := podSpec["initContainers"].([]interface{}); ok {
		kept := inits[:0]
		for _, c := range inits {
			if c.(map[string]interface{})["name"] != "agent-cli-install" {
				kept = append(kept, c)
			}
		}
		podSpec["initContainers"] = kept
	}
	if volumes, ok := podSpec["volumes"].([]interface{}); ok {
		kept := volumes[:0]
		for _, v := range volumes {
			if v.(map[string]interface{})["name"] != "cli-install-tmp" {
				kept = append(kept, v)
			}
		}
		podSpec["volumes"] = kept
	}
	// #640: the agent image is resolved from the definition when the
	// instance has no override; the baselines recorded an empty ":" (the
	// fixture spec had none). Every container that runs the agent image
	// (the agent, passwd-init, the clone Job) gets a placeholder on both
	// sides. The values themselves are covered by TestCLIInstallInitContainer
	// and TestBuiltInDefinitionChartEquivalence.
	for _, key := range []string{"containers", "initContainers"} {
		if cs, ok := podSpec[key].([]interface{}); ok {
			for _, c := range cs {
				cm := c.(map[string]interface{})
				switch cm["image"] {
				case ":", "node:22-alpine", "ghcr.io/anomalyco/opencode:1.19.6", "ghcr.io/anomalyco/opencode:2.6.7":
					cm["image"] = "<agent-image>"
				}
			}
		}
	}
	containers, _ := podSpec["containers"].([]interface{})
	for _, raw := range containers {
		container, _ := raw.(map[string]interface{})
		if container["name"] != "agent" {
			continue
		}
		// #640: the agent CLI comes from the definition's npm install.
		// Compare PATH and AGENTHIVE_PATH without either entry (the rest
		// must still match).
		if env, ok := container["env"].([]interface{}); ok {
			for _, e := range env {
				ev := e.(map[string]interface{})
				if ev["name"] != "PATH" && ev["name"] != "AGENTHIVE_PATH" {
					continue
				}
				var kept []string
				for _, dir := range strings.Split(fmt.Sprint(ev["value"]), ":") {
					if strings.HasSuffix(dir, "-cli/bin") || strings.Contains(dir, "/agent-cli/") {
						continue
					}
					kept = append(kept, dir)
				}
				ev["value"] = strings.Join(kept, ":")
			}
		}
		// #639: every agent runs the generic entrypoint (the per-type
		// script path is the last command element), a web agent's command
		// comes from agent-commands.sh instead of container args, and
		// AGENTHIVE_SESSION_AGENT is gone (agenthive-session runs
		// agent_terminal instead of switching on the agent type).
		if command, ok := container["command"].([]interface{}); ok && len(command) > 0 {
			command[len(command)-1] = "/etc/agent-entrypoint/<entrypoint>"
		}
		delete(container, "args")
		if env, ok := container["env"].([]interface{}); ok {
			kept := env[:0]
			for _, e := range env {
				if e.(map[string]interface{})["name"] != "AGENTHIVE_SESSION_AGENT" {
					kept = append(kept, e)
				}
			}
			container["env"] = kept
		}
		if env, ok := container["env"].([]interface{}); ok {
			sort.SliceStable(env, func(i, j int) bool {
				return fmt.Sprint(env[i].(map[string]interface{})["name"]) < fmt.Sprint(env[j].(map[string]interface{})["name"])
			})
		}
		if mounts, ok := container["volumeMounts"].([]interface{}); ok {
			key := func(m interface{}) string {
				mm := m.(map[string]interface{})
				return fmt.Sprint(mm["mountPath"]) + "\x00" + fmt.Sprint(mm["subPath"]) + "\x00" + fmt.Sprint(mm["name"])
			}
			sort.SliceStable(mounts, func(i, j int) bool { return key(mounts[i]) < key(mounts[j]) })
		}
	}
}
