package instances

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

const maxCustomKeepHomeFolders = 4

// validateKeepHomeFolders validates user-selected directories against the
// paths owned by the selected agent definition.
func validateKeepHomeFolders(folders []string, mode string, definition *v1alpha1.AgentDefinitionSpec) error {
	if len(folders) == 0 {
		return nil
	}
	if mode == "task" {
		return fmt.Errorf("keepHomeFolders is only supported for persistent agents")
	}
	if definition == nil {
		return fmt.Errorf("keepHomeFolders: agent definition is unavailable")
	}
	managed := []string{".ssh", ".docker", ".agents", ".local/share/code-server"}
	for _, absolute := range []string{definition.Paths.Config, definition.Paths.Data, definition.Paths.Uploads, definition.Paths.Skills} {
		if absolute == "" || !filepath.IsAbs(absolute) {
			continue
		}
		rel, err := filepath.Rel(definition.User.Home, absolute)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../") {
			managed = append(managed, rel)
		}
	}
	seen := make(map[string]struct{}, len(folders))
	custom := 0
	for _, folder := range folders {
		if folder != ".config" && folder != ".local" {
			custom++
		}
		if folder == "" || len(folder) > 200 || strings.HasPrefix(folder, "/") || strings.HasSuffix(folder, "/") || strings.Contains(folder, "//") || strings.HasPrefix(folder, "~") {
			return fmt.Errorf("keepHomeFolders entry %q must be a relative home folder path of at most 200 characters", folder)
		}
		for _, segment := range strings.Split(folder, "/") {
			if segment == "" || segment == "." || segment == ".." {
				return fmt.Errorf("keepHomeFolders entry %q contains an invalid path segment", folder)
			}
			for _, r := range segment {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-+@", r)) {
					return fmt.Errorf("keepHomeFolders entry %q contains an unsupported character", folder)
				}
			}
		}
		if _, ok := seen[folder]; ok {
			return fmt.Errorf("keepHomeFolders entry %q is duplicated", folder)
		}
		seen[folder] = struct{}{}
		for other := range seen {
			if other != folder && (strings.HasPrefix(other, folder+"/") || strings.HasPrefix(folder, other+"/")) {
				return fmt.Errorf("keepHomeFolders entries %q and %q overlap", other, folder)
			}
		}
		for _, reserved := range managed {
			if folder == reserved || strings.HasPrefix(folder, reserved+"/") || (strings.HasPrefix(reserved, folder+"/") && folder != ".config" && folder != ".local") {
				return fmt.Errorf("keepHomeFolders entry %q overlaps managed home path %q", folder, reserved)
			}
		}
	}
	if custom > maxCustomKeepHomeFolders {
		return fmt.Errorf("keepHomeFolders allows at most %d custom entries in addition to .config and .local", maxCustomKeepHomeFolders)
	}
	return nil
}

func (p *Provisioner) validateKeepHomeFoldersForAgent(ctx context.Context, folders []string, mode string, agentType AgentType) error {
	if len(folders) == 0 {
		return nil
	}
	definition, err := p.AgentDefinitionSpec(ctx, agentType)
	if err != nil {
		return fmt.Errorf("keepHomeFolders: %w", err)
	}
	return validateKeepHomeFolders(folders, mode, definition)
}

func keepHomeFoldersSkillNote(spec StoredSpec, home string) string {
	if spec.Mode == "task" {
		return "\n\n## Home persistence\n\nThis task agent's home directory is temporary and is deleted when the task pod ends."
	}
	paths := make([]string, 0, len(spec.KeepHomeFolders))
	for _, folder := range spec.KeepHomeFolders {
		paths = append(paths, filepath.Clean(filepath.Join(home, folder)))
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return "\n\n## Home persistence\n\nNo additional home folders are kept. AgentHive-managed config, data, uploads, and skills paths are mounted on persistent volumes; all other files under your home directory are lost when the pod restarts."
	}
	return "\n\n## Home persistence\n\nThese selected home folders are kept on the agent's data volume across pod restarts:\n\n" + strings.Join(paths, "\n") + "\n\nAgentHive-managed config, data, uploads, and skills paths also use persistent volumes. All other files under your home directory are lost when the pod restarts."
}
