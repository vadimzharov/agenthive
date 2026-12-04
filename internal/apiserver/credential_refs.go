package apiserver

import (
	"context"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// addCredentialRefs annotates an instance with the credentials attached to
// it and whether each credential is available to this caller.
func (s *Server) addCredentialRefs(ctx context.Context, inst *instances.Instance) error {
	if inst == nil || s.creds == nil {
		return nil
	}
	owner := instances.EffectiveOwner(identityFromContext(ctx).Subject)
	accessible, err := s.creds.AccessibleCredentialIDs(ctx, owner)
	if err != nil {
		return err
	}
	visible := make(map[string]bool, len(accessible))
	for _, id := range accessible {
		visible[id] = true
	}
	spec := inst.Spec
	refs := make([]instances.CredentialReference, 0)
	add := func(id, name, kind string) error {
		if id == "" {
			return nil
		}
		state := "available"
		meta, found, err := s.creds.CredentialByID(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			state = "deleted"
		} else if !visible[id] {
			state = "notShared"
		}
		// For an inaccessible credential, only return the name already
		// recorded on the instance. Registry IDs historically lacked a
		// display name, so resolve that one from the credential store.
		if name == "" && kind == "registry" && found {
			name = meta.Name
		}
		if name == "" {
			name = id
		}
		refs = append(refs, instances.CredentialReference{ID: id, Name: name, Kind: kind, State: state})
		return nil
	}
	if spec.SSHCredentialID != "" {
		if err := add(spec.SSHCredentialID, spec.SSHCredentialName, "ssh"); err != nil {
			return err
		}
	} else if spec.SSHCredentialName != "" {
		if err := add(spec.SSHCredentialName, spec.SSHCredentialName, "ssh"); err != nil {
			return err
		}
	}
	for i, id := range spec.EnvCredentialIDs {
		name := ""
		if i < len(spec.EnvCredentialNames) {
			name = spec.EnvCredentialNames[i]
		}
		if err := add(id, name, "env"); err != nil {
			return err
		}
	}
	if len(spec.EnvCredentialIDs) == 0 {
		for _, name := range spec.EnvCredentialNames {
			if err := add(name, name, "env"); err != nil {
				return err
			}
		}
	}
	for i, id := range spec.FileCredentialIDs {
		name := ""
		if i < len(spec.FileCredentialNames) {
			name = spec.FileCredentialNames[i]
		}
		if err := add(id, name, "file"); err != nil {
			return err
		}
	}
	if len(spec.FileCredentialIDs) == 0 {
		for _, name := range spec.FileCredentialNames {
			if err := add(name, name, "file"); err != nil {
				return err
			}
		}
	}
	for i, id := range spec.DockerConfigCredentialIDs {
		name := ""
		if i < len(spec.DockerConfigCredentialNames) {
			name = spec.DockerConfigCredentialNames[i]
		}
		if err := add(id, name, "registry"); err != nil {
			return err
		}
	}
	inst.CredentialRefs = refs
	return nil
}
