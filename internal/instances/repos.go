package instances

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
)

// RepoSpec is one git repository to clone into a new instance's
// `workspace` PVC (issue #22). Ref is an optional branch/tag passed as
// `git clone --branch`; empty means the remote's default branch.
type RepoSpec struct {
	URL string `json:"url"`
	Ref string `json:"ref,omitempty"`
}

// CloneTarget is one entry of the resolved clone plan: what gets cloned
// where. Dir is relative to /workspace ("" means the workspace root
// itself, only ever valid for a single repo); Path is the absolute
// in-pod path, for display.
type CloneTarget struct {
	URL  string `json:"url"`
	Ref  string `json:"ref,omitempty"`
	Dir  string `json:"dir"`
	Path string `json:"path"`
}

// scpLikeSSHURL matches git's scp-style SSH syntax, user@host:path. A
// user is required: a bare "host:path" is indistinguishable from some
// local paths, and every real hosting provider uses git@ anyway.
var scpLikeSSHURL = regexp.MustCompile(`^[A-Za-z0-9._~-]+@[A-Za-z0-9.-]+:[^\s]+$`)

// repoDirNamePattern restricts clone directory names to something that's
// safe as a single path segment -- the name is derived from an
// admin-supplied URL and ends up as a filesystem path inside the clone
// Job, so anything outside this set is rejected rather than escaped.
var repoDirNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// errNonSSHRepoURL is the shared explanation for every non-SSH URL shape.
const nonSSHRepoURLHint = "only SSH repository URLs are supported (git@host:org/repo.git or ssh://[user@]host[:port]/path) -- HTTPS/HTTP clones would need credentials AgentHive doesn't support; attach an SSH credential with access to the repo instead"

// ValidateSSHRepoURL accepts only SSH clone URLs: scp-style
// git@host:org/repo(.git) and ssh://[user@]host[:port]/path. Everything
// else -- https://, http://, git://, file://, local paths -- is rejected.
func ValidateSSHRepoURL(raw string) error {
	u := strings.TrimSpace(raw)
	if u == "" {
		return errors.New("repository URL is required")
	}
	if strings.ContainsAny(u, " \t\r\n") {
		return fmt.Errorf("repository URL %q must not contain whitespace", u)
	}
	if strings.HasPrefix(u, "-") {
		return fmt.Errorf("repository URL %q must not start with '-'", u)
	}
	if i := strings.Index(u, "://"); i >= 0 {
		scheme := strings.ToLower(u[:i])
		if scheme != "ssh" {
			return fmt.Errorf("repository URL %q: %s", u, nonSSHRepoURLHint)
		}
		parsed, err := url.Parse(u)
		if err != nil {
			return fmt.Errorf("repository URL %q: %w", u, err)
		}
		if parsed.Hostname() == "" {
			return fmt.Errorf("repository URL %q: missing host", u)
		}
		if parsed.RawQuery != "" || parsed.Fragment != "" {
			return errors.New("SSH repository URLs must not include query or fragment data")
		}
		if parsed.User != nil {
			if _, hasPassword := parsed.User.Password(); hasPassword {
				return errors.New("SSH repository URLs must not include a password")
			}
		}
		if strings.Trim(parsed.Path, "/") == "" {
			return fmt.Errorf("repository URL %q: missing repository path", u)
		}
		return nil
	}
	if scpLikeSSHURL.MatchString(u) {
		return nil
	}
	return fmt.Errorf("repository URL %q: %s", u, nonSSHRepoURLHint)
}

// repoPath returns the path portion of an (already validated) SSH URL.
func repoPath(u string) string {
	if strings.Contains(u, "://") {
		if parsed, err := url.Parse(u); err == nil {
			return parsed.Path
		}
		return u
	}
	if i := strings.Index(u, ":"); i >= 0 {
		return u[i+1:]
	}
	return u
}

