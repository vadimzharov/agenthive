// Package instances (fingerprints for the Update mechanism, issue #240).
package instances

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/Masterminds/semver/v3"
	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/ahcliversion"
	"github.com/vadimzharov/agenthive/internal/version"
	corev1 "k8s.io/api/core/v1"
)

// ChartHash returns the deterministic hash of the embedded instance chart,
// cached for the lifetime of the process. Chart.yaml's version and appVersion
// are normalized so release-only version bumps do not count as chart drift.
func ChartHash() string {
	chartHashOnce.Do(func() {
		chartHashValue = hashChartFS(charts.AgentHiveInstanceFS)
	})
	return chartHashValue
}

func quantityText(values corev1.ResourceList, name corev1.ResourceName) string {
	if q, ok := values[name]; ok {
		return q.String()
	}
	return ""
}

var (
	chartHashOnce  sync.Once
	chartHashValue string
)

func hashChartFS(chartFS fs.FS) string {
	root := "."
	if _, err := fs.Stat(chartFS, "agenthive-instance"); err == nil {
		root = "agenthive-instance"
	}
	var entries []string
	_ = fs.WalkDir(chartFS, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			entries = append(entries, p)
		}
		return nil
	})
	sort.Strings(entries)
	h := sha256.New()
	for _, p := range entries {
		data, err := fs.ReadFile(chartFS, p)
		if err != nil {
			continue
		}
		if strings.HasSuffix(p, "Chart.yaml") {
			data = normalizeChartYAML(data)
		}
		relativePath := strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
		data = normalizeChartComments(relativePath, data)
		h.Write([]byte(relativePath))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

var helmTemplateComment = regexp.MustCompile(`(?s){{-?\s*/\*.*?\*/\s*-?}}`)

func normalizeChartComments(path string, data []byte) []byte {
	text := string(data)
	stripYAMLComments := path == "values.yaml" || (strings.HasPrefix(path, "templates/") && strings.HasSuffix(path, ".yaml"))
	stripTemplateComments := stripYAMLComments || (strings.HasPrefix(path, "templates/") && strings.HasSuffix(path, ".tpl"))
	if !stripYAMLComments && !stripTemplateComments {
		return data
	}
	if stripTemplateComments {
		text = helmTemplateComment.ReplaceAllString(text, "")
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		// In a template's embedded block scalar, a full-line # is emitted
		// into the rendered object. Ignoring a change to that script comment
		// is harmless, and avoids treating comment edits as chart drift.
		if stripYAMLComments && strings.HasPrefix(trimmed, "#") {
			continue
		}
		if trimmed == "" {
			continue
		}
		out = append(out, line)
	}
	return []byte(strings.Join(out, "\n"))
}

// normalizeChartYAML drops version and appVersion fields (setting them
// to "0"), so bumping Chart.yaml alone on release does not change the
// fingerprint hash.
func normalizeChartYAML(data []byte) []byte {
	lines := strings.Split(string(data), "\n")
	var out []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "version:") {
			out = append(out, "version: \"0\"")
			continue
		}
		if strings.HasPrefix(trimmed, "appVersion:") {
			out = append(out, "appVersion: \"0\"")
			continue
		}
		out = append(out, line)
	}
	return []byte(strings.Join(out, "\n"))
}

// HarnessHash captures one hash of the effective values used for a
// specific render input category.
type HarnessHash struct {
	// Key is the stable category name, e.g. "capability.buildkit.image",
	// "runtimeImage", "routing", "skills.builtin".
	Key string `json:"-"`
	// Value is the SHA-256 hex digest of the canonical JSON
	// serialization. Empty when this input is not rendered.
	Value string
}

