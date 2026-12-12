package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/vadimzharov/agenthive/internal/instances"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func (s *Server) instanceTemplateAllowed(r *http.Request, templateID string) (bool, bool) {
	id := identityFromContext(r.Context())
	if id.Via != "api-key" || id.APIKeyScope != "instance" {
		return false, false
	}
	resolved, valid, cached := instanceKeyResolutionFromContext(r.Context())
	if !cached {
		if s.instanceKeyResolver == nil {
			return false, false
		}
		var err error
		resolved, err = s.instanceKeyResolver.ResolveInstanceKey(r.Context(), id.Instance)
		valid = err == nil
	}
	if !valid || !resolved.Exists || !resolved.Enabled || resolved.ChildrenSource != "templates" {
		return false, false
	}
	return containsString(resolved.ChildTemplates, templateID), true
}

func (s *Server) checkInstanceKeyTemplateCreate(w http.ResponseWriter, r *http.Request, req instances.CreateRequest) bool {
	allowed, restricted := s.instanceTemplateAllowed(r, req.TemplateID)
	if !restricted {
		return true
	}
	if !allowed {
		writeError(w, http.StatusForbidden, errorsNewTemplateRestriction())
		return false
	}
	return true
}

func (s *Server) checkInstanceKeyTaskRepos(w http.ResponseWriter, r *http.Request, req instances.TaskRequest) bool {
	if len(req.Repos) == 0 {
		return true
	}
	_, restricted := s.instanceTemplateAllowed(r, "")
	if !restricted {
		return true
	}
	writeError(w, http.StatusForbidden, errors.New("this orchestrator's children use the repositories their template sets"))
	return false
}

func errorsNewTemplateRestriction() error {
	return &httpError{status: http.StatusForbidden, msg: "this orchestrator can create children only from its listed templates"}
}

func (s *Server) templateOrchestratorUsage(r *http.Request, templateID string) (visible []string, hidden int, outErr error) {
	if s.provisioner == nil {
		return nil, 0, nil
	}
	specs, err := s.provisioner.ListStoredSpecs(r.Context())
	if err != nil {
		return nil, 0, err
	}
	id := identityFromContext(r.Context())
	admin := roleFromContext(r.Context()) == "admin"
	visible = []string{}
	for _, spec := range specs {
		var cfg struct {
			Children struct {
				Source    string   `json:"source"`
				Templates []string `json:"templates"`
			} `json:"children"`
		}
		raw := spec.Capabilities["agenthive-access"]
		if len(raw) == 0 || json.Unmarshal(raw, &cfg) != nil || cfg.Children.Source != "templates" || !containsString(cfg.Children.Templates, templateID) {
			continue
		}
		if admin || instances.EffectiveOwner(spec.Owner) == instances.EffectiveOwner(id.Subject) {
			visible = append(visible, spec.Name)
		} else {
			hidden++
		}
	}
	sort.Strings(visible)
	return visible, hidden, nil
}

func (s *Server) templateOrchestratorUsageMap(r *http.Request) (map[string][]string, error) {
	usage := map[string][]string{}
	if s.provisioner == nil {
		return usage, nil
	}
	specs, err := s.provisioner.ListStoredSpecs(r.Context())
	if err != nil {
		return nil, err
	}
	id := identityFromContext(r.Context())
	admin := roleFromContext(r.Context()) == "admin"
	for _, spec := range specs {
		var cfg struct {
			Children struct {
				Source    string   `json:"source"`
				Templates []string `json:"templates"`
			} `json:"children"`
		}
		if json.Unmarshal(spec.Capabilities["agenthive-access"], &cfg) != nil || cfg.Children.Source != "templates" {
			continue
		}
		if !admin && instances.EffectiveOwner(spec.Owner) != instances.EffectiveOwner(id.Subject) {
			continue
		}
		for _, templateID := range cfg.Children.Templates {
			usage[templateID] = append(usage[templateID], spec.Name)
		}
	}
	for templateID := range usage {
		sort.Strings(usage[templateID])
	}
	return usage, nil
}

func (s *Server) templateOrchestrators(r *http.Request, templateID string) []string {
	visible, _, err := s.templateOrchestratorUsage(r, templateID)
	if err != nil || visible == nil {
		return []string{}
	}
	return visible
}

func (s *Server) validateAgentHiveChildren(ctx context.Context, owner string, raw json.RawMessage) (json.RawMessage, error) {
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg == nil {
		return nil, errors.New("agenthive-access settings must be an object")
	}
	var children struct {
		Source    string   `json:"source"`
		Templates []string `json:"templates"`
	}
	if v := cfg["children"]; len(v) > 0 {
		if err := json.Unmarshal(v, &children); err != nil {
			return nil, errors.New("children must contain source and templates")
		}
	}
	if children.Source == "" {
		children.Source = "any"
	}
	if children.Source != "any" && children.Source != "templates" {
		return nil, errors.New("children.source must be any or templates")
	}
	if children.Source == "templates" && len(children.Templates) == 0 {
		return nil, errors.New("children.templates must include at least one template when source is templates")
	}
	if children.Source == "any" {
		children.Templates = []string{}
	}
	seen := map[string]bool{}
	for _, id := range children.Templates {
		if id == "" || seen[id] {
			return nil, fmt.Errorf("template %q is invalid or duplicated", id)
		}
		seen[id] = true
		if children.Source != "templates" {
			continue
		}
		if s.templateClient == nil || s.definitionNS == "" {
			return nil, errors.New("template storage is unavailable")
		}
		tpl, err := s.getTemplate(ctx, "tpl-"+id)
		if apierrors.IsNotFound(err) || err == nil && !(tpl.Spec.Shared || instances.EffectiveOwner(tpl.Spec.Owner) == instances.EffectiveOwner(owner)) {
			return nil, fmt.Errorf("template %q does not exist or is not available to the owner", id)
		}
		if err != nil {
			return nil, err
		}
	}
	if children.Source == "templates" {
		sort.Strings(children.Templates)
	}
	cfg["children"], _ = json.Marshal(children)
	b, err := json.Marshal(cfg)
	return b, err
}

func (s *Server) validateAndNormalizeChildren(w http.ResponseWriter, r *http.Request, caps map[string]json.RawMessage, owner string) bool {
	raw, ok := caps["agenthive-access"]
	if !ok {
		return true
	}
	canonical, err := s.validateAgentHiveChildren(r.Context(), owner, raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return false
	}
	caps["agenthive-access"] = canonical
	return true
}
