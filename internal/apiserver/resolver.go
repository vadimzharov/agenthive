package apiserver

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// instanceIDPattern matches a valid instance ID (12-char base32).
var instanceIDPattern = regexp.MustCompile(`^[bcdfghjklmnpqrstvwxz2456789]{12}$`)

// deprecationUnixSeconds is the RFC 9745 structured date for the
// {name} alias deprecation. Set to the date this PR was opened.
const deprecationUnixSeconds = "1795132800" // 2026-11-20 in Unix seconds

// instanceFor resolves the target instance for an {id} route. It:
//  1. Tries the path parameter as an ID first.
//  2. If not a valid ID or the caller doesn't own it, tries resolving
//     as a name among the caller's own instances (alias).
//  3. Applies the owner rule (owner or admin; foreign and unknown both
//     404 with an identical body).
//  4. Stamps audit target and crossUser.
//  5. Writes the 404 itself and returns false.
//
// On success, returns the StoredSpec and whether the request was an alias
// (for Deprecation header). The handler should NOT run its body if false.
func (s *Server) instanceFor(w http.ResponseWriter, r *http.Request) (*instances.StoredSpec, bool, bool) {
	param := r.PathValue("id")
	if param == "" {
		// Fallback for routes that haven't been updated yet.
		param = r.PathValue("name")
	}

	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	// Instance keys always act with user-level visibility, including keys
	// whose owner is an admin. Their role must not bypass owner/lineage checks.
	isAdmin := role == "admin" && !(id.Via == "api-key" && id.APIKeyScope == "instance")

	var spec *instances.StoredSpec
	isAlias := false

	// Try as ID first.
	if instanceIDPattern.MatchString(param) {
		s, err := s.provisioner.GetStoredSpecByID(r.Context(), param)
		if err == nil {
			spec = s
		}
	}

	// If not found as ID, or caller doesn't own it, try as name alias.
	if spec == nil || (!isAdmin && instances.EffectiveOwner(spec.Owner) != instances.EffectiveOwner(id.Subject)) {
		aliasSpec, err := s.provisioner.GetByOwnerAndName(r.Context(), id.Subject, param)
		if err == nil {
			spec = aliasSpec
			isAlias = true
		}
	}

	if spec == nil {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return nil, false, false
	}

	// Owner check: admin or owner.
	crossUser := isAdmin && instances.EffectiveOwner(spec.Owner) != instances.EffectiveOwner(id.Subject)
	if !isAdmin && instances.EffectiveOwner(spec.Owner) != instances.EffectiveOwner(id.Subject) {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return nil, false, false
	}
	if id.Via == "api-key" && id.APIKeyScope == "instance" {
		resolved, err := s.instanceKeyResolver.ResolveInstanceKey(r.Context(), spec.ID)
		selfRead := (r.Pattern == "GET /api/instances/{id}" || r.Pattern == "GET /api/instances/{id}/metrics" || r.Pattern == "GET /api/instances/{id}/network") && spec.ID == id.Instance
		if err != nil || (!selfRead && (spec.ID == id.Instance || resolved.ParentID != id.Instance)) {
			writeError(w, http.StatusNotFound, instances.ErrNotFound)
			return nil, false, false
		}
	}

	// Write Deprecation header for alias hits.
	if isAlias {
		w.Header().Set("Deprecation", "@"+deprecationUnixSeconds)
		w.Header().Set("Link", "</api/instances/"+spec.ID+">; rel=\"successor-version\"")
	}

	// Stamp audit target in the mutable holder so auditRecord can read it.
	if h := instanceTargetFromContext(r.Context()); h != nil {
		h.id = spec.ID
		h.name = spec.Name
		h.owner = spec.Owner
		h.parentID = spec.ParentID
		h.crossUser = crossUser
	}

	return spec, isAlias, crossUser
}

// instanceTargetKey is the context key for the resolved instance target.
type instanceTargetKey struct{}

// instanceTargetHolder is a mutable holder that instanceFor fills and
// auditRecord reads. Using a pointer so the handler can mutate the
// struct that the middleware's audit closure will later read.
type instanceTargetHolder struct {
	id        string
	name      string
	owner     string
	parentID  string
	crossUser bool
}

func withInstanceTargetHolder(ctx context.Context) context.Context {
	return context.WithValue(ctx, instanceTargetKey{}, &instanceTargetHolder{})
}

func instanceTargetFromContext(ctx context.Context) *instanceTargetHolder {
	if h, ok := ctx.Value(instanceTargetKey{}).(*instanceTargetHolder); ok {
		return h
	}
	return nil
}