// harnessHashOf hashes canonical JSON-marshalled bytes into a short SHA-256
// hex string. Returns "" when data is nil.
func harnessHashOf(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HarnessHashesFromSpec computes per-agent Harness hashes for the given
// spec and global render inputs. Only inputs that affect this agent's
// rendered objects are hashed. Returns map keyed by stable category name.
func HarnessHashesFromSpec(spec StoredSpec, harness HarnessCapabilityImages, capResources HarnessCapabilityResources, runtime RuntimeImage, routing RoutingSettings, builtinSkills map[string]HarnessSkill, buildkitIsolation BuildkitIsolationSettings) map[string]string {
	hashes := make(map[string]string)
	// Note: capability definition hashes are added separately by
	// computeRenderedWithFromInputs which has access to renderInputs.

	// Runtime image — always rendered.
	hashes["runtimeImage"] = hashRuntimeImage(runtime)

	// The agent definition the pod is rendered from (#642): a change to any
	// field that reaches the pod marks the agent behind (Update available).
	if h := agentDefinitionHash(spec.AgentType); h != "" {
		hashes["agentDefinition"] = h
	}

	// Capability images/resources — only for enabled capabilities.
	if spec.BuildkitEnabled {
		hashes["capability.buildkit.image"] = hashCapabilityImage(harness.BuildkitRepository, harness.BuildkitTag, harness.BuildkitPullCredential)
		hashes["capability.buildkit.resources"] = hashCapabilityResources(capResources.BuildkitRequestsCPU, capResources.BuildkitRequestsMemory, capResources.BuildkitLimitsCPU, capResources.BuildkitLimitsMemory)
		hashes["buildkit.isolation"] = hashBuildkitIsolation(buildkitIsolation)
	}
	if spec.RegistryEnabled {
		hashes["capability.registry.image"] = hashCapabilityImage(harness.RegistryRepository, harness.RegistryTag, harness.RegistryPullCredential)
		hashes["capability.registry.resources"] = hashCapabilityResources(capResources.RegistryRequestsCPU, capResources.RegistryRequestsMemory, "", capResources.RegistryLimitsMemory)
	}
	if spec.CodeServerEnabled {
		hashes["capability.codeServer.image"] = hashCapabilityImage(harness.CodeServerRepository, harness.CodeServerTag, harness.CodeServerPullCredential)
		hashes["capability.codeServer.resources"] = hashCapabilityResources(capResources.CodeServerRequestsCPU, capResources.CodeServerRequestsMemory, "", capResources.CodeServerLimitsMemory)
	}
	if spec.BrowserEnabled {
		hashes["capability.browser.image"] = hashCapabilityImage(harness.BrowserRepository, harness.BrowserTag, harness.BrowserPullCredential)
		hashes["capability.browser.resources"] = hashCapabilityResources(capResources.BrowserRequestsCPU, capResources.BrowserRequestsMemory, "", capResources.BrowserLimitsMemory)
	}

	// Routing — only if the agent has any host.
	if hasAnyHost(spec) {
		hashes["routing"] = hashRouting(routing)
	}

	// Built-in skills — only for skills that render, plus the files mounted
	// from the unified agent-files ConfigMap.
	skillHashes := hashBuiltinSkills(spec, builtinSkills)
	if skillHashes != "" {
		hashes["skills.builtin"] = skillHashes
	}

	return hashes
}

func hashRuntimeImage(r RuntimeImage) string {
	image := map[string]string{
		"repository": r.Repository,
		"tag":        r.Tag,
	}
	if r.PullCredential != "" {
		image["pullCredential"] = r.PullCredential
	}
	data, _ := json.Marshal(image)
	return harnessHashOf(data)
}

func hashCapabilityImage(repo, tag, pullCredential string) string {
	image := map[string]string{
		"repository": repo,
		"tag":        tag,
	}
	if pullCredential != "" {
		image["pullCredential"] = pullCredential
	}
	data, _ := json.Marshal(image)
	return harnessHashOf(data)
}

func hashCapabilityResources(reqCPU, reqMem, limCPU, limMem string) string {
	data, _ := json.Marshal(map[string]string{
		"requestsCPU":    reqCPU,
		"requestsMemory": reqMem,
		"limitsCPU":      limCPU,
		"limitsMemory":   limMem,
	})
	return harnessHashOf(data)
}

func hashBuildkitIsolation(s BuildkitIsolationSettings) string {
	data, _ := json.Marshal(map[string]interface{}{
		"isolation":        s.Isolation,
		"userNamespace":    s.UserNamespace,
		"runtimeClassName": s.RuntimeClassName,
	})
	return harnessHashOf(data)
}

func hashRouting(r RoutingSettings) string {
	// Canonical: only the fields that matter for rendering.
	data, _ := json.Marshal(map[string]interface{}{
		"type":             r.Type,
		"parentRefs":       r.ParentRefs,
		"ingressClassName": r.IngressClassName,
		"labels":           r.Labels,
		"annotations":      r.Annotations,
	})
	return harnessHashOf(data)
}

func hashNodeScheduling(nodeSelector map[string]string, tolerations []Toleration) string {
	data, _ := json.Marshal(map[string]interface{}{
		"nodeSelector": nodeSelector,
		"tolerations":  tolerations,
	})
	return harnessHashOf(data)
}

func hashCustomPodLabels(labels map[string]string) string {
	b, _ := json.Marshal(labels)
	return harnessHashOf(b)
}

func hashBuiltinSkills(spec StoredSpec, skills map[string]HarnessSkill) string {
	// Collect skill contents for all rendered built-in skills.
	// SkillProvider capabilities that are enabled, plus managed-config
	// skills (opencode-config, codex-config, uploads) when enabled.
	type skillEntry struct {
		Name    string
		Content string
	}
	var entries []skillEntry

	for _, cap := range capabilityRegistry {
		sp, ok := cap.(SkillProvider)
		if !ok || !sp.Enabled(spec) {
			continue
		}
		name := cap.Name()
		if s, exists := skills[name]; exists && s.Content != "" {
			entries = append(entries, skillEntry{Name: name, Content: s.Content})
		}
	}

	if rendered, err := renderedAgentFilesForFingerprint(spec); err != nil {
		log.Printf("hashing agent files for %q: %v", spec.AgentType, err)
	} else if len(rendered) > 0 {
		data, _ := json.Marshal(rendered)
		entries = append(entries, skillEntry{Name: agentFilesSkill, Content: string(data)})
	}
	if spec.Mode != "task" && skills[uploadsSkill].Content != "" {
		entries = append(entries, skillEntry{Name: uploadsSkill, Content: skills[uploadsSkill].Content})
	}

	if len(entries) == 0 {
		return ""
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name < entries[j].Name
	})

	data, _ := json.Marshal(entries)
	return harnessHashOf(data)
}

