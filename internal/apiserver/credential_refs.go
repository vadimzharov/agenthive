package apiserver

import (
	"context"
	"log"

	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// addCredentialRefs annotates instances from one metadata snapshot. A failed
// store read is logged once and leaves credentialRefs absent; instance reads
// remain available and the UI falls back to its existing missing-item state.
func (s *Server) addCredentialRefs(ctx context.Context, list []*instances.Instance) {
	if s.creds == nil || len(list) == 0 {
		return
	}
	metadata, err := s.creds.CredentialMetadataList(ctx)
	if err != nil {
		log.Printf("list credential metadata for instance responses: %v", err)
		return
	}
	byID := make(map[string]credentials.CredentialMetadata, len(metadata))
	for _, item := range metadata {
		byID[item.ID] = item
	}
	identity := identityFromContext(ctx)
	owner := instances.EffectiveOwner(identity.Subject)
	isAdmin := roleFromContext(ctx) == "admin"
	for _, inst := range list {
		if inst == nil {
			continue
		}
		inst.CredentialRefs = credentialRefsForSpec(inst.Spec, byID, owner, isAdmin)
	}
}

func credentialRefsForSpec(spec instances.StoredSpec, byID map[string]credentials.CredentialMetadata, owner string, isAdmin bool) []instances.CredentialReference {
	refs := make([]instances.CredentialReference, 0)
	add := func(id, name, kind string) {
		if id == "" {
			return
		}
		meta, found := byID[id]
		state := "deleted"
		if found {
			state = "available"
			ownerCredential := isAdmin && instances.EffectiveOwner(meta.Owner) == instances.EffectiveOwner(spec.Owner)
			if !credentials.CredentialMetadataVisible(meta, owner, isAdmin) && !ownerCredential {
				state = "notShared"
			}
		}
		// Older specs may have stored the stable ID in the display-name slot.
		// Repair it from metadata only when the caller can see the credential.
		if found && state == "available" && (name == "" || name == id) {
			name = meta.Name
		}
		if name == "" {
			name = id
		}
		ref := instances.CredentialReference{ID: id, Name: name, Kind: kind, State: state}
		if kind == "env" && found && state == "available" {
			ref.EnvKeys = append([]string(nil), meta.EnvKeys...)
		}
		refs = append(refs, ref)
	}
	if spec.SSHCredentialID != "" {
		add(spec.SSHCredentialID, spec.SSHCredentialName, "ssh")
	} else if spec.SSHCredentialName != "" {
		add(spec.SSHCredentialName, spec.SSHCredentialName, "ssh")
	}
	for i, id := range spec.EnvCredentialIDs {
		name := ""
		if i < len(spec.EnvCredentialNames) {
			name = spec.EnvCredentialNames[i]
		}
		add(id, name, "env")
	}
	if len(spec.EnvCredentialIDs) == 0 {
		for _, name := range spec.EnvCredentialNames {
			add(name, name, "env")
		}
	}
	for i, id := range spec.FileCredentialIDs {
		name := ""
		if i < len(spec.FileCredentialNames) {
			name = spec.FileCredentialNames[i]
		}
		add(id, name, "file")
	}
	if len(spec.FileCredentialIDs) == 0 {
		for _, name := range spec.FileCredentialNames {
			add(name, name, "file")
		}
	}
	for i, id := range spec.DockerConfigCredentialIDs {
		name := ""
		if i < len(spec.DockerConfigCredentialNames) {
			name = spec.DockerConfigCredentialNames[i]
		}
		add(id, name, "registry")
	}
	return refs
}
