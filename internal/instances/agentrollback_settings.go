package instances

import (
	"encoding/json"
	"sort"
	"strings"
)

// rollbackSettingsDiff returns the display-safe differences between the
// current agent and the backup.  Only names and non-secret values are
// emitted; IDs and credential values are never included.
func rollbackSettingsDiff(current, backup StoredSpec) []AgentRestoreSettingChange {
	_ = rollbackFieldDesc // reference to keep in sync
	var out []AgentRestoreSettingChange
	for _, f := range rollbackFieldDesc {
		cur, bak := f.display(current), f.display(backup)
		if cur != bak {
			out = append(out, AgentRestoreSettingChange{Field: f.name, Current: cur, Backup: bak})
		}
	}
	return out
}

// rollbackField describes one setting that the diff and copy share.
type rollbackField struct {
	name    string
	display func(StoredSpec) string
	apply   func(*StoredSpec, StoredSpec)
}

// rollbackFieldDesc lists every field the rollback diff and copy handle.
// The diff iterates this table; copyRollbackSettings applies the matching
// entries.  They can't drift because they read the same source of truth.
var rollbackFieldDesc = []rollbackField{
	{name: "agentType", display: func(s StoredSpec) string { return string(s.AgentType) }},
	{name: "displayName", display: func(s StoredSpec) string { return s.Name }},
	{name: "imageRepository", display: func(s StoredSpec) string { return s.ImageRepository }},
	{name: "imageTag", display: func(s StoredSpec) string { return s.ImageTag }},
	{name: "toolsImageRepository", display: func(s StoredSpec) string { return s.ToolsImageRepository }},
	{name: "toolsImageTag", display: func(s StoredSpec) string { return s.ToolsImageTag }},
	{name: "resourceRequestsCPU", display: func(s StoredSpec) string { return s.ResourceRequestsCPU }},
	{name: "resourceRequestsMemory", display: func(s StoredSpec) string { return s.ResourceRequestsMemory }},
	{name: "resourceLimitsCPU", display: func(s StoredSpec) string { return s.ResourceLimitsCPU }},
	{name: "resourceLimitsMemory", display: func(s StoredSpec) string { return s.ResourceLimitsMemory }},
	{name: "llmBaseUrl", display: func(s StoredSpec) string { return s.LLMBaseURL }},
	{name: "llmModels", display: func(s StoredSpec) string { return joinRollbackStrings(s.LLMModels) }},
	{name: "storageConfigSize", display: func(s StoredSpec) string { return s.StorageConfigSize }},
	{name: "storageDataSize", display: func(s StoredSpec) string { return s.StorageDataSize }},
	{name: "storageWorkspaceSize", display: func(s StoredSpec) string { return s.StorageWorkspaceSize }},
	{name: "storageHomeSize", display: func(s StoredSpec) string { return s.StorageHomeSize }},
	{name: "keepHomeFolders", display: func(s StoredSpec) string { return joinRollbackStrings(s.KeepHomeFolders) }},
	{name: "sshCredential", display: func(s StoredSpec) string { return s.SSHCredentialName }},
	{name: "envCredentials", display: func(s StoredSpec) string { return joinRollbackStrings(s.EnvCredentialNames) }},
	{name: "fileCredentials", display: func(s StoredSpec) string { return joinRollbackStrings(s.FileCredentialNames) }},
	{name: "dockerConfigCredentials", display: func(s StoredSpec) string { return joinRollbackStrings(s.DockerConfigCredentialNames) }},
	{name: "envVars", display: func(s StoredSpec) string { return envVarNames(s.Env) }},
	{name: "tags", display: func(s StoredSpec) string { return joinRollbackStrings(s.Tags) }},
	{name: "labels", display: func(s StoredSpec) string { return podLabelsDisplay(s.Labels) }},
	{name: "capabilities", display: func(s StoredSpec) string { return capabilityIDs(s.Capabilities) }},
	{name: "customSkills", display: func(s StoredSpec) string { return joinRollbackStrings(s.CustomSkills) }},
	{name: "repos", display: func(s StoredSpec) string { return repoDisplay(s) }},
	{name: "volumeRetentionPolicy", display: func(s StoredSpec) string { return s.VolumeRetentionPolicy }},
}

func joinRollbackStrings(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return strings.Join(s, ", ")
}

func envVarNames(vars []EnvVar) string {
	names := make([]string, 0, len(vars))
	for _, v := range vars {
		names = append(names, v.Name)
	}
	return joinRollbackStrings(names)
}

