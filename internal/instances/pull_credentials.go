package instances

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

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
	if capabilityMapEnables(spec.Capabilities, "registry") {
		add(capabilityNamespaceName(ns, "registry"), inputs.harness.RegistryPullCredential)
	}
	if capabilityMapEnables(spec.Capabilities, "code-server") {
		add(capabilityNamespaceName(ns, "code-server"), inputs.harness.CodeServerPullCredential)
	}
	for namespace, id := range inputs.extensionPullCredentials {
		add(namespace, id)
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
	sum := sha256.Sum256([]byte(credentialID))
	suffix := "-" + hex.EncodeToString(sum[:5])
	prefix := strings.TrimRight(release+"-pull", "-")
	if len(prefix) > 63-len(suffix) {
		prefix = strings.TrimRight(prefix[:63-len(suffix)], "-")
	}
	return prefix + suffix
}