// RepoDirName returns the directory plain `git clone <url>` would create:
// the last path segment, minus a trailing ".git".
func RepoDirName(u string) string {
	p := strings.TrimRight(repoPath(strings.TrimSpace(u)), "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	return strings.TrimSuffix(p, ".git")
}

// normalizeRepoURL is the duplicate-detection key: trailing "/" and
// ".git" don't make two URLs different repositories.
func normalizeRepoURL(u string) string {
	return strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(u), "/"), ".git")
}

func validateRepoRef(ref string) error {
	if ref == "" {
		return nil
	}
	if strings.ContainsAny(ref, " \t\r\n") {
		return fmt.Errorf("branch/tag %q must not contain whitespace", ref)
	}
	if strings.HasPrefix(ref, "-") {
		return fmt.Errorf("branch/tag %q must not start with '-'", ref)
	}
	return nil
}

// normalizeRepos trims every entry and folds the legacy single
// RepoURL/RepoRef pair into the list when no list was sent.
func normalizeRepos(repos []RepoSpec, legacyURL, legacyRef string) []RepoSpec {
	if len(repos) == 0 && strings.TrimSpace(legacyURL) != "" {
		repos = []RepoSpec{{URL: legacyURL, Ref: legacyRef}}
	}
	out := make([]RepoSpec, 0, len(repos))
	for _, r := range repos {
		out = append(out, RepoSpec{URL: strings.TrimSpace(r.URL), Ref: strings.TrimSpace(r.Ref)})
	}
	return out
}

// planClone resolves where each repo lands: a single repo goes to the
// workspace root unless intoSubdir; two or more always get their own
// subdirectory. Doesn't validate -- see validateClonePlan.
func planClone(repos []RepoSpec, intoSubdir bool) []CloneTarget {
	useSubdirs := len(repos) > 1 || intoSubdir
	out := make([]CloneTarget, 0, len(repos))
	for _, r := range repos {
		t := CloneTarget{URL: r.URL, Ref: r.Ref, Path: "/workspace"}
		if useSubdirs {
			t.Dir = RepoDirName(r.URL)
			t.Path = "/workspace/" + t.Dir
		}
		out = append(out, t)
	}
	return out
}

// validateClonePlan is the full set of fast, knowable failures for a
// create request's repo list: SSH-only URLs, sane refs, no duplicate
// repos, no two repos landing in the same directory, and an SSH
// credential attached at all (every URL is SSH, so cloning without one
// can only fail -- later and slower, inside the clone Job).
func validateClonePlan(repos []RepoSpec, intoSubdir bool, sshCredentialName string) error {
	if len(repos) == 0 {
		return nil
	}
	seenURL := map[string]bool{}
	for _, r := range repos {
		if err := ValidateSSHRepoURL(r.URL); err != nil {
			return err
		}
		if err := validateRepoRef(r.Ref); err != nil {
			return fmt.Errorf("repository %q: %w", r.URL, err)
		}
		key := normalizeRepoURL(r.URL)
		if seenURL[key] {
			return fmt.Errorf("repository %q is selected more than once", r.URL)
		}
		seenURL[key] = true
	}
	seenDir := map[string]string{}
	for _, t := range planClone(repos, intoSubdir) {
		if t.Dir == "" {
			continue
		}
		if t.Dir == "." || t.Dir == ".." || !repoDirNamePattern.MatchString(t.Dir) {
			return fmt.Errorf("repository %q: can't derive a usable directory name from its URL (got %q)", t.URL, t.Dir)
		}
		if other, ok := seenDir[t.Dir]; ok {
			return fmt.Errorf("repositories %q and %q would both clone into %s -- pick only one of them", other, t.URL, t.Path)
		}
		seenDir[t.Dir] = t.URL
	}
	if strings.TrimSpace(sshCredentialName) == "" {
		return errors.New("cloning a repository requires an SSH credential -- attach one (Secrets tab) whose key has access to every selected repository")
	}
	return nil
}

// cloneRepos returns spec's effective repo list, including instances
// stored before Repos existed (legacy single RepoURL/RepoRef).
func (s StoredSpec) cloneRepos() []RepoSpec {
	if len(s.Repos) > 0 {
		return s.Repos
	}
	if s.RepoURL != "" {
		return []RepoSpec{{URL: s.RepoURL, Ref: s.RepoRef}}
	}
	return nil
}