// renderedAgentFilesForFingerprint renders the agent's files exactly as
// buildAgentValues does (same definition lookup, LLM inputs and renderer)
// without requiring a Provisioner instance.
func renderedAgentFilesForFingerprint(spec StoredSpec) ([]map[string]interface{}, error) {
	typ := spec.AgentType
	if typ == "" {
		typ = AgentOpenCode
	}
	d := agentSpecFor(typ)
	if d == nil || len(d.Files) == 0 {
		return nil, nil
	}
	llm, _, err := agentLLMValues(spec, *d)
	if err != nil {
		return nil, err
	}
	return renderAgentFiles(string(typ), spec, *d, definitionTemplateContext(spec, *d, llm))
}

func hasAnyHost(spec StoredSpec) bool {
	return spec.IngressHost != "" ||
		spec.CodeServerHost != "" ||
		spec.BrowserHost != "" ||
		spec.OpencodeTerminalHost != ""
}

// ComputeUpdateReasons compares the stored renderedWith fingerprint
// against the current chart hash and Harness hashes. Returns a list of
// human-readable reasons, or nil if up to date. Returns
// "rendered by an older AgentHive" when renderedWith is nil (agent was
// applied before this field existed).
func ComputeUpdateReasons(renderedWith *RenderedWith, currentChartHash string, currentHarnessHashes map[string]string) []string {
	if renderedWith == nil {
		return []string{"rendered by an older AgentHive"}
	}
	var reasons []string
	if renderedWith.ChartHash != "" && renderedWith.ChartHash != currentChartHash {
		reasons = append(reasons, "instance chart changed")
	}
	// Compare per-key: a key present on one side and not the other is a
	// change. A key with different values is a change.
	allKeys := make(map[string]bool)
	for k := range renderedWith.HarnessHashes {
		allKeys[k] = true
	}
	for k := range currentHarnessHashes {
		allKeys[k] = true
	}
	// Sort keys for deterministic output.
	keys := make([]string, 0, len(allKeys))
	for k := range allKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if skipUnrecordedFingerprintKey(k, renderedWith.HarnessHashes) {
			continue
		}
		oldVal := renderedWith.HarnessHashes[k]
		newVal := currentHarnessHashes[k]
		if k == "ahCLI" {
			if reason, changed := ahCLIUpdateReason(oldVal, newVal); changed {
				reasons = append(reasons, reason)
			}
			continue
		}
		if oldVal != newVal {
			reasons = append(reasons, hashKeyToReason(k))
		}
	}
	return reasons
}

