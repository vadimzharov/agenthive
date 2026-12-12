package apiserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/instances"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type templateResponse struct {
	ID          string                            `json:"id"`
	Name        string                            `json:"name"`
	Owner       string                            `json:"owner"`
	Shared      bool                              `json:"shared"`
	Description string                            `json:"description"`
	Instance    json.RawMessage                   `json:"instance"`
	Parameters  []v1alpha1.AgentTemplateParameter `json:"parameters"`
	UpdatedBy   string                            `json:"updatedBy"`
	UpdatedAt   *metav1.Time                      `json:"updatedAt"`
}

type templateRequest struct {
	Name        string                            `json:"name"`
	Shared      bool                              `json:"shared,omitempty"`
	Description string                            `json:"description,omitempty"`
	Instance    json.RawMessage                   `json:"instance"`
	Parameters  []v1alpha1.AgentTemplateParameter `json:"parameters,omitempty"`
}

func (s *Server) decodeTemplateRequest(w http.ResponseWriter, r *http.Request) (templateRequest, bool) {
	var req templateRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return req, false
	}
	if req.Name == "" || len(req.Instance) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("name and instance are required"))
		return req, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(req.Instance, &fields); err != nil || fields == nil {
		writeError(w, http.StatusBadRequest, errors.New("instance must be a JSON object"))
		return req, false
	}
	if _, ok := fields["name"]; ok {
		writeError(w, http.StatusBadRequest, errors.New("instance.name is not allowed in a template"))
		return req, false
	}
	var create instances.CreateRequest
	d = json.NewDecoder(bytes.NewReader(req.Instance))
	d.DisallowUnknownFields()
	if err := d.Decode(&create); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid instance: %w", err))
		return req, false
	}
	seen := map[string]bool{}
	for _, p := range req.Parameters {
		if p.Field != "taskInstructions" && p.Field != "repos" && p.Field != "tags" {
			writeError(w, http.StatusBadRequest, fmt.Errorf("unknown parameter field %q", p.Field))
			return req, false
		}
		if seen[p.Field] {
			writeError(w, http.StatusBadRequest, fmt.Errorf("duplicate parameter field %q", p.Field))
			return req, false
		}
		seen[p.Field] = true
		if p.Field != "repos" && len(p.Allowed) > 0 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("allowed is only valid for repos parameter"))
			return req, false
		}
	}
	if create.Mode == "task" && strings.TrimSpace(create.TaskInstructions) == "" && !requiredTemplateParam(req.Parameters, "taskInstructions") {
		writeError(w, http.StatusBadRequest, errors.New("task-mode templates require taskInstructions or a required taskInstructions parameter"))
		return req, false
	}
	return req, true
}

func requiredTemplateParam(ps []v1alpha1.AgentTemplateParameter, field string) bool {
	for _, p := range ps {
		if p.Field == field && p.Required {
			return true
		}
	}
	return false
}

