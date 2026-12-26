package instances

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func rejectPerAgentPullCredentials(capabilities map[string]json.RawMessage) error {
	for _, raw := range capabilities {
		var settings map[string]interface{}
		if err := json.Unmarshal(raw, &settings); err != nil {
			continue // The normal capability validator reports malformed JSON.
		}
		if nestedString(settings, "image", "pullCredential") != "" {
			return fmt.Errorf("pull credentials are set by admins on the Harness page")
		}
	}
	return nil
}

// pullCredentialsFor returns registry credential IDs by namespace. Inputs are
// assembled from the same AgentDefinition and fleet settings that render the
// agent and capability charts.
func pullCredentialsFor(spec StoredSpec, inputs renderInputs) map[string][]string {
	byNamespace := make(map[string]map[string]struct{})
	add := func(namespace, id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if byNamespace[namespace] == nil {
			byNamespace[namespace] = make(map[string]struct{})
		}
		byNamespace[namespace][id] = struct{}{}
	}
	ns := spec.Namespace
	add(ns, inputs.agentPullCredential)
	add(ns, inputs.runtimeImage.PullCredential)
	if image := inputs.agentDefinitionSettings[string(spec.AgentType)].Image; image != nil {
		add(ns, image.CredentialID)
	}
	if !spec.ToolboxDisabled {
		add(ns, inputs.toolboxPullCredentials[spec.ToolsImageRepository+":"+spec.ToolsImageTag])
	}
	if spec.BrowserEnabled {
		add(ns, inputs.harness.BrowserPullCredential)
	}
	if spec.BrowserHeadlessEnabled {
		add(ns, inputs.harness.BrowserHeadlessPullCredential)
	}
	if spec.BuildkitEnabled {
		add(spec.buildNamespace(), inputs.harness.BuildkitPullCredential)
	}
	if CapabilityMapEnables(spec.Capabilities, "registry") {
		add(capabilityNamespaceName(ns, "registry"), inputs.harness.RegistryPullCredential)
	}
	if CapabilityMapEnables(spec.Capabilities, "code-server") {
		// Code-server is rendered as a pod addition in the agent pod.
		add(ns, inputs.harness.CodeServerPullCredential)
	}
	for namespace, ids := range inputs.extensionPullCredentials {
		for _, id := range ids {
			add(namespace, id)
		}
	}
	out := make(map[string][]string, len(byNamespace))
	for namespace, ids := range byNamespace {
		list := make([]string, 0, len(ids))
		for id := range ids {
			list = append(list, id)
		}
		sort.Strings(list)
		out[namespace] = list
	}
	return out
}

func pullSecretName(release, credentialID string) string {
	name := release + "-pull-" + credentialID
	if len(name) <= 63 {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	suffix := "-" + hex.EncodeToString(sum[:5])
	prefix := strings.TrimRight(release+"-pull", "-")
	if len(prefix) > 63-len(suffix) {
		prefix = strings.TrimRight(prefix[:63-len(suffix)], "-")
	}
	return prefix + suffix
}

func pullCredentialSettingNames(spec StoredSpec, inputs renderInputs, credentialID string) []string {
	var names []string
	add := func(id, setting string) {
		if id == credentialID {
			names = append(names, setting)
		}
	}
	add(inputs.agentPullCredential, "AgentDefinition install.pullCredential")
	add(inputs.runtimeImage.PullCredential, "agent-runtime image")
	if !spec.ToolboxDisabled {
		add(inputs.toolboxPullCredentials[spec.ToolsImageRepository+":"+spec.ToolsImageTag], "toolbox catalog image")
	}
	if spec.BrowserEnabled {
		add(inputs.harness.BrowserPullCredential, "browser image")
	}
	if spec.BrowserHeadlessEnabled {
		add(inputs.harness.BrowserHeadlessPullCredential, "browser-headless image")
	}
	if spec.BuildkitEnabled {
		add(inputs.harness.BuildkitPullCredential, "BuildKit image")
	}
	if CapabilityMapEnables(spec.Capabilities, "registry") {
		add(inputs.harness.RegistryPullCredential, "registry image")
	}
	if CapabilityMapEnables(spec.Capabilities, "code-server") {
		add(inputs.harness.CodeServerPullCredential, "code-server image")
	}
	for namespace, ids := range inputs.extensionPullCredentials {
		for _, id := range ids {
			if namespace == spec.Namespace {
				add(id, "pod addition image setting")
			} else {
				add(id, "extension chart image setting")
			}
		}
	}
	sort.Strings(names)
	return names
}