// computeUpdateReasonsFromCR is the CR-type version of ComputeUpdateReasons.
func computeUpdateReasonsFromCR(renderedWith *v1alpha1.RenderedWithStatus, currentChartHash string, currentHarnessHashes map[string]string) []string {
	var reasons []string
	if renderedWith.ChartHash != "" && renderedWith.ChartHash != currentChartHash {
		reasons = append(reasons, "instance chart changed")
	}
	allKeys := make(map[string]bool)
	for k := range renderedWith.HarnessHashes {
		allKeys[k] = true
	}
	for k := range currentHarnessHashes {
		allKeys[k] = true
	}
	keys := make([]string, 0, len(allKeys))
	for k := range allKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if skipUnrecordedFingerprintKey(k, renderedWith.HarnessHashes) {
			continue
		}
		oldVal := renderedWith.HarnessHashes[k]
		newVal := currentHarnessHashes[k]
		if k == "ahCLI" {
			if reason, changed := ahCLIUpdateReason(oldVal, newVal); changed {
				reasons = append(reasons, reason)
			}
			continue
		}
		if oldVal != newVal {
			reasons = append(reasons, hashKeyToReason(k))
		}
	}
	return reasons
}

func ahCLIUpdateReason(oldVersion, newVersion string) (string, bool) {
	newSemver, newErr := semver.NewVersion(newVersion)
	if newErr != nil {
		return "AgentHive CLI", oldVersion != newVersion
	}
	oldSemver, oldErr := semver.NewVersion(oldVersion)
	if oldErr != nil {
		return "AgentHive CLI " + newVersion, true
	}
	if oldSemver.Major() == newSemver.Major() && oldSemver.Minor() == newSemver.Minor() {
		return "", false
	}
	return "AgentHive CLI " + oldVersion + " → " + newVersion, true
}

// New additive fingerprints are ignored for agents rendered before the key
// existed. Once recorded, changes to these values are tracked normally.
func skipUnrecordedFingerprintKey(key string, recorded map[string]string) bool {
	if strings.HasPrefix(key, "credentialStamp.") || key == "agentResources" || key == "agentImageOverride" || key == "homeFolderSize" {
		_, exists := recorded[key]
		return !exists
	}
	return false
}

func hashKeyToReason(key string) string {
	switch {
	case key == "runtimeImage":
		return "runtime image"
	case key == "routing":
		return "routing"
	case key == "skills.builtin":
		return "built-in skills"
	case key == "buildkit.isolation":
		return "buildkit isolation"
	case key == "agentDefinition":
		return "agent definition changed"
	case key == "agentResources":
		return "agent resources"
	case key == "homeFolderSize":
		return "home folder size"
	case key == "nodeScheduling":
		return "node scheduling"
	case key == "customPodLabels":
		return "custom pod labels"
	case strings.HasPrefix(key, "capability."):
		parts := strings.SplitN(key, ".", 3)
		if len(parts) == 3 {
			if parts[2] == "definition" {
				return "capability " + parts[1] + " changed"
			}
			return parts[1] + " " + parts[2]
		}
		return key
	case strings.HasPrefix(key, "credentialStamp."):
		parts := strings.SplitN(strings.TrimPrefix(key, "credentialStamp."), ".", 2)
		return "credential " + parts[len(parts)-1] + " changed"
	default:
		return key
	}
}

// RenderedWith stores what an instance was last rendered with, written
// by the controller after a successful apply.
type RenderedWith struct {
	AgentHiveVersion string            `json:"agentHiveVersion,omitempty"`
	ChartHash        string            `json:"chartHash,omitempty"`
	HarnessHashes    map[string]string `json:"harnessHashes,omitempty"`
}