func (s *Server) templateClientOrFail(w http.ResponseWriter) bool {
	if s.templateClient == nil || s.definitionNS == "" {
		writeError(w, http.StatusInternalServerError, errors.New("template storage is not configured"))
		return false
	}
	return true
}
func templateID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
func templateOut(t v1alpha1.AgentTemplate) templateResponse {
	return templateResponse{ID: strings.TrimPrefix(t.Name, "tpl-"), Name: t.Spec.Name, Owner: t.Spec.Owner, Shared: t.Spec.Shared, Description: t.Spec.Description, Instance: append(json.RawMessage(nil), t.Spec.Instance.Raw...), Parameters: t.Spec.Parameters, UpdatedBy: t.Spec.UpdatedBy, UpdatedAt: t.Spec.UpdatedAt}
}
func (s *Server) templateVisible(r *http.Request, t v1alpha1.AgentTemplate) bool {
	id := identityFromContext(r.Context())
	return roleFromContext(r.Context()) == "admin" || t.Spec.Shared || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(id.Subject)
}
func (s *Server) getTemplate(ctx context.Context, name string) (*v1alpha1.AgentTemplate, error) {
	t := &v1alpha1.AgentTemplate{}
	err := s.templateClient.Get(ctx, types.NamespacedName{Namespace: s.definitionNS, Name: name}, t)
	return t, err
}
func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	list := &v1alpha1.AgentTemplateList{}
	if err := s.templateClient.List(r.Context(), list, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, 500, err)
		return
	}
	id := identityFromContext(r.Context())
	admin := roleFromContext(r.Context()) == "admin"
	owner := r.URL.Query().Get("owner")
	if owner != "" && !admin {
		writeError(w, 403, errors.New("owner filter requires admin"))
		return
	}
	out := make([]templateResponse, 0)
	for _, t := range list.Items {
		if admin {
			if owner == "" || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(owner) {
				out = append(out, templateOut(t))
			}
		} else if t.Spec.Shared || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(id.Subject) {
			out = append(out, templateOut(t))
		}
	}
	writeJSON(w, 200, out)
}
func (s *Server) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	t, err := s.getTemplate(r.Context(), "tpl-"+r.PathValue("id"))
	if apierrors.IsNotFound(err) || err == nil && !s.templateVisible(r, *t) {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, templateOut(*t))
}
func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	req, ok := s.decodeTemplateRequest(w, r)
	if !ok {
		return
	}
	admin := roleFromContext(r.Context()) == "admin"
	if req.Shared && !admin {
		writeError(w, 403, errors.New("sharing templates requires admin"))
		return
	}
	id, err := templateID()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	owner := instances.EffectiveOwner(identityFromContext(r.Context()).Subject)
	now := metav1.NewTime(time.Now().UTC())
	t := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-" + id, Namespace: s.definitionNS}, Spec: v1alpha1.AgentTemplateSpec{Name: req.Name, Owner: owner, Shared: req.Shared, Description: req.Description, Instance: runtimeJSON(req.Instance), Parameters: req.Parameters, UpdatedBy: actor.From(r.Context()), UpdatedAt: &now}}
	if err := s.templateClient.Create(r.Context(), t); err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 201, templateOut(*t))
}
func runtimeJSON(b []byte) (j apiextensionsv1.JSON) { j.Raw = append([]byte(nil), b...); return }
func (s *Server) handleUpdateTemplate(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	t, err := s.getTemplate(r.Context(), "tpl-"+r.PathValue("id"))
	if apierrors.IsNotFound(err) {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	if err != nil {
		writeError(w, 500, err)
		return
	}
	admin := roleFromContext(r.Context()) == "admin"
	if (!t.Spec.Shared && instances.EffectiveOwner(t.Spec.Owner) != instances.EffectiveOwner(identityFromContext(r.Context()).Subject)) || t.Spec.Shared && !admin {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	req, ok := s.decodeTemplateRequest(w, r)
	if !ok {
		return
	}
	if req.Shared != t.Spec.Shared && !admin {
		writeError(w, 403, errors.New("changing shared requires admin"))
		return
	}
	t.Spec.Name = req.Name
	t.Spec.Shared = req.Shared
	t.Spec.Description = req.Description
	t.Spec.Instance = runtimeJSON(req.Instance)
	t.Spec.Parameters = req.Parameters
	now := metav1.NewTime(time.Now().UTC())
	t.Spec.UpdatedAt = &now
	t.Spec.UpdatedBy = actor.From(r.Context())
	if err := s.templateClient.Update(r.Context(), t); err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, templateOut(*t))
}
func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	t, err := s.getTemplate(r.Context(), "tpl-"+r.PathValue("id"))
	if apierrors.IsNotFound(err) {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	if err != nil {
		writeError(w, 500, err)
		return
	}
	admin := roleFromContext(r.Context()) == "admin"
	if (!t.Spec.Shared && instances.EffectiveOwner(t.Spec.Owner) != instances.EffectiveOwner(identityFromContext(r.Context()).Subject)) || t.Spec.Shared && !admin {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	if err := s.templateClient.Delete(r.Context(), t); err != nil {
		writeError(w, 500, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
