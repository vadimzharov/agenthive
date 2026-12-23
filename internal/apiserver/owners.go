package apiserver

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/instances"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// OwnerSummary is one owner subject in GET /api/owners: what it owns, and
// what AgentHive knows about it (issue #275).
type OwnerSummary struct {
	Subject string `json:"subject"`
	Name    string `json:"name,omitempty"`
	Email   string `json:"email,omitempty"`
	// LastSeen is when this subject last signed in, if it was recorded
	// (recording started with this version).
	LastSeen *time.Time `json:"lastSeen,omitempty"`
	// CanSignIn is false when nobody can sign in as this subject under
	// the current auth.mode -- e.g. "local:alice" after a switch to
	// auth.mode=proxy, or a local user that was removed. Their objects
	// are stranded until moved with POST /api/owners/rekey. True means
	// "may": in proxy mode only the IdP knows whether a subject exists.
	CanSignIn bool `json:"canSignIn"`
	// Role is "admin" when this subject is an admin under the current
	// auth.mode (admins are never limited by the agent quota), and empty
	// otherwise, also with auth.mode=none, where quotas are off.
	Role         string `json:"role,omitempty"`
	Instances    int    `json:"instances"`
	AgentsUsed   int    `json:"agentsUsed"`
	AgentLimit   *int   `json:"agentLimit"`
	Credentials  int    `json:"credentials"`
	Repositories int    `json:"repositories"`
	SavedConfigs int    `json:"savedConfigs"`
	Webhooks     int    `json:"webhooks"`
}

// canSignIn reports whether a subject could belong to someone signing in
// under the current auth mode.
func (s *Server) canSignIn(subject string) bool {
	switch s.authMode {
	case AuthModeLocal:
		if !strings.HasPrefix(subject, "local:") {
			return false
		}
		if s.localAuth == nil {
			return true
		}
		_, known := s.localAuth.RoleForSubject(subject)
		return known
	case AuthModeOIDC:
		if strings.HasPrefix(subject, "local:") && s.localAuth != nil {
			_, known := s.localAuth.RoleForSubject(subject)
			return known
		}
		if s.oidcAuth == nil {
			return false
		}
		_, known := s.oidcAuth.RoleForSubject(subject)
		return known
	case AuthModeProxy:
		switch s.proxyAuth.(type) {
		case *JWTAuthenticator:
			return strings.HasPrefix(subject, "jwt:")
		case *SharedSecretAuthenticator:
			return strings.HasPrefix(subject, "header:")
		}
		return strings.HasPrefix(subject, "jwt:") || strings.HasPrefix(subject, "header:")
	default:
		return subject == "none:"
	}
}

