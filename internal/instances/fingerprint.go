// Package instances (fingerprints for the Update mechanism, issue #240).
package instances

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/charts"
	"github.com/vadimzharov/agenthive/internal/version"
)

// ChartHash returns a deterministic hash of the embedded agenthive-instance
// chart. Chart.yaml's version and appVersion are normalized to "0" so
// that bumping only the version number (as happens on every release) does
// NOT change the hash. The hash is SHA-256 of sorted path + NUL + content
// for every file in the embedded FS.
func ChartHash() string {
	var entries []string
	_ = fs.WalkDir(charts.AgentHiveInstanceFS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := charts.AgentHiveInstanceFS.ReadFile(p)
		if err != nil {
			return err
		}
		if p == "Chart.yaml" {
			data = normalizeChartYAML(data)
		}
		entries = append(entries, p)
		return nil
	})
	sort.Strings(entries)
	h := sha256.New()
	for _, p := range entries {
		data, _ := charts.AgentHiveInstanceFS.ReadFile(p)
		if p == "Chart.yaml" {
			data = normalizeChartYAML(data)
		}
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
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
func HarnessHashesFromSpec(spec StoredSpec, harness HarnessCapabilityImages, capResources HarnessCapabilityResources, runtime RuntimeImage, routing RoutingSettings, builtinSkills map[string]HarnessSkill) map[string]string {
	hashes := make(map[string]string)

	// Runtime image — always rendered.
	hashes["runtimeImage"] = hashRuntimeImage(runtime)

	// Capability images/resources — only for enabled capabilities.
	if spec.BuildkitEnabled {
		hashes["capability.buildkit.image"] = hashCapabilityImage(harness.BuildkitRepository, harness.BuildkitTag)
		hashes["capability.buildkit.resources"] = hashCapabilityResources(capResources.BuildkitRequestsCPU, capResources.BuildkitRequestsMemory, capResources.BuildkitLimitsCPU, capResources.BuildkitLimitsMemory)
	}
	if spec.RegistryEnabled {
		hashes["capability.registry.image"] = hashCapabilityImage(harness.RegistryRepository, harness.RegistryTag)
		hashes["capability.registry.resources"] = hashCapabilityResources(capResources.RegistryRequestsCPU, capResources.RegistryRequestsMemory, "", capResources.RegistryLimitsMemory)
	}
	if spec.CodeServerEnabled {
		hashes["capability.codeServer.image"] = hashCapabilityImage(harness.CodeServerRepository, harness.CodeServerTag)
		hashes["capability.codeServer.resources"] = hashCapabilityResources(capResources.CodeServerRequestsCPU, capResources.CodeServerRequestsMemory, "", capResources.CodeServerLimitsMemory)
	}
	if spec.BrowserEnabled {
		hashes["capability.browser.image"] = hashCapabilityImage(harness.BrowserRepository, harness.BrowserTag)
		hashes["capability.browser.resources"] = hashCapabilityResources(capResources.BrowserRequestsCPU, capResources.BrowserRequestsMemory, "", capResources.BrowserLimitsMemory)
	}

	// Routing — only if the agent has any host.
	if hasAnyHost(spec) {
		hashes["routing"] = hashRouting(routing)
	}

	// Built-in skills — only for skills that render (SkillProvider caps
	// that are enabled, plus managed-config skills).
	skillHashes := hashBuiltinSkills(spec, builtinSkills)
	if skillHashes != "" {
		hashes["skills.builtin"] = skillHashes
	}

	return hashes
}

func hashRuntimeImage(r RuntimeImage) string {
	data, _ := json.Marshal(map[string]string{
		"repository": r.Repository,
		"tag":        r.Tag,
	})
	return harnessHashOf(data)
}

func hashCapabilityImage(repo, tag string) string {
	data, _ := json.Marshal(map[string]string{
		"repository": repo,
		"tag":        tag,
	})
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

func hashBuiltinSkills(spec StoredSpec, skills map[string]HarnessSkill) string {
	// Collect skill contents for all rendered built-in skills.
	// SkillProvider capabilities that are enabled, plus managed-config
	// skills (opencode-config, codex-config) when enabled.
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

	// Managed-config skills.
	agentProf := agentProfiles[spec.AgentType]
	if agentProf.SupportsOpencodeConfig && skills[opencodeConfigSkill].Content != "" {
		entries = append(entries, skillEntry{Name: opencodeConfigSkill, Content: skills[opencodeConfigSkill].Content})
	}
	if agentProf.SupportsCodexConfig && skills[codexConfigSkill].Content != "" {
		entries = append(entries, skillEntry{Name: codexConfigSkill, Content: skills[codexConfigSkill].Content})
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
		oldVal := renderedWith.HarnessHashes[k]
		newVal := currentHarnessHashes[k]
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
		oldVal := renderedWith.HarnessHashes[k]
		newVal := currentHarnessHashes[k]
		if oldVal != newVal {
			reasons = append(reasons, hashKeyToReason(k))
		}
	}
	return reasons
}

func hashKeyToReason(key string) string {
	switch {
	case key == "runtimeImage":
		return "runtime image"
	case key == "routing":
		return "routing"
	case key == "skills.builtin":
		return "built-in skills"
	case strings.HasPrefix(key, "capability."):
		parts := strings.SplitN(key, ".", 3)
		if len(parts) == 3 {
			return parts[1] + " " + parts[2]
		}
		return key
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

// ComputeRenderedWith computes the fingerprint for the given spec and
// current global settings. Only meaningful for persistent agents; task
// mode agents never report outdated.
func (p *Provisioner) ComputeRenderedWith(ctx context.Context, spec StoredSpec) (*RenderedWith, error) {
	if spec.Mode == "task" {
		return nil, nil
	}
	harness, err := p.agentSettings.GetHarnessCapabilityImages(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving harness capability images for fingerprint: %w", err)
	}
	capResources, err := p.agentSettings.GetHarnessCapabilityResources(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving harness capability resources for fingerprint: %w", err)
	}
	runtimeImage, err := p.agentSettings.GetRuntimeImage(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving runtime image for fingerprint: %w", err)
	}
	routing, err := p.RoutingSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving routing settings for fingerprint: %w", err)
	}
	builtinSkills, err := p.agentSettings.GetHarnessSkills(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolving harness skills for fingerprint: %w", err)
	}

	return &RenderedWith{
		AgentHiveVersion: version.Version,
		ChartHash:        ChartHash(),
		HarnessHashes:    HarnessHashesFromSpec(spec, harness, capResources, runtimeImage, routing, builtinSkills),
	}, nil
}