// ---- Saved repositories (Repositories page) ----

// SavedRepository is one entry of the fleet-wide Repositories list --
// stored in the agent-settings ConfigMap alongside the other platform
// settings. No secrets: keys stay in the credentials library.
type SavedRepository struct {
	ID         string `json:"id"`
	URL        string `json:"url"`
	Name       string `json:"name,omitempty"`
	DefaultRef string `json:"defaultRef,omitempty"`
	// DisplayName is computed on read (Name, else the repo name parsed
	// from URL) and never stored.
	DisplayName string `json:"displayName,omitempty"`
	// UpdatedBy is the actor who last created/modified this repo (issue #223).
	UpdatedBy string `json:"updatedBy,omitempty"`
	// UpdatedAt is when the repo was last created/modified (issue #223).
	UpdatedAt string `json:"updatedAt,omitempty"`
	Owner     string `json:"owner,omitempty"`
	Shared    bool   `json:"shared,omitempty"`
}

const savedRepositoriesKey = "repositories"

// ErrRepositoryNotFound is returned by Update/Delete for an unknown ID.
var ErrRepositoryNotFound = errors.New("repository not found")
var ErrRepositoryNotOwner = errors.New("repository can only be shared by its owner")

func decodeSavedRepositories(data map[string]string) ([]SavedRepository, error) {
	raw := data[savedRepositoriesKey]
	if raw == "" {
		return []SavedRepository{}, nil
	}
	var repos []SavedRepository
	if err := json.Unmarshal([]byte(raw), &repos); err != nil {
		return nil, fmt.Errorf("decoding saved repositories: %w", err)
	}
	return repos, nil
}

func withDisplayNames(repos []SavedRepository) []SavedRepository {
	out := make([]SavedRepository, len(repos))
	for i, r := range repos {
		r.DisplayName = r.Name
		if r.DisplayName == "" {
			r.DisplayName = RepoDirName(r.URL)
		}
		out[i] = r
	}
	return out
}

// ListRepositories returns every saved repository, in insertion order.
func (s *AgentSettingsStore) ListRepositories(ctx context.Context) ([]SavedRepository, error) {
	data, err := s.rawOverrides(ctx)
	if err != nil {
		return nil, err
	}
	repos, err := decodeSavedRepositories(data)
	if err != nil {
		return nil, err
	}
	return withDisplayNames(repos), nil
}

func (s *AgentSettingsStore) ListRepositoriesForOwner(ctx context.Context, owner string) ([]SavedRepository, error) {
	repos, err := s.ListRepositories(ctx)
	if err != nil {
		return nil, err
	}
	visible := make([]SavedRepository, 0, len(repos))
	for _, r := range repos {
		if r.Shared || r.Owner == owner {
			visible = append(visible, r)
		}
	}
	return visible, nil
}

func (s *AgentSettingsStore) MigrateRepositoryOwners(ctx context.Context) error {
	err := s.mutateRepositories(ctx, func(repos []SavedRepository) ([]SavedRepository, error) {
		for i := range repos {
			if repos[i].Owner == "" {
				repos[i].Owner = "none:"
				repos[i].Shared = false
			}
		}
		return repos, nil
	})
	if err != nil {
		log.Printf("store: migration: could not migrate repository owners: %v", err)
	}
	return nil
}

func cleanSavedRepository(r SavedRepository) (SavedRepository, error) {
	r.URL = strings.TrimSpace(r.URL)
	r.Name = strings.TrimSpace(r.Name)
	r.DefaultRef = strings.TrimSpace(r.DefaultRef)
	r.DisplayName = ""
	if err := ValidateSSHRepoURL(r.URL); err != nil {
		return r, err
	}
	if err := validateRepoRef(r.DefaultRef); err != nil {
		return r, err
	}
	return r, nil
}

