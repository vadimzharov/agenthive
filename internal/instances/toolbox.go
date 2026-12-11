package instances

import (
	"context"
	"fmt"
	"strings"
)

// The toolbox (issue #102). Every agent pod gets two layers -- see
// charts/agenthive-instance's toolchain helpers (_helpers.tpl):
//
//   - the agent-runtime image (agents/agent-runtime), ALWAYS mounted: the
//     only source of what the pod needs to boot and serve its terminal
//     (tini, su-exec, tmux, ttyd, terminfo, ps) plus the Claude/Codex CLIs,
//     each running on the runtime's own libraries;
//   - the toolbox (agents/agent-tools, or a user-built image with the same
//     layout), OPTIONAL: it only adds tools on PATH. Nothing in the pod's
//     startup depends on it, so a custom toolbox that lacks the runtime's
//     pieces -- or no toolbox at all -- still gets a working agent and TTY.

// RuntimeImage is the fleet-wide agent-runtime image, mounted into every
// agent pod -- one value, not a catalog like HarnessToolImage: it only has
// to boot the pod and run the agent, so there's nothing for an instance to
// pick a variant of. Read fresh on
// every Create/Update, like HarnessCapabilityImages.
type RuntimeImage struct {
	Repository     string `json:"repository"`
	Tag            string `json:"tag"`
	PullCredential string `json:"pullCredential,omitempty"`
}

const (
	harnessRuntimeRepositoryKey = "harness.runtime.repository"
	harnessRuntimeTagKey        = "harness.runtime.tag"
)

// SetDefaultRuntimeImage sets the operator-supplied agent-runtime image
// (the agenthive chart's instanceDefaults.runtimeImage, passed in as env
// vars -- see cmd/agenthive), used field by field when nothing is saved.
func (s *AgentSettingsStore) SetDefaultRuntimeImage(repository, tag string) {
	s.defaultRuntimeRepository = strings.TrimSpace(repository)
	s.defaultRuntimeTag = strings.TrimSpace(tag)
}

// GetRuntimeImage returns the effective agent-runtime image: a saved
// override, else the chart default, field by field. Both can be empty --
// requireRuntimeImage turns that into an error on Create/Update.
func (s *AgentSettingsStore) GetRuntimeImage(ctx context.Context) (RuntimeImage, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return RuntimeImage{}, err
	}
	out := RuntimeImage{Repository: s.defaultRuntimeRepository, Tag: s.defaultRuntimeTag}
	if v := data[harnessRuntimeRepositoryKey]; v != "" {
		out.Repository = v
	}
	if v := data[harnessRuntimeTagKey]; v != "" {
		out.Tag = v
	}
	out.PullCredential = data["harness.runtime.pullCredential"]
	return out, nil
}

// SetRuntimeImage saves the fleet-wide agent-runtime image. Empty fields
// mean "use the chart default".
func (s *AgentSettingsStore) SetRuntimeImage(ctx context.Context, img RuntimeImage) error {
	return s.updateConfigMapData(ctx, func(data map[string]string) {
		data[harnessRuntimeRepositoryKey] = strings.TrimSpace(img.Repository)
		data[harnessRuntimeTagKey] = strings.TrimSpace(img.Tag)
		data["harness.runtime.pullCredential"] = strings.TrimSpace(img.PullCredential)
	})
}

// requireRuntimeImage rejects a Create/Update when no runtime image is
// configured -- every agent pod needs it to boot, and without it the chart
// refuses to render, so fail with a clear message up front instead.
func requireRuntimeImage(img RuntimeImage) error {
	if img.Repository == "" || img.Tag == "" {
		return validationErrorf("no agent-runtime image configured: every agent pod needs it -- set one on the Harness page (Toolbox tab), or set the agenthive chart's instanceDefaults.runtimeImage")
	}
	return nil
}

// validateToolbox enforces what needs the full toolbox (issue #102): with
// it off there's no git or ssh in the agent container, so repo clones and
// an SSH credential are rejected, as is every capability whose
// RequiresToolbox says the agent drives it through a toolbox binary.
func validateToolbox(spec StoredSpec) error {
	if !spec.ToolboxDisabled {
		return nil
	}
	if len(spec.cloneRepos()) > 0 {
		return validationErrorf("cloning repositories needs git, which is only in the toolbox: turn the toolbox on, or remove the repositories")
	}
	if spec.SSHCredentialID != "" || spec.SSHCredentialName != "" {
		return validationErrorf("an SSH credential needs git/ssh, which are only in the toolbox: turn the toolbox on, or detach the SSH credential")
	}
	for _, cap := range capabilityRegistry {
		if cap.RequiresToolbox() && cap.Enabled(spec) {
			return validationErrorf("%s needs tools that are only in the toolbox: turn the toolbox on, or turn %s off", cap.Name(), cap.Name())
		}
	}
	// k8s-sandbox is handled by the generic capability namespace path,
	// not the registered capability, but still requires the toolbox.
	if spec.K8sSandboxEnabled {
		return validationErrorf("k8s-sandbox needs tools that are only in the toolbox: turn the toolbox on, or turn k8s-sandbox off")
	}
	return nil
}

// toolboxCheckSpec builds just the StoredSpec fields validateToolbox reads
// from a CreateRequest, so CheckCreateAvailable can run the same rules as
// Create without assembling a whole spec.
func toolboxCheckSpec(req CreateRequest) StoredSpec {
	toolboxDisabled := req.Capabilities != nil && !capabilityMapEnables(req.Capabilities, "toolbox")
	return StoredSpec{
		ToolboxDisabled:         toolboxDisabled,
		Repos:                   normalizeRepos(req.Repos, req.RepoURL, req.RepoRef),
		SSHCredentialName:       req.SSHCredentialName,
		BuildkitEnabled:         capabilityMapEnables(req.Capabilities, "buildkit"),
		RegistryEnabled:         capabilityMapEnables(req.Capabilities, "registry"),
		K8sSandboxEnabled:       capabilityMapEnables(req.Capabilities, "k8s-sandbox"),
		BrowserEnabled:          capabilityMapEnables(req.Capabilities, "browser"),
		CodeServerEnabled:       capabilityMapEnables(req.Capabilities, "code-server"),
		K8sAwarenessEnabled:     capabilityMapEnables(req.Capabilities, "k8s-awareness"),
		OpencodeTerminalEnabled: capabilityMapEnables(req.Capabilities, "terminal"),
	}
}

// checkRuntimeImage resolves the fleet runtime image and fails if none is
// configured -- shared by Create, Update and the create pre-flight.
func (p *Provisioner) checkRuntimeImage(ctx context.Context) error {
	img, err := p.agentSettings.GetRuntimeImage(ctx)
	if err != nil {
		return fmt.Errorf("resolving agent-runtime image: %w", err)
	}
	return requireRuntimeImage(img)
}
