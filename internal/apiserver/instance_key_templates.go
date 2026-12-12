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
	if id.Via != "api-key" || id.APIKeyScope != "instance" || s.instanceKeyResolver == nil {
		return false, false
	}
	resolved, err := s.instanceKeyResolver.ResolveInstanceKey(r.Context(), id.Instance)
	if err != nil || !resolved.Exists || !resolved.Enabled || resolved.ChildrenSource != "templates" {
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

func errorsNewTemplateRestriction() error {
	return &httpError{status: http.StatusForbidden, msg: "this orchestrator can create children only from its listed templates"}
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
	if !s.templateClientOrFail(w) {
		return false
	}
	canonical, err := s.validateAgentHiveChildren(r.Context(), owner, raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return false
	}
	caps["agenthive-access"] = canonical
	return true
}