// mutateRepositories runs fn against the current list inside one
// conflict-retried ConfigMap update, so concurrent edits can't clobber
// each other.
func (s *AgentSettingsStore) mutateRepositories(ctx context.Context, fn func([]SavedRepository) ([]SavedRepository, error)) error {
	var fnErr error
	err := s.updateConfigMapData(ctx, func(data map[string]string) {
		fnErr = nil
		repos, err := decodeSavedRepositories(data)
		if err != nil {
			fnErr = err
			return
		}
		updated, err := fn(repos)
		if err != nil {
			fnErr = err
			return
		}
		raw, err := json.Marshal(updated)
		if err != nil {
			fnErr = err
			return
		}
		data[savedRepositoriesKey] = string(raw)
	})
	if fnErr != nil {
		return fnErr
	}
	return err
}

func sameRepositoryScope(a, b SavedRepository) bool {
	if a.Shared || b.Shared {
		return a.Shared && b.Shared
	}
	return a.Owner == b.Owner
}

func checkDuplicateRepoURL(repos []SavedRepository, candidate SavedRepository, exceptID string) error {
	key := normalizeRepoURL(candidate.URL)
	for _, r := range repos {
		if r.ID != exceptID && sameRepositoryScope(r, candidate) && normalizeRepoURL(r.URL) == key {
			return fmt.Errorf("repository %q is already in the list", candidate.URL)
		}
	}
	return nil
}

// CreateRepository validates and appends one saved repository.
func (s *AgentSettingsStore) CreateRepository(ctx context.Context, r SavedRepository) (*SavedRepository, error) {
	r, err := cleanSavedRepository(r)
	if err != nil {
		return nil, err
	}
	idBytes := make([]byte, 6)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, err
	}
	r.ID = hex.EncodeToString(idBytes)
	r.Owner = ActorFrom(ctx)
	r.Shared = false
	// Stamp updatedBy/updatedAt (issue #223)
	if a := ActorFrom(ctx); a != "" {
		r.UpdatedBy = a
		r.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	err = s.mutateRepositories(ctx, func(repos []SavedRepository) ([]SavedRepository, error) {
		if err := checkDuplicateRepoURL(repos, r, ""); err != nil {
			return nil, err
		}
		return append(repos, r), nil
	})
	if err != nil {
		return nil, err
	}
	out := withDisplayNames([]SavedRepository{r})[0]
	return &out, nil
}

