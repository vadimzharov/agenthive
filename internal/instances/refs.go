package instances

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/vadimzharov/agenthive/internal/credentials"
)

// References from an instance to library items (issue #101).
//
// An instance references credentials and custom skills by stable ID; names remain for display.
// content is copied in by the controller on every apply. Deleting an
// item that's still attached is blocked by the API (409), but a reference
// can still dangle: objects removed by hand in Kubernetes, a race between
// the in-use check and the delete, or records from before the checks
// existed. A dangling reference never affects the running pod (it reads
// the instance's own copied Secret/ConfigMap), only the next apply -- so
// Create/Update reject it up front with a 400 naming the item, rather
// than saving a spec the controller can never apply (it would fail and
// retry forever). The Edit dialog shows such items so they can be
// detached.
//
// Saved repositories are different: an instance keeps its own copy of
// the URL, so deleting one is harmless and never blocked.

// validateReferences checks that every credential and custom skill spec
// names exists (and that each credential is the kind of the slot it's
// in). Only called with a spec's complete, merged references, so an
// Update that detaches the missing item passes.
func (p *Provisioner) validateReferences(ctx context.Context, sshID string, envIDs, registryIDs, skills []string) error {
	check := func(slot, kind, id string) error {
		validator, ok := p.creds.(CredentialValidator)
		if !ok {
			return fmt.Errorf("credential library is not configured")
		}
		have, err := validator.CredentialKind(ctx, id)
		if err != nil {
			return fmt.Errorf("checking %s credential %q: %w", slot, id, err)
		}
		if have == "" {
			return fmt.Errorf("%s credential %q does not exist -- detach it or recreate it", slot, id)
		}
		if have != kind {
			return fmt.Errorf("%s credential %q is of kind %s, not %s -- detach it or pick one of kind %s", slot, id, have, kind, kind)
		}
		return nil
	}
	if sshID != "" {
		if err := check("SSH", "ssh", sshID); err != nil {
			return err
		}
	}
	for _, id := range envIDs {
		if id == "" {
			continue
		}
		if err := check("env", "env", id); err != nil {
			return err
		}
	}
	for _, id := range registryIDs {
		if id == "" {
			continue
		}
		if err := check("registry", "registry", id); err != nil {
			return err
		}
	}
	if _, err := p.resolveCustomSkills(ctx, skills); err != nil {
		return err
	}
	return nil
}

func (p *Provisioner) resolveCredentialReferences(ctx context.Context, owner string, sshName, sshID string, envNames, envIDs, registryNames, registryIDs []string, existingIDs map[string]bool) (string, []string, []string, []string, error) {
	envIDsProvided := len(envIDs) > 0
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		if sshID == "" {
			sshID = sshName
		}
		if envIDs == nil {
			envIDs = append([]string(nil), envNames...)
		}
		if registryIDs == nil {
			registryIDs = append([]string(nil), registryNames...)
		}
		return sshID, envIDs, append([]string(nil), envNames...), registryIDs, nil
	}
	accessible, err := reader.AccessibleCredentialIDs(ctx, effectiveOwner(owner))
	if err != nil {
		return "", nil, nil, nil, err
	}
	resolve := func(id, name, kind string) (string, error) {
		var meta CredentialMetadata
		var found bool
		if id != "" {
			meta, found, err = reader.CredentialByID(ctx, id)
		} else if name != "" {
			meta, found, err = reader.ResolveCredentialName(ctx, name, accessible)
		} else {
			return "", nil
		}
		if errors.Is(err, credentials.ErrNameAmbiguous) {
			return "", err
		}
		if err != nil {
			return "", err
		}
		key := id
		if key == "" {
			key = name
		}
		// Already attached to this instance: accepted on the ID path
		// without the accessibility check, but still validated to exist
		// and be the right kind.
		if existingIDs != nil && existingIDs[id] {
			if meta.Kind != kind {
				return "", fmt.Errorf("%s credential %q is of kind %s, not %s", kind, key, meta.Kind, kind)
			}
			return meta.ID, nil
		}
		if !found || !containsString(accessible, meta.ID) {
			return "", fmt.Errorf("%s credential %q does not exist -- detach it or recreate it", kind, key)
		}
		if meta.Kind != kind {
			return "", fmt.Errorf("%s credential %q is of kind %s, not %s", kind, key, meta.Kind, kind)
		}
		return meta.ID, nil
	}
	sshID, err = resolve(sshID, sshName, "ssh")
	if err != nil {
		return "", nil, nil, nil, err
	}
	resolveList := func(ids, names []string, kind string) ([]string, error) {
		out := make([]string, 0, max(len(ids), len(names)))
		if len(ids) > 0 {
			for _, id := range ids {
				resolved, err := resolve(id, "", kind)
				if err != nil {
					return nil, err
				}
				out = append(out, resolved)
			}
			return out, nil
		}
		for _, name := range names {
			resolved, err := resolve("", name, kind)
			if err != nil {
				return nil, err
			}
			out = append(out, resolved)
		}
		return out, nil
	}
	envIDs, err = resolveList(envIDs, envNames, "env")
	if err != nil {
		return "", nil, nil, nil, err
	}
	registryIDs, err = resolveList(registryIDs, registryNames, "registry")
	if err != nil {
		return "", nil, nil, nil, err
	}
	resolvedEnvNames := append([]string(nil), envNames...)
	if len(envIDs) > 0 && (len(envNames) == 0 || envIDsProvided) {
		resolvedEnvNames = make([]string, len(envIDs))
		for i, id := range envIDs {
			if meta, found, err := reader.CredentialByID(ctx, id); err != nil {
				return "", nil, nil, nil, err
			} else if found {
				resolvedEnvNames[i] = meta.Name
			}
		}
	}
	return sshID, envIDs, resolvedEnvNames, registryIDs, nil
}