// filterByOwner filters a list of specs to only those owned by the given
// subject. Admins get all specs.
func (s *Server) filterByOwner(specs []instances.StoredSpec, id Identity, role string) []instances.StoredSpec {
	if role == "admin" {
		return specs
	}
	var filtered []instances.StoredSpec
	for _, s := range specs {
		if instances.EffectiveOwner(s.Owner) == instances.EffectiveOwner(id.Subject) {
			filtered = append(filtered, s)
		}
	}
	if filtered == nil {
		filtered = []instances.StoredSpec{}
	}
	return filtered
}

// filterInstances filters a list of Instance pointers by owner.
func (s *Server) filterInstances(insts []*instances.Instance, id Identity, role string) []*instances.Instance {
	if role == "admin" {
		return insts
	}
	var filtered []*instances.Instance
	for _, inst := range insts {
		if instances.EffectiveOwner(inst.Spec.Owner) == instances.EffectiveOwner(id.Subject) {
			filtered = append(filtered, inst)
		}
	}
	if filtered == nil {
		filtered = []*instances.Instance{}
	}
	return filtered
}

// ownerDisplayName returns a human-readable owner label for display.
func ownerDisplayName(owner string) string {
	e := instances.EffectiveOwner(owner)
	if e == "none:" {
		return "Unowned"
	}
	// Strip the prefix (local:, proxy:, etc.) for display.
	if idx := strings.Index(e, ":"); idx > 0 {
		return e[idx+1:]
	}
	return e
}

type resourceTargetKey struct{}

type resourceTargetHolder struct {
	kind      string
	id        string
	name      string
	owner     string
	crossUser bool
	reason    string
}

func withResourceTargetHolder(ctx context.Context) context.Context {
	return context.WithValue(ctx, resourceTargetKey{}, &resourceTargetHolder{})
}

func resourceTargetFromContext(ctx context.Context) *resourceTargetHolder {
	if h, ok := ctx.Value(resourceTargetKey{}).(*resourceTargetHolder); ok {
		return h
	}
	return nil
}

// tokenizedInstanceFor is instanceFor for the #242 tokenized subtree:
// the instance must exist, the path token must be bound to it, and the
// token's identity (role per request in local mode, the "r" claim in proxy
// mode) must own it or be admin. It runs before any upstream is resolved,
// so a foreign or unknown ID gets the same 404 without touching the pod.
func (s *Server) credentialFor(w http.ResponseWriter, r *http.Request, write bool) (*credentials.Credential, bool) {
	param := r.PathValue("id")
	id := identityFromContext(r.Context())
	role := roleFromContext(r.Context())
	isAdmin := role == "admin"
	creds, err := s.creds.List(r.Context(), instances.EffectiveOwner(id.Subject))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return nil, false
	}
	ownCreds, err := s.creds.List(actor.WithRole(r.Context(), "user"), instances.EffectiveOwner(id.Subject))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return nil, false
	}

	var cred *credentials.Credential
	isAlias := false
	for i := range creds {
		if creds[i].ID == param {
			cred = &creds[i]
			break
		}
	}
	if cred == nil {
		for i := range ownCreds {
			if ownCreds[i].Name != param {
				continue
			}
			if cred != nil {
				writeError(w, http.StatusConflict, errors.New("credential name is ambiguous; use its ID"))
				return nil, false
			}
			cred = &ownCreds[i]
			isAlias = true
		}
	}
	if cred == nil || (!isAdmin && instances.EffectiveOwner(cred.Owner) != instances.EffectiveOwner(id.Subject) && !cred.Shared) {
		writeError(w, http.StatusNotFound, credentials.ErrNotFound)
		return nil, false
	}
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.name, h.owner = "credential", cred.ID, cred.Name, cred.Owner
		h.crossUser = isAdmin && instances.EffectiveOwner(cred.Owner) != instances.EffectiveOwner(id.Subject)
	}
	if write && !isAdmin && (cred.Shared || instances.EffectiveOwner(cred.Owner) != instances.EffectiveOwner(id.Subject)) {
		writeError(w, http.StatusForbidden, errors.New("shared credentials can only be changed by an admin"))
		return nil, false
	}
	if isAlias {
		w.Header().Set("Deprecation", "@"+deprecationUnixSeconds)
		w.Header().Set("Link", "</api/credentials/"+cred.ID+">; rel=\"successor-version\"")
	}
	return cred, true
}