func (rw *RenderedWith) toCR() *v1alpha1.RenderedWithStatus {
	if rw == nil {
		return nil
	}
	return &v1alpha1.RenderedWithStatus{
		AgentHiveVersion: rw.AgentHiveVersion,
		ChartHash:        rw.ChartHash,
		HarnessHashes:    rw.HarnessHashes,
	}
}

type renderInputs struct {
	harness           HarnessCapabilityImages
	capResources      HarnessCapabilityResources
	runtimeImage      RuntimeImage
	routing           RoutingSettings
	builtinSkills     map[string]HarnessSkill
	buildkitIsolation BuildkitIsolationSettings
	// capabilityHashes is a map of capability ID to the hash of its
	// definition spec plus fleet values, used for update detection (#325).
	capabilityHashes         map[string]string
	credentialStamps         map[string]string
	toolboxPullCredentials   map[string]string
	toolboxImages            []HarnessToolImage
	capabilityEntries        []CapabilityInfo
	agentPullCredential      string
	extensionPullCredentials map[string][]string
	// npmRegistry is the fleet-wide npm registry for agent CLI installs (#640).
	npmRegistry string
	// allowNodeScheduling controls whether nodeSelector/tolerations are
	// rendered (issue #793). When false, effective values are empty.
	allowNodeScheduling     bool
	allowCustomPodLabels    bool
	agentDefinitionSettings map[string]AgentDefinitionSettings
	// defaultMaxChildren is the fleet agenthive-access child limit, read
	// once per list for the API's effectiveMaxChildren field (#1151);
	// 0 when it couldn't be read (the field is then omitted).
	defaultMaxChildren int
	storageHomeDefault string
}

func (p *Provisioner) loadRenderInputs(ctx context.Context) (renderInputs, error) {
	if p.agentSettings == nil {
		return renderInputs{}, fmt.Errorf("agent settings are unavailable")
	}
	var inputs renderInputs
	inputs.capabilityEntries = p.loadExtensionEntries(ctx)
	var err error
	if inputs.harness, err = p.agentSettings.GetHarnessCapabilityImages(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving harness capability images: %w", err)
	}
	if inputs.capResources, err = p.agentSettings.GetHarnessCapabilityResources(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving harness capability resources: %w", err)
	}
	if n, e := p.fleetDefaultMaxChildren(ctx); e == nil {
		inputs.defaultMaxChildren = n
	}
	if inputs.agentDefinitionSettings, err = p.agentSettings.GetAgentDefinitionSettings(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving agent definition settings: %w", err)
	}
	if defaults, e := p.agentSettings.GetStorageDefaults(ctx); e != nil {
		return renderInputs{}, fmt.Errorf("resolving default home size: %w", e)
	} else {
		inputs.storageHomeDefault = defaults.StorageHomeSize
	}
	if inputs.runtimeImage, err = p.agentSettings.GetRuntimeImage(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving runtime image: %w", err)
	}
	toolboxImages, _, err := p.agentSettings.GetHarnessToolImages(ctx)
	if err != nil {
		return renderInputs{}, fmt.Errorf("resolving toolbox images: %w", err)
	}
	inputs.toolboxPullCredentials = make(map[string]string, len(toolboxImages))
	inputs.toolboxImages = toolboxImages
	for _, image := range toolboxImages {
		inputs.toolboxPullCredentials[image.Repository+":"+image.Tag] = image.PullCredential
	}
	if inputs.routing, err = p.RoutingSettings(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving routing settings: %w", err)
	}
	if inputs.builtinSkills, err = p.agentSettings.GetHarnessSkills(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving harness skills: %w", err)
	}
	if p.agentSettings != nil {
		inputs.buildkitIsolation, _ = p.agentSettings.GetBuildkitIsolationSettings(ctx)
	}
	inputs.npmRegistry, _ = p.agentSettings.GetNPMRegistry(ctx)
	if inputs.allowNodeScheduling, err = p.agentSettings.GetAllowNodeScheduling(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving node scheduling setting: %w", err)
	}
	if inputs.allowCustomPodLabels, err = p.agentSettings.GetAllowCustomPodLabels(ctx); err != nil {
		return renderInputs{}, fmt.Errorf("resolving custom pod labels setting: %w", err)
	}
	return inputs, nil
}