func (p *Provisioner) resolveFileCredentialReferences(ctx context.Context, owner string, names, ids []string, existing map[string]bool) ([]string, []string, error) {
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		if ids == nil {
			ids = append([]string(nil), names...)
		}
		return ids, names, nil
	}
	accessible, err := reader.AccessibleCredentialIDs(ctx, effectiveOwner(owner))
	if err != nil {
		return nil, nil, err
	}
	out := make([]string, 0, max(len(ids), len(names)))
	resolve := func(id, name string) (CredentialMetadata, error) {
		var m CredentialMetadata
		var found bool
		if id != "" {
			m, found, err = reader.CredentialByID(ctx, id)
		} else {
			m, found, err = reader.ResolveCredentialName(ctx, name, accessible)
		}
		if err != nil {
			return m, err
		}
		key := id
		if key == "" {
			key = name
		}
		if (!found || !containsString(accessible, m.ID)) && (existing == nil || !existing[id]) {
			return m, fmt.Errorf("file credential %q does not exist -- detach it or recreate it", key)
		}
		if m.Kind != "file" {
			return m, fmt.Errorf("credential %q is of kind %s, not file", key, m.Kind)
		}
		return m, nil
	}
	if len(ids) > 0 {
		for _, id := range ids {
			m, e := resolve(id, "")
			if e != nil {
				return nil, nil, e
			}
			out = append(out, m.ID)
		}
	} else {
		for _, name := range names {
			m, e := resolve("", name)
			if e != nil {
				return nil, nil, e
			}
			out = append(out, m.ID)
		}
	}
	resolvedNames := make([]string, len(out))
	for i, id := range out {
		m, _, e := reader.CredentialByID(ctx, id)
		if e != nil {
			return nil, nil, e
		}
		resolvedNames[i] = m.Name
	}
	return out, resolvedNames, nil
}