func (s *Server) repositoryFor(w http.ResponseWriter, r *http.Request, write bool) (*instances.SavedRepository, bool) {
	id := identityFromContext(r.Context())
	isAdmin := roleFromContext(r.Context()) == "admin"
	var repos []instances.SavedRepository
	var err error
	if isAdmin {
		repos, err = s.agentSettings.ListRepositories(r.Context())
	} else {
		repos, err = s.agentSettings.ListRepositoriesForOwner(r.Context(), instances.EffectiveOwner(id.Subject))
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return nil, false
	}
	var repo *instances.SavedRepository
	for i := range repos {
		if repos[i].ID == r.PathValue("id") {
			repo = &repos[i]
			break
		}
	}
	if repo == nil || (!isAdmin && !repo.Shared && instances.EffectiveOwner(repo.Owner) != instances.EffectiveOwner(id.Subject)) {
		writeError(w, http.StatusNotFound, instances.ErrRepositoryNotFound)
		return nil, false
	}
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.name, h.owner = "repository", repo.ID, repo.DisplayName, repo.Owner
		h.crossUser = isAdmin && instances.EffectiveOwner(repo.Owner) != instances.EffectiveOwner(id.Subject)
	}
	if write && !isAdmin && (repo.Shared || instances.EffectiveOwner(repo.Owner) != instances.EffectiveOwner(id.Subject)) {
		writeError(w, http.StatusForbidden, errors.New("shared repositories can only be changed by an admin"))
		return nil, false
	}
	return repo, true
}

func (s *Server) savedConfigFor(w http.ResponseWriter, r *http.Request, write bool) (*instances.SavedConfig, bool) {
	param := r.PathValue("id")
	id := identityFromContext(r.Context())
	isAdmin := roleFromContext(r.Context()) == "admin"

	list, err := s.provisioner.ListSavedConfigs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return nil, false
	}

	var ownConfigs []instances.SavedConfig
	for _, cfg := range list {
		if instances.EffectiveOwner(cfg.Owner) == instances.EffectiveOwner(id.Subject) {
			ownConfigs = append(ownConfigs, cfg)
		}
	}

	var cfg *instances.SavedConfig
	isAlias := false

	// Try as ID first.
	for i := range list {
		if list[i].ID == param {
			cfg = &list[i]
			break
		}
	}

	// If not found as ID, try as name alias among caller's own configs.
	if cfg == nil {
		for i := range ownConfigs {
			if ownConfigs[i].Name == param {
				cfg = &ownConfigs[i]
				isAlias = true
				break
			}
		}
	}

	if cfg == nil || (!isAdmin && instances.EffectiveOwner(cfg.Owner) != instances.EffectiveOwner(id.Subject)) {
		writeError(w, http.StatusNotFound, instances.ErrSavedConfigNotFound)
		return nil, false
	}

	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.name, h.owner = "savedconfig", cfg.ID, cfg.Name, cfg.Owner
		h.crossUser = isAdmin && instances.EffectiveOwner(cfg.Owner) != instances.EffectiveOwner(id.Subject)
	}

	if isAlias {
		w.Header().Set("Deprecation", "@"+deprecationUnixSeconds)
		w.Header().Set("Link", "</api/saved-configs/"+cfg.ID+">; rel=\"successor-version\"")
	}

	return cfg, true
}

func (s *Server) tokenizedInstanceFor(w http.ResponseWriter, r *http.Request, idParam string, claims ProxyTokenClaims) (*instances.StoredSpec, bool) {
	spec, err := s.provisioner.GetStoredSpecByID(r.Context(), idParam)
	if err != nil {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return nil, false
	}
	if !TokenBoundToInstance(claims, spec.ID) {
		http.Error(w, ProxyTokenWrongInstanceBody, http.StatusForbidden)
		return nil, false
	}
	id := identityFromContext(r.Context())
	isAdmin := roleFromContext(r.Context()) == "admin"
	mine := instances.EffectiveOwner(spec.Owner) == instances.EffectiveOwner(id.Subject)
	if !isAdmin && !mine {
		writeError(w, http.StatusNotFound, instances.ErrNotFound)
		return nil, false
	}
	if h := instanceTargetFromContext(r.Context()); h != nil {
		h.id, h.name, h.owner, h.crossUser = spec.ID, spec.Name, spec.Owner, isAdmin && !mine
		h.parentID = spec.ParentID
	}
	return spec, true
}

type apiKeyTargetKey struct{}

type apiKeyTargetHolder struct {
	id string
}

func withAPIKeyTargetHolder(ctx context.Context) context.Context {
	return context.WithValue(ctx, apiKeyTargetKey{}, &apiKeyTargetHolder{})
}

func apiKeyTargetFromContext(ctx context.Context) *apiKeyTargetHolder {
	if h, ok := ctx.Value(apiKeyTargetKey{}).(*apiKeyTargetHolder); ok {
		return h
	}
	return nil
}