// computeRenderedWith records the exact global inputs used to build the
// values passed to Helm. Callers load inputs once and share them with rendering.
// renderHashes returns every hash a render of spec depends on. Both the
// fingerprint stored at apply time (computeRenderedWith) and the current
// one compared against it (computeUpdateAvailable) use it, so a key added
// for one side can't be missing from the other.
func renderHashes(spec StoredSpec, inputs renderInputs) map[string]string {
	hashes := HarnessHashesFromSpec(spec, inputs.harness, inputs.capResources, inputs.runtimeImage, inputs.routing, inputs.builtinSkills, inputs.buildkitIsolation)
	if size := effectiveHomeSize(spec.StorageHomeSize, firstNonEmpty(inputs.storageHomeDefault, defaultStorageDefaults.StorageHomeSize)); size != "" {
		hashes["homeFolderSize"] = harnessHashOf([]byte(size))
	}
	if agentGetsAH(spec) {
		hashes["ahCLI"] = ahcliversion.Version
	}
	if definition := agentSpecFor(spec.AgentType); definition != nil && inputs.agentDefinitionSettings != nil {
		if image := inputs.agentDefinitionSettings[string(spec.AgentType)].Image; image != nil {
			hashes["agentImageOverride"] = harnessHashOf([]byte(image.Reference + "\n" + image.CredentialID))
		} else {
			hashes["agentImageOverride"] = harnessHashOf(nil)
		}
		fleet := inputs.agentDefinitionSettings[string(spec.AgentType)].Resources
		resolved := []string{}
		for _, field := range []struct {
			name           string
			fromDefinition string
			fleet          string
			instance       string
		}{
			{"requests.cpu", quantityText(definition.Resources.Requests, corev1.ResourceCPU), fleet.RequestsCPU, spec.ResourceRequestsCPU},
			{"requests.memory", quantityText(definition.Resources.Requests, corev1.ResourceMemory), fleet.RequestsMemory, spec.ResourceRequestsMemory},
			{"limits.cpu", quantityText(definition.Resources.Limits, corev1.ResourceCPU), fleet.LimitsCPU, spec.ResourceLimitsCPU},
			{"limits.memory", quantityText(definition.Resources.Limits, corev1.ResourceMemory), fleet.LimitsMemory, spec.ResourceLimitsMemory},
		} {
			resolved = append(resolved, field.name+"="+firstNonEmpty(field.instance, field.fleet, field.fromDefinition))
		}
		hashes["agentResources"] = harnessHashOf([]byte(strings.Join(resolved, "\n")))
	}
	// Add capability definition hashes for extension capabilities (#325).
	if inputs.capabilityHashes != nil {
		for id, hash := range inputs.capabilityHashes {
			hashes["capability."+id+".definition"] = hash
		}
	}
	for name, stamp := range inputs.credentialStamps {
		hashes["credentialStamp."+name] = stamp
	}
	if credential := inputs.toolboxPullCredentials[spec.ToolsImageRepository+":"+spec.ToolsImageTag]; credential != "" {
		hashes["toolboxPullCredential"] = harnessHashOf([]byte(credential))
	}
	// Node scheduling (issue #793): hash effective values (empty when setting is off).
	if inputs.allowNodeScheduling && (len(spec.NodeSelector) > 0 || len(spec.Tolerations) > 0) {
		hashes["nodeScheduling"] = hashNodeScheduling(spec.NodeSelector, spec.Tolerations)
	}
	if inputs.allowCustomPodLabels && len(spec.Labels) > 0 {
		hashes["customPodLabels"] = hashCustomPodLabels(spec.Labels)
	}
	return hashes
}

func computeRenderedWith(spec StoredSpec, inputs renderInputs) *RenderedWith {
	if spec.Mode == "task" {
		return nil
	}
	hashes := renderHashes(spec, inputs)
	return &RenderedWith{
		AgentHiveVersion: version.Version,
		ChartHash:        ChartHash(),
		HarnessHashes:    hashes,
	}
}