func capabilityIDs(m map[string]json.RawMessage) string {
	if len(m) == 0 {
		return ""
	}
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ", ")
}

func repoDisplay(s StoredSpec) string {
	parts := make([]string, 0, len(s.Repos)+1)
	if s.RepoURL != "" {
		parts = append(parts, s.RepoURL)
	}
	for _, r := range s.Repos {
		parts = append(parts, r.URL)
	}
	return strings.Join(parts, ", ")
}

// copyRollbackSettings copies the backup's settings into the current spec
// for a rollback with restoreSettings enabled.  It covers the same fields
// as rollbackSettingsDiff (via rollbackFieldDesc) so they can't drift.
// credReplacements maps old credential IDs to replacement IDs.
func copyRollbackSettings(dst *StoredSpec, src StoredSpec, plan *AgentRestorePlan, credReplacements map[string]string) {
	// The agent keeps its own name, ID and owner: only its settings come
	// from the backup (SaveSpec also refuses a record whose name changed).
	dst.ImageRepository = src.ImageRepository
	dst.ImageTag = src.ImageTag
	dst.ToolsImageRepository = src.ToolsImageRepository
	dst.ToolsImageTag = src.ToolsImageTag
	// A rollback restores the exact image in the backup. Keep it pinned so a
	// later catalog update cannot immediately undo the rollback.
	dst.FollowedToolboxImageID = ""
	dst.FollowedToolboxImageName = ""
	dst.ResourceRequestsCPU = src.ResourceRequestsCPU
	dst.ResourceRequestsMemory = src.ResourceRequestsMemory
	dst.ResourceLimitsCPU = src.ResourceLimitsCPU
	dst.ResourceLimitsMemory = src.ResourceLimitsMemory
	dst.AgentType = src.AgentType
	dst.LLMBaseURL = src.LLMBaseURL
	dst.LLMModels = append([]string(nil), src.LLMModels...)
	dst.Tags = append([]string(nil), src.Tags...)
	dst.Labels = cloneStringMap(src.Labels)
	dst.VolumeRetentionPolicy = src.VolumeRetentionPolicy
	dst.StorageHomeSize = src.StorageHomeSize
	dst.KeepHomeFolders = append([]string(nil), src.KeepHomeFolders...)

	// Credentials: apply replacements.
	dst.SSHCredentialName = src.SSHCredentialName
	if r := credReplacements[src.SSHCredentialID]; r != "" {
		dst.SSHCredentialID = r
	} else {
		dst.SSHCredentialID = src.SSHCredentialID
	}
	dst.EnvCredentialNames = append([]string(nil), src.EnvCredentialNames...)
	dst.EnvCredentialIDs = replaceIDs(src.EnvCredentialIDs, credReplacements)
	dst.FileCredentialNames = append([]string(nil), src.FileCredentialNames...)
	dst.FileCredentialIDs = replaceIDs(src.FileCredentialIDs, credReplacements)
	dst.DockerConfigCredentialNames = append([]string(nil), src.DockerConfigCredentialNames...)
	dst.DockerConfigCredentialIDs = replaceIDs(src.DockerConfigCredentialIDs, credReplacements)

	// Environment variables (names only; values are never secrets here).
	dst.Env = make([]EnvVar, len(src.Env))
	copy(dst.Env, src.Env)

	// Capabilities: copy the map, minus left-out ones, with credential replacements.
	if len(src.Capabilities) > 0 {
		dst.Capabilities = make(map[string]json.RawMessage, len(src.Capabilities))
		for k, v := range src.Capabilities {
			dst.Capabilities[k] = v
		}
		for _, id := range plan.LeftOutCapabilities {
			delete(dst.Capabilities, id)
		}
		if registryIDs, ok, err := registryCredentialIDsFromCapabilities(dst.Capabilities); err == nil && ok {
			_ = setRegistryCredentialIDs(dst.Capabilities, replaceIDs(registryIDs, credReplacements))
		}
	}

	// Custom skills.
	dst.CustomSkills = append([]string(nil), src.CustomSkills...)

	// Repositories.
	dst.RepoURL = src.RepoURL
	dst.RepoRef = src.RepoRef
	dst.Repos = make([]RepoSpec, len(src.Repos))
	copy(dst.Repos, src.Repos)
	dst.CloneIntoSubdir = src.CloneIntoSubdir
}

func podLabelsDisplay(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+labels[key])
	}
	return strings.Join(parts, ", ")
}

func replaceIDs(ids []string, replacements map[string]string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if r := replacements[id]; r != "" {
			out = append(out, r)
		} else {
			out = append(out, id)
		}
	}
	return out
}