// UpdateRepository replaces the saved repository with the given ID.
func (s *AgentSettingsStore) UpdateRepository(ctx context.Context, id string, r SavedRepository) (*SavedRepository, error) {
	r, err := cleanSavedRepository(r)
	if err != nil {
		return nil, err
	}
	r.ID = id
	// Stamp updatedBy/updatedAt (issue #223)
	if a := ActorFrom(ctx); a != "" {
		r.UpdatedBy = a
		r.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	err = s.mutateRepositories(ctx, func(repos []SavedRepository) ([]SavedRepository, error) {
		for i := range repos {
			if repos[i].ID == id {
				r.Owner = repos[i].Owner
				r.Shared = repos[i].Shared
				if err := checkDuplicateRepoURL(repos, r, id); err != nil {
					return nil, err
				}
				repos[i] = r
				return repos, nil
			}
		}
		return nil, ErrRepositoryNotFound
	})
	if err != nil {
		return nil, err
	}
	out := withDisplayNames([]SavedRepository{r})[0]
	return &out, nil
}

func (s *AgentSettingsStore) ShareRepository(ctx context.Context, id string, shared bool) (*SavedRepository, error) {
	subject := ActorFrom(ctx)
	var updated SavedRepository
	err := s.mutateRepositories(ctx, func(repos []SavedRepository) ([]SavedRepository, error) {
		for i := range repos {
			if repos[i].ID != id {
				continue
			}
			// An admin may unshare any repository, even one whose owner
			// subject no longer logs in (issue #275); sharing stays with
			// the owner, or an admin for unowned ones.
			adminUnshare := !shared && actor.RoleFrom(ctx) == "admin"
			if !adminUnshare && repos[i].Owner != subject && !(repos[i].Owner == "none:" && actor.RoleFrom(ctx) == "admin") {
				return nil, ErrRepositoryNotOwner
			}
			candidate := repos[i]
			candidate.Shared = shared
			if err := checkDuplicateRepoURL(repos, candidate, id); err != nil {
				return nil, err
			}
			candidate.UpdatedBy = subject
			if subject != "" {
				candidate.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			}
			repos[i] = candidate
			updated = candidate
			return repos, nil
		}
		return nil, ErrRepositoryNotFound
	})
	if err != nil {
		return nil, err
	}
	out := withDisplayNames([]SavedRepository{updated})[0]
	return &out, nil
}

// ErrOwnerConflict means a rekey would give the new owner two objects
// with the same name (or repository URL) in one scope; nothing was moved.
var ErrOwnerConflict = errors.New("the new owner already has objects with the same names")

// RekeyRepositoryOwner moves every repository owned by from to to (issue
// #275), in one ConfigMap update. It returns the repositories that move
// (or would, with dryRun) and the URLs that clash with one to already
// has in the same scope; on any clash nothing is written.
func (s *AgentSettingsStore) RekeyRepositoryOwner(ctx context.Context, from, to string, dryRun bool) ([]SavedRepository, []string, error) {
	from, to = effectiveOwner(from), effectiveOwner(to)
	plan := func(repos []SavedRepository) ([]SavedRepository, []SavedRepository, []string) {
		var moved []SavedRepository
		var conflicts []string
		out := make([]SavedRepository, len(repos))
		copy(out, repos)
		for i := range out {
			if effectiveOwner(out[i].Owner) != from {
				continue
			}
			candidate := out[i]
			candidate.Owner = to
			if err := checkDuplicateRepoURL(out, candidate, candidate.ID); err != nil {
				conflicts = append(conflicts, candidate.URL)
				continue
			}
			out[i] = candidate
			moved = append(moved, candidate)
		}
		return out, moved, conflicts
	}
	if dryRun {
		repos, err := s.ListRepositories(ctx)
		if err != nil {
			return nil, nil, err
		}
		_, moved, conflicts := plan(repos)
		return withDisplayNames(moved), conflicts, nil
	}
	var moved []SavedRepository
	var conflicts []string
	err := s.mutateRepositories(ctx, func(repos []SavedRepository) ([]SavedRepository, error) {
		var out []SavedRepository
		out, moved, conflicts = plan(repos)
		if len(conflicts) > 0 {
			return nil, ErrOwnerConflict
		}
		return out, nil
	})
	if errors.Is(err, ErrOwnerConflict) {
		return withDisplayNames(moved), conflicts, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return withDisplayNames(moved), nil, nil
}

// DeleteRepository removes the saved repository with the given ID.
// Instances already created from it are unaffected -- they store their
// own copy of the URL.
func (s *AgentSettingsStore) DeleteRepository(ctx context.Context, id string) error {
	return s.mutateRepositories(ctx, func(repos []SavedRepository) ([]SavedRepository, error) {
		for i := range repos {
			if repos[i].ID == id {
				return append(repos[:i], repos[i+1:]...), nil
			}
		}
		return nil, ErrRepositoryNotFound
	})
}

// cloneRepoValues renders the chart's cloneRepo block. enabled must stay
// identical release-over-release (it switches `workspace` between a
// standalone PVC and a volumeClaimTemplate, immutable on an existing
// StatefulSet), which cloneRepos guarantees for legacy specs too.
func cloneRepoValues(spec StoredSpec) map[string]interface{} {
	targets := planClone(spec.cloneRepos(), spec.CloneIntoSubdir)
	list := make([]interface{}, 0, len(targets))
	for _, t := range targets {
		list = append(list, map[string]interface{}{"url": t.URL, "ref": t.Ref, "dir": t.Dir})
	}
	return map[string]interface{}{
		"enabled": len(targets) > 0,
		"repos":   list,
	}
}