func (s *Server) handleListOwners(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	byOwner := map[string]*OwnerSummary{}
	get := func(subject string) *OwnerSummary {
		subject = instances.EffectiveOwner(subject)
		o := byOwner[subject]
		if o == nil {
			o = &OwnerSummary{Subject: subject}
			byOwner[subject] = o
		}
		return o
	}

	specs, err := s.provisioner.Specs(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, sp := range specs {
		get(sp.Owner).Instances++
	}
	quotaUsage, err := s.provisioner.OwnerAgentUsageByOwner(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if s.creds != nil {
		creds, err := s.creds.List(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		for _, c := range creds {
			get(c.Owner).Credentials++
		}
	}
	if s.agentSettings != nil {
		repos, err := s.agentSettings.ListRepositories(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		for _, rp := range repos {
			get(rp.Owner).Repositories++
		}
	}
	cfgs, err := s.provisioner.ListSavedConfigs(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, c := range cfgs {
		get(c.Owner).SavedConfigs++
	}
	if s.templateClient != nil {
		var hooks v1alpha1.AgentWebhookList
		if err := s.templateClient.List(ctx, &hooks, client.InNamespace(s.definitionNS)); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		for _, hook := range hooks.Items {
			get(hook.Spec.Owner).Webhooks++
		}
	}
	known, err := s.knownUsers.List(ctx)
	if err != nil {
		log.Printf("owners: listing known users: %v", err)
	}
	for _, u := range known {
		o := get(u.Subject)
		o.Name, o.Email = u.Name, u.Email
		seen := u.LastSeen
		o.LastSeen = &seen
	}

	out := make([]OwnerSummary, 0, len(byOwner))
	for _, o := range byOwner {
		role, _ := resolveOwnerRole(s.authMode, o.Subject, "", "", false, s.ownerRoleResolver(), s.configuredAdminUsers)
		if s.authMode != AuthModeNone && role == "admin" {
			o.Role = "admin"
		}
		if s.authMode != AuthModeNone && role != "admin" {
			if s.agentSettings == nil {
				o.AgentLimit = nil
			} else {
				limit, err := s.agentSettings.EffectiveAgentQuota(ctx, o.Subject)
				if err != nil {
					writeError(w, http.StatusInternalServerError, err)
					return
				}
				o.AgentLimit = limit
			}
		}
		o.AgentsUsed = quotaUsage[o.Subject]
		o.CanSignIn = s.canSignIn(o.Subject)
		if !o.CanSignIn && o.Instances+o.Credentials+o.Repositories+o.SavedConfigs+o.Webhooks == 0 {
			continue // an old identity with nothing left to move
		}
		out = append(out, *o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Subject < out[j].Subject })
	writeJSON(w, http.StatusOK, out)
}

// RekeyResult is what POST /api/owners/rekey moved (or, with dryRun,
// would move): instance, credential and saved-config names, and
// repository URLs.
type RekeyResult struct {
	Instances    []string `json:"instances"`
	Credentials  []string `json:"credentials"`
	Repositories []string `json:"repositories"`
	SavedConfigs []string `json:"savedConfigs"`
	Webhooks     []string `json:"webhooks"`
}

func (r *RekeyResult) empty() bool {
	return len(r.Instances)+len(r.Credentials)+len(r.Repositories)+len(r.SavedConfigs)+len(r.Webhooks) == 0
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func (r *RekeyResult) normalize() {
	r.Instances, r.Credentials = nonNil(r.Instances), nonNil(r.Credentials)
	r.Repositories, r.SavedConfigs = nonNil(r.Repositories), nonNil(r.SavedConfigs)
	r.Webhooks = nonNil(r.Webhooks)
}

// handleRekeyOwner moves every instance, credential, repository and saved
// config owned by one subject to another (issue #275). Switching
// auth.mode changes every user's subject ("local:alice" becomes
// "jwt:<issuer>#<sub>"), which leaves their objects owned by a subject
// nobody can sign in as; this re-attaches them in one step.
//
// Name clashes (the new owner already has an instance, personal
// credential or saved config with the same name, or a repository with the
// same URL) are checked across all four kinds first: on any clash the
// response is 409 with the clashing names and nothing moves. Moving is
// idempotent, so after a mid-way failure re-running the same request
// moves the rest.
func (s *Server) handleRekeyOwner(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From   string `json:"from"`
		To     string `json:"to"`
		DryRun bool   `json:"dryRun"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req.From, req.To = strings.TrimSpace(req.From), strings.TrimSpace(req.To)
	if req.From == "" || req.To == "" {
		writeError(w, http.StatusBadRequest, errors.New("from and to are required"))
		return
	}
	if err := validateSubjectFormat(req.From); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("from: %w", err))
		return
	}
	if err := s.validateOwnerSubject(req.To); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("to: %w", err))
		return
	}
	if req.From == req.To {
		writeError(w, http.StatusBadRequest, errors.New("from and to are the same subject"))
		return
	}
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.name, h.owner, h.crossUser = "owner", req.From+" -> "+req.To, req.From, true
	}

	plan, conflicts, err := s.rekeyAll(r, req.From, req.To, true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !conflicts.empty() {
		conflicts.normalize()
		writeJSON(w, http.StatusConflict, map[string]interface{}{
			"error":     fmt.Sprintf("%s already owns objects with these names; rename or delete them, then retry -- nothing was moved", req.To),
			"conflicts": conflicts,
		})
		return
	}
	if req.DryRun {
		plan.normalize()
		writeJSON(w, http.StatusOK, map[string]interface{}{"from": req.From, "to": req.To, "dryRun": true, "moved": plan})
		return
	}
	moved, conflicts, err := s.rekeyAll(r, req.From, req.To, false)
	moved.normalize()
	if err != nil || !conflicts.empty() {
		status, msg := http.StatusInternalServerError, ""
		if err != nil {
			msg = err.Error()
		} else {
			// Something with a clashing name appeared between the check
			// and the move.
			status, msg = http.StatusConflict, fmt.Sprintf("%s gained objects with clashing names while moving", req.To)
		}
		log.Printf("owners: rekey %s -> %s stopped part-way (%s); moved so far: %d instances, %d credentials, %d repositories, %d saved configs",
			req.From, req.To, msg, len(moved.Instances), len(moved.Credentials), len(moved.Repositories), len(moved.SavedConfigs))
		conflicts.normalize()
		writeJSON(w, status, map[string]interface{}{
			"error":     msg + " -- re-run the same request to move the rest",
			"moved":     moved,
			"conflicts": conflicts,
		})
		return
	}
	log.Printf("owners: rekey %s -> %s: moved %d instances, %d credentials, %d repositories, %d saved configs",
		req.From, req.To, len(moved.Instances), len(moved.Credentials), len(moved.Repositories), len(moved.SavedConfigs))
	writeJSON(w, http.StatusOK, map[string]interface{}{"from": req.From, "to": req.To, "dryRun": false, "moved": moved})
}

// rekeyAll runs (or, with dryRun, plans) the move for every kind.
// Credentials, repositories and saved configs go first: they're quick and
// don't touch running agents. Each kind refuses to move anything if it
// finds a clash; the caller checks with dryRun first, so a clash here
// means a race.
func (s *Server) rekeyAll(r *http.Request, from, to string, dryRun bool) (RekeyResult, RekeyResult, error) {
	ctx := r.Context()
	var moved, conflicts RekeyResult
	if s.creds != nil {
		creds, clash, err := s.creds.RekeyOwner(ctx, from, to, dryRun)
		for _, c := range creds {
			moved.Credentials = append(moved.Credentials, c.Name)
		}
		conflicts.Credentials = clash
		if err != nil || len(clash) > 0 && !dryRun {
			return moved, conflicts, err
		}
	}
	if s.agentSettings != nil {
		repos, clash, err := s.agentSettings.RekeyRepositoryOwner(ctx, from, to, dryRun)
		for _, rp := range repos {
			moved.Repositories = append(moved.Repositories, rp.URL)
		}
		conflicts.Repositories = clash
		if err != nil || len(clash) > 0 && !dryRun {
			return moved, conflicts, err
		}
	}
	cfgs, clash, err := s.provisioner.RekeySavedConfigOwner(ctx, from, to, dryRun)
	for _, c := range cfgs {
		moved.SavedConfigs = append(moved.SavedConfigs, c.Name)
	}
	conflicts.SavedConfigs = clash
	if err != nil || len(clash) > 0 && !dryRun {
		return moved, conflicts, err
	}
	if s.templateClient != nil {
		var hooks v1alpha1.AgentWebhookList
		if err := s.templateClient.List(ctx, &hooks, client.InNamespace(s.definitionNS)); err != nil {
			return moved, conflicts, err
		}
		fromNames, toNames := map[string]bool{}, map[string]bool{}
		for i := range hooks.Items {
			hook := &hooks.Items[i]
			owner := instances.EffectiveOwner(hook.Spec.Owner)
			if owner == instances.EffectiveOwner(from) {
				fromNames[strings.ToLower(hook.Spec.Name)] = true
				moved.Webhooks = append(moved.Webhooks, hook.Spec.Name)
			}
			if owner == instances.EffectiveOwner(to) {
				toNames[strings.ToLower(hook.Spec.Name)] = true
			}
		}
		for name := range fromNames {
			if toNames[name] {
				conflicts.Webhooks = append(conflicts.Webhooks, name)
			}
		}
		if len(conflicts.Webhooks) > 0 && !dryRun {
			return moved, conflicts, nil
		}
		if len(moved.Webhooks) > 0 && !dryRun {
			for i := range hooks.Items {
				hook := &hooks.Items[i]
				if instances.EffectiveOwner(hook.Spec.Owner) == instances.EffectiveOwner(from) {
					hook.Spec.Owner = to
					if err := s.templateClient.Update(ctx, hook); err != nil {
						return moved, conflicts, err
					}
				}
			}
		}
	}
	names, clash, err := s.provisioner.RekeyOwner(ctx, from, to, dryRun)
	moved.Instances = names
	conflicts.Instances = clash
	return moved, conflicts, err
}
