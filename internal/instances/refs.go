package instances

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// References from an instance to library items (issue #101).
//
// An instance names credentials and custom skills by reference; their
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
func (p *Provisioner) validateReferences(ctx context.Context, sshName string, envNames, registryNames, skills []string) error {
	check := func(slot, kind, name string) error {
		if p.creds == nil {
			return fmt.Errorf("credential library is not configured")
		}
		have, err := p.creds.CredentialKind(ctx, name)
		if err != nil {
			return fmt.Errorf("checking %s credential %q: %w", slot, name, err)
		}
		if have == "" {
			return fmt.Errorf("%s credential %q does not exist -- detach it or recreate it", slot, name)
		}
		if have != kind {
			return fmt.Errorf("%s credential %q is of kind %s, not %s -- detach it or pick a %s credential", slot, name, have, kind, kind)
		}
		return nil
	}
	if sshName != "" {
		if err := check("SSH", "ssh", sshName); err != nil {
			return err
		}
	}
	for _, name := range envNames {
		if err := check("env", "env", name); err != nil {
			return err
		}
	}
	for _, name := range registryNames {
		if err := check("registry", "registry", name); err != nil {
			return err
		}
	}
	if _, err := p.resolveCustomSkills(ctx, skills); err != nil {
		return err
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
}

// ReferenceUsage returns which instances refer to which credentials and
// repo URLs, each list sorted.
func (p *Provisioner) ReferenceUsage(ctx context.Context) (ReferenceUsage, error) {
	specs, err := p.store.List(ctx)
	if err != nil {
		return ReferenceUsage{}, err
	}
	return referenceUsage(specs), nil
}

func referenceUsage(specs []StoredSpec) ReferenceUsage {
	u := ReferenceUsage{Credentials: map[string][]string{}, RepoURLs: map[string][]string{}}
	add := func(m map[string][]string, key, inst string) {
		for _, have := range m[key] {
			if have == inst {
				return
			}
		}
		m[key] = append(m[key], inst)
	}
	for _, spec := range specs {
		if spec.SSHCredentialName != "" {
			add(u.Credentials, spec.SSHCredentialName, spec.Name)
		}
		for _, n := range spec.EnvCredentialNames {
			add(u.Credentials, n, spec.Name)
		}
		for _, n := range spec.DockerConfigCredentialNames {
			add(u.Credentials, n, spec.Name)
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