func credentialRefs(ids, names []string) []string {
	if ids == nil {
		return names
	}
	out := append([]string(nil), ids...)
	for i := range out {
		if out[i] == "" && i < len(names) {
			out[i] = names[i]
		}
	}
	return out
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func (p *Provisioner) authorizeCredentialAttachments(ctx context.Context, existing *StoredSpec, sshID string, envIDs, registryIDs []string) error {
	reader, ok := p.creds.(CredentialMetadataReader)
	if !ok {
		return nil
	}
	owner := effectiveOwner(ActorFrom(ctx))
	accessible, err := reader.AccessibleCredentialIDs(ctx, owner)
	if err != nil {
		return err
	}
	old := map[string]bool{}
	if existing != nil {
		old[existing.SSHCredentialID] = existing.SSHCredentialID != ""
		for _, id := range existing.EnvCredentialIDs {
			old[id] = true
		}
		for _, id := range existing.DockerConfigCredentialIDs {
			old[id] = true
		}
	}
	slots := []struct {
		id   string
		slot string
	}{
		{sshID, "SSH"},
	}
	for _, id := range envIDs {
		slots = append(slots, struct {
			id   string
			slot string
		}{id, "env"})
	}
	for _, id := range registryIDs {
		slots = append(slots, struct {
			id   string
			slot string
		}{id, "registry"})
	}
	for _, s := range slots {
		if s.id == "" || old[s.id] || containsString(accessible, s.id) {
			continue
		}
		return fmt.Errorf("%s credential %q does not exist -- detach it or recreate it", s.slot, s.id)
	}
	return nil
}

// ReferenceUsage maps each library item to the instances that refer to
// it, for the "used by" lists on the Credentials and Repositories pages.
// Read from stored specs only (no per-instance cluster calls).
type ReferenceUsage struct {
	// Credentials: credential name -> instance names.
	Credentials map[string][]string
	// RepoURLs: normalized repo URL (see repoURLKey) -> instance names.
	RepoURLs map[string][]string
	// TemplateCredentials maps credential ID to template names.
	TemplateCredentials       map[string][]string
	HiddenTemplateCredentials map[string]int
}

// ReferenceUsage returns which instances refer to which credentials and
// repo URLs, each list sorted.
func (p *Provisioner) ReferenceUsage(ctx context.Context) (ReferenceUsage, error) {
	specs, err := p.store.ListSpecs(ctx)
	if err != nil {
		return ReferenceUsage{}, err
	}
	u := referenceUsage(specs)
	if p.agentSettings != nil {
		add := func(id, where string) {
			if id != "" {
				u.Credentials[id] = append(u.Credentials[id], where)
			}
		}
		imgs, _, err := p.agentSettings.GetHarnessToolImages(ctx)
		if err != nil {
			return ReferenceUsage{}, err
		}
		for _, img := range imgs {
			add(img.PullCredential, fmt.Sprintf("toolbox catalog entry %q", img.Name))
		}
		img, err := p.agentSettings.GetRuntimeImage(ctx)
		if err != nil {
			return ReferenceUsage{}, err
		}
		add(img.PullCredential, "agent-runtime")
		capabilityImages, err := p.agentSettings.GetHarnessCapabilityImages(ctx)
		if err != nil {
			return ReferenceUsage{}, err
		}
		add(capabilityImages.BuildkitPullCredential, "BuildKit image")
		add(capabilityImages.RegistryPullCredential, "registry image")
		add(capabilityImages.CodeServerPullCredential, "code-server image")
		add(capabilityImages.BrowserPullCredential, "browser image")
		add(capabilityImages.BrowserHeadlessPullCredential, "headless browser image")
	}
	for _, values := range u.Credentials {
		sort.Strings(values)
	}
	return u, nil
}

func referenceUsage(specs []StoredSpec) ReferenceUsage {
	u := ReferenceUsage{Credentials: map[string][]string{}, RepoURLs: map[string][]string{}, TemplateCredentials: map[string][]string{}, HiddenTemplateCredentials: map[string]int{}}
	add := func(m map[string][]string, key, inst string) {
		for _, have := range m[key] {
			if have == inst {
				return
			}
		}
		m[key] = append(m[key], inst)
	}
	for _, spec := range specs {
		if spec.SSHCredentialID != "" {
			add(u.Credentials, spec.SSHCredentialID, spec.Name)
		} else if spec.SSHCredentialName != "" {
			add(u.Credentials, spec.SSHCredentialName, spec.Name)
		}
		for _, id := range credentialRefs(spec.EnvCredentialIDs, spec.EnvCredentialNames) {
			add(u.Credentials, id, spec.Name)
		}
		for _, id := range credentialRefs(spec.DockerConfigCredentialIDs, spec.DockerConfigCredentialNames) {
			add(u.Credentials, id, spec.Name)
		}
		for _, id := range credentialRefs(spec.FileCredentialIDs, spec.FileCredentialNames) {
			add(u.Credentials, id, spec.Name)
		}
		for _, r := range normalizeRepos(spec.Repos, spec.RepoURL, "") {
			add(u.RepoURLs, RepoURLKey(r.URL), spec.Name)
		}
	}
	for _, m := range []map[string][]string{u.Credentials, u.RepoURLs} {
		for _, v := range m {
			sort.Strings(v)
		}
	}
	return u
}

// RepoURLKey normalizes a repo URL for "same repository" matching:
// surrounding space, a trailing slash and a trailing ".git" don't make
// it a different repo.
func RepoURLKey(url string) string {
	url = strings.TrimSuffix(strings.TrimSpace(url), "/")
	return strings.TrimSuffix(url, ".git")
}
