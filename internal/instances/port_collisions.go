package instances

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type containerPortUse struct {
	name       string
	port       int32
	capability bool
}

// These are the ports declared by AgentHive's own containers in
// charts/agenthive-instance/templates/statefulset.yaml (including the
// conditional browser containers and the agent's web/terminal listeners).
var harnessContainerPorts = []containerPortUse{
	{name: "opencode web", port: 4096},
	{name: "agent terminal", port: 7681},
	{name: "browser UI", port: 5800},
	{name: "browser CDP", port: 9222},
}

func validateContainerPortCollisions(uses []containerPortUse) error {
	for i, use := range uses {
		for _, other := range uses[i+1:] {
			if use.port != other.port || (!use.capability && !other.capability) {
				continue
			}
			if use.capability && other.capability {
				return fmt.Errorf("capabilities %s and %s both use container port %d", use.name, other.name, use.port)
			}
			capability, harness := use, other
			if !capability.capability {
				capability, harness = other, use
			}
			return fmt.Errorf("capability %s and %s both use container port %d", capability.name, harness.name, use.port)
		}
	}
	return nil
}

func enabledCapabilityPortUses(enabled map[string]json.RawMessage, capabilities []v1alpha1.AgentCapability) []containerPortUse {
	var uses []containerPortUse
	for i := range capabilities {
		capability := &capabilities[i]
		if !capabilityMapEnables(enabled, capability.Name) || capability.Spec.Agent == nil {
			continue
		}
		for _, sidecar := range capability.Spec.Agent.Sidecars {
			for _, port := range sidecar.Ports {
				uses = append(uses, containerPortUse{name: capability.Name, port: port.ContainerPort, capability: true})
			}
		}
	}
	return uses
}

func (p *Provisioner) validateCapabilityContainerPorts(ctx context.Context, spec *StoredSpec) error {
	uses := append([]containerPortUse(nil), harnessContainerPorts...)
	if p.extensionRenderer == nil || p.extensionRenderer.capClient == nil {
		return nil
	}
	var list v1alpha1.AgentCapabilityList
	if err := p.extensionRenderer.capClient.List(ctx, &list, client.InNamespace(p.extensionRenderer.capNamespace)); err != nil {
		return fmt.Errorf("listing AgentCapabilities for port validation: %w", err)
	}
	uses = append(uses, enabledCapabilityPortUses(spec.Capabilities, list.Items)...)
	return validateContainerPortCollisions(uses)
}
