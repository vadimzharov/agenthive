package apiserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/builtintemplates"
	"github.com/vadimzharov/agenthive/internal/instances"
	webhookeval "github.com/vadimzharov/agenthive/internal/webhooks"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type webhookRequest struct {
	v1alpha1.AgentWebhookSpec
	Secret         string `json:"secret,omitempty"`
	GenerateSecret bool   `json:"generateSecret,omitempty"`
}
type webhookSummary struct {
	ID           string                                   `json:"id"`
	Name         string                                   `json:"name"`
	Description  string                                   `json:"description,omitempty"`
	Owner        string                                   `json:"owner"`
	Enabled      bool                                     `json:"enabled"`
	Auth         v1alpha1.AgentWebhookAuth                `json:"auth"`
	Filters      []v1alpha1.AgentWebhookFilter            `json:"filters,omitempty"`
	Variables    map[string]v1alpha1.AgentWebhookVariable `json:"variables,omitempty"`
	Prompt       string                                   `json:"prompt"`
	Repositories []v1alpha1.AgentWebhookRepository        `json:"repositories,omitempty"`
	Target       v1alpha1.AgentWebhookTarget              `json:"target"`
	Duplicates   *v1alpha1.AgentWebhookDuplicates         `json:"duplicates,omitempty"`
	MaxPerHour   int32                                    `json:"maxPerHour"`
	Path         string                                   `json:"path"`
	Warnings     []string                                 `json:"warnings"`
	HasSecret    bool                                     `json:"hasSecret"`
	Status       v1alpha1.AgentWebhookStatus              `json:"status"`
}

var webhookNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func (s *Server) webhooksClientOK(w http.ResponseWriter) bool {
	if s.templateClient == nil || s.definitionNS == "" {
		writeError(w, 500, errors.New("webhook storage is unavailable"))
		return false
	}
	return true
}
func (s *Server) handleListWebhooks(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	var list v1alpha1.AgentWebhookList
	if err := s.templateClient.List(r.Context(), &list, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, 500, err)
		return
	}
	out := make([]webhookSummary, 0)
	owner := instances.EffectiveOwner(identityFromContext(r.Context()).Subject)
	admin := roleFromContext(r.Context()) == "admin"
	for _, obj := range list.Items {
		if !admin && instances.EffectiveOwner(obj.Spec.Owner) != owner {
			continue
		}
		out = append(out, s.webhookOut(obj, false))
	}
	writeJSON(w, 200, out)
}
func (s *Server) handleGetWebhook(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	obj, ok := s.webhookForCaller(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, s.webhookOut(*obj, false))
}
func (s *Server) handleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	req, ok := decodeWebhookRequest(w, r)
	if !ok {
		return
	}
	req.Owner = instances.EffectiveOwner(identityFromContext(r.Context()).Subject)
	if err := validateWebhook(&req); err != nil {
		writeError(w, 422, err)
		return
	}
	if err := s.validateWebhookTarget(r, &req); err != nil {
		writeError(w, 422, err)
		return
	}
	var list v1alpha1.AgentWebhookList
	if err := s.templateClient.List(r.Context(), &list, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, 500, err)
		return
	}
	count := 0
	for _, x := range list.Items {
		if instances.EffectiveOwner(x.Spec.Owner) == req.Owner {
			count++
			if strings.EqualFold(strings.TrimSpace(x.Spec.Name), strings.TrimSpace(req.Name)) {
				writeError(w, 409, errors.New("webhook name is already in use by this owner"))
				return
			}
		}
	}
	if count >= 20 {
		writeError(w, 409, errors.New("owner webhook limit reached"))
		return
	}
	id, err := instances.NewID()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	id = "wh-" + id
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.owner, h.reason = "webhook", strings.TrimPrefix(id, "wh-"), req.Owner, "webhook created"
	}
	obj := v1alpha1.AgentWebhook{ObjectMeta: metav1.ObjectMeta{Name: id, Namespace: s.definitionNS, OwnerReferences: nil}, Spec: req.AgentWebhookSpec}
	generated := ""
	if req.GenerateSecret {
		generated, ok = generateWebhookSecret(req.Auth.Type)
		if !ok {
			writeError(w, 500, errors.New("could not generate secret"))
			return
		}
	} else {
		generated = req.Secret
	}
	if err := s.templateClient.Create(r.Context(), &obj); err != nil {
		if apierrors.IsAlreadyExists(err) {
			writeError(w, 409, errors.New("webhook ID collision"))
		} else {
			writeError(w, 500, err)
		}
		return
	}
	if generated != "" {
		if err := s.writeWebhookSecret(r, obj, generated); err != nil {
			_ = s.templateClient.Delete(r.Context(), &obj)
			writeError(w, 500, err)
			return
		}
	}
	result := s.webhookOut(obj, generated != "")
	writeWebhookResponse(w, 201, result, generated, req.GenerateSecret)
}
func (s *Server) handleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	obj, ok := s.webhookForCaller(w, r)
	if !ok {
		return
	}
	req, ok := decodeWebhookRequest(w, r)
	if !ok {
		return
	}
	req.Owner = obj.Spec.Owner
	adminForeign := s.webhookAdminForeign(r, *obj)
	if adminForeign {
		candidate := req.AgentWebhookSpec
		candidate.Owner = obj.Spec.Owner
		candidate.Enabled = obj.Spec.Enabled
		if !reflect.DeepEqual(candidate, obj.Spec) || req.Secret != "" || req.GenerateSecret {
			writeError(w, 403, errors.New("admins may only change enabled on another owner's webhook"))
			return
		}
	}
	if err := validateWebhook(&req); err != nil {
		writeError(w, 422, err)
		return
	}
	if !adminForeign {
		if err := s.validateWebhookTarget(r, &req); err != nil {
			writeError(w, 422, err)
			return
		}
	}
	var existing v1alpha1.AgentWebhookList
	if err := s.templateClient.List(r.Context(), &existing, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, 500, err)
		return
	}
	for _, x := range existing.Items {
		if x.Name != obj.Name && instances.EffectiveOwner(x.Spec.Owner) == instances.EffectiveOwner(obj.Spec.Owner) && strings.EqualFold(strings.TrimSpace(x.Spec.Name), strings.TrimSpace(req.Name)) {
			writeError(w, 409, errors.New("webhook name is already in use by this owner"))
			return
		}
	}
	obj.Spec = req.AgentWebhookSpec
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.owner, h.reason = "webhook", strings.TrimPrefix(obj.Name, "wh-"), obj.Spec.Owner, "webhook updated"
	}
	generated := ""
	replacement := req.Secret
	if req.GenerateSecret {
		generated, ok = generateWebhookSecret(req.Auth.Type)
		if !ok {
			writeError(w, 500, errors.New("could not generate secret"))
			return
		}
		replacement = generated
	}
	if replacement != "" {
		if err := s.writeWebhookSecret(r, *obj, replacement); err != nil {
			writeError(w, 500, err)
			return
		}
	}
	if err := s.templateClient.Update(r.Context(), obj); err != nil {
		writeError(w, 500, err)
		return
	}
	out := s.webhookOut(*obj, false)
	writeWebhookResponse(w, 200, out, generated, req.GenerateSecret)
}
func (s *Server) handleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	obj, ok := s.webhookForCaller(w, r)
	if !ok {
		return
	}
	if err := s.templateClient.Delete(r.Context(), obj); err != nil {
		writeError(w, 500, err)
		return
	}
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.owner, h.reason = "webhook", strings.TrimPrefix(obj.Name, "wh-"), obj.Spec.Owner, "webhook deleted"
	}
	_ = s.templateClient.Delete(r.Context(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: obj.Name, Namespace: s.definitionNS}})
	w.WriteHeader(204)
}
func (s *Server) handleRotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	obj, ok := s.webhookForCaller(w, r)
	if !ok {
		return
	}
	if s.webhookAdminForeign(r, *obj) {
		writeError(w, 403, errors.New("admins cannot rotate another owner's webhook secret"))
		return
	}
	var req struct {
		Secret         string `json:"secret,omitempty"`
		GenerateSecret bool   `json:"generateSecret,omitempty"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || ((req.Secret != "") == req.GenerateSecret) {
		writeError(w, 400, errors.New("provide either secret or generateSecret"))
		return
	}
	secret := req.Secret
	if req.GenerateSecret {
		secret, ok = generateWebhookSecret(obj.Spec.Auth.Type)
		if !ok {
			writeError(w, 500, errors.New("could not generate secret"))
			return
		}
	}
	if err := s.writeWebhookSecret(r, *obj, secret); err != nil {
		writeError(w, 500, err)
		return
	}
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.owner, h.reason = "webhook", strings.TrimPrefix(obj.Name, "wh-"), obj.Spec.Owner, "webhook secret rotated"
	}
	writeWebhookResponse(w, 200, s.webhookOut(*obj, false), secret, req.GenerateSecret)
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	obj, ok := s.webhookForCaller(w, r)
	if !ok {
		return
	}
	if h := resourceTargetFromContext(r.Context()); h != nil {
		h.kind, h.id, h.owner, h.reason = "webhook", strings.TrimPrefix(obj.Name, "wh-"), obj.Spec.Owner, "webhook test dry-run"
	}
	if s.webhookAdminForeign(r, *obj) {
		writeError(w, 403, errors.New("admins cannot test another owner's webhook"))
		return
	}
	var req struct {
		Headers map[string]string `json:"headers"`
		Payload json.RawMessage   `json:"payload"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		writeError(w, 400, err)
		return
	}
	var sample map[string]json.RawMessage
	if len(req.Payload) == 0 || json.Unmarshal(req.Payload, &sample) != nil || sample == nil {
		writeError(w, 400, errors.New("payload must be a JSON object"))
		return
	}
	headers := map[string][]string{}
	for k, v := range req.Headers {
		headers[http.CanonicalHeaderKey(k)] = []string{v}
	}
	warnings := s.webhookOut(*obj, false).Warnings
	filters := make([]webhookeval.Filter, 0, len(obj.Spec.Filters))
	for _, f := range obj.Spec.Filters {
		filters = append(filters, webhookeval.Filter{Header: f.Header, Path: f.Path, In: f.In, NotIn: f.NotIn})
	}
	outcomes, matched, err := webhookeval.EvaluateFilters(filters, headers, req.Payload)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error(), "outcomes": outcomes, "warnings": warnings})
		return
	}
	if !matched {
		writeJSON(w, 200, map[string]any{"matched": false, "outcomes": outcomes, "warnings": warnings})
		return
	}
	variables := map[string]webhookeval.Variable{}
	for name, v := range obj.Spec.Variables {
		variables[name] = webhookeval.Variable{Path: v.Path, Type: v.Type, Values: v.Values, Pattern: v.Pattern, Default: v.Default}
	}
	prompt, values, err := webhookeval.RenderPrompt(obj.Spec.Prompt, variables, req.Payload)
	if err != nil {
		writeJSON(w, 422, map[string]any{"error": err.Error(), "outcomes": outcomes, "warnings": warnings})
		return
	}
	writeJSON(w, 200, map[string]any{"matched": true, "outcomes": outcomes, "values": values, "prompt": prompt, "warnings": warnings})
}

func (s *Server) handlePreviewWebhook(w http.ResponseWriter, r *http.Request) {
	if s.authMode == AuthModeNone {
		writeError(w, 404, errors.New("not found"))
		return
	}
	if !s.webhooksClientOK(w) {
		return
	}
	var req struct {
		Spec    webhookRequest    `json:"spec"`
		Headers map[string]string `json:"headers"`
		Payload json.RawMessage   `json:"payload"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		writeError(w, 400, err)
		return
	}
	var sample map[string]json.RawMessage
	if len(req.Payload) == 0 || json.Unmarshal(req.Payload, &sample) != nil || sample == nil {
		writeError(w, 400, errors.New("payload must be a JSON object"))
		return
	}
	req.Spec.Owner = instances.EffectiveOwner(identityFromContext(r.Context()).Subject)
	if err := validateWebhook(&req.Spec); err != nil {
		writeError(w, 422, err)
		return
	}
	headers := map[string][]string{}
	for k, v := range req.Headers {
		headers[http.CanonicalHeaderKey(k)] = []string{v}
	}
	warnings := []string{}
	if !webhookHasAuthorFilter(req.Spec.Filters) {
		warnings = append(warnings, "No author filter is configured; requests from any sender matching the other filters can start work.")
	}
	filters := make([]webhookeval.Filter, 0, len(req.Spec.Filters))
	for _, f := range req.Spec.Filters {
		filters = append(filters, webhookeval.Filter{Header: f.Header, Path: f.Path, In: f.In, NotIn: f.NotIn})
	}
	outcomes, matched, err := webhookeval.EvaluateFilters(filters, headers, req.Payload)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error(), "outcomes": outcomes, "warnings": warnings})
		return
	}
	if !matched {
		writeJSON(w, 200, map[string]any{"matched": false, "outcomes": outcomes, "warnings": warnings})
		return
	}
	variables := map[string]webhookeval.Variable{}
	for name, v := range req.Spec.Variables {
		variables[name] = webhookeval.Variable{Path: v.Path, Type: v.Type, Values: v.Values, Pattern: v.Pattern, Default: v.Default}
	}
	prompt, values, err := webhookeval.RenderPrompt(req.Spec.Prompt, variables, req.Payload)
	if err != nil {
		writeJSON(w, 422, map[string]any{"error": err.Error(), "outcomes": outcomes, "warnings": warnings})
		return
	}
	writeJSON(w, 200, map[string]any{"matched": true, "outcomes": outcomes, "values": values, "prompt": prompt, "warnings": warnings})
}

func decodeWebhookRequest(w http.ResponseWriter, r *http.Request) (webhookRequest, bool) {
	var req webhookRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		writeError(w, 400, err)
		return req, false
	}
	if err := validateWebhook(&req); err != nil {
		writeError(w, 422, err)
		return req, false
	}
	return req, true
}
func validateWebhook(req *webhookRequest) error {
	if len(req.Name) == 0 || len(req.Name) > 54 || !webhookNameRE.MatchString(req.Name) {
		return errors.New("name must be a valid agent-name prefix of at most 54 characters")
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return errors.New("prompt is required")
	}
	if len(req.Prompt) > 65536 {
		return errors.New("prompt exceeds 64 KiB")
	}
	if req.Auth.Type != "hmac-sha256" && req.Auth.Type != "standard-webhooks" && req.Auth.Type != "token" {
		return errors.New("auth.type is invalid")
	}
	if req.Auth.Type != "standard-webhooks" && req.Auth.Header == "" {
		return errors.New("auth.header is required")
	}
	if req.Auth.Type == "hmac-sha256" {
		if req.Auth.Encoding == "" {
			req.Auth.Encoding = "hex"
		}
		if req.Auth.Encoding != "hex" && req.Auth.Encoding != "base64" {
			return errors.New("auth.encoding must be hex or base64")
		}
	}
	if (req.Target.Agent == nil) == (req.Target.Template == nil) {
		return errors.New("exactly one target is required")
	}
	if req.MaxPerHour == 0 {
		req.MaxPerHour = 20
	}
	if req.MaxPerHour < 1 || req.MaxPerHour > 120 {
		return errors.New("maxPerHour must be between 1 and 120")
	}
	if t := req.Target.Agent; t != nil {
		if t.TimeoutSeconds == 0 {
			t.TimeoutSeconds = 3600
		}
		if t.TimeoutSeconds < 60 || t.TimeoutSeconds > 86400 {
			return errors.New("target.agent.timeoutSeconds must be between 60 and 86400")
		}
	}
	if t := req.Target.Template; t != nil {
		if t.MaxRunning == 0 {
			t.MaxRunning = 3
		}
		if t.MaxRunning < 1 || t.MaxRunning > 10 {
			return errors.New("target.template.maxRunning must be between 1 and 10")
		}
		if t.TimeoutSeconds == 0 {
			t.TimeoutSeconds = 3600
		}
		if t.TimeoutSeconds < 60 || t.TimeoutSeconds > 86400 {
			return errors.New("target.template.timeoutSeconds must be between 60 and 86400")
		}
		if t.DeleteFinishedAfter == "" {
			t.DeleteFinishedAfter = "24h"
		}
		d, err := parseWebhookDuration(t.DeleteFinishedAfter)
		if err != nil || d < time.Hour || d > 30*24*time.Hour {
			return errors.New("target.template.deleteFinishedAfter must be from 1h to 30d")
		}
	}
	if len(req.Filters) > 100 {
		return errors.New("filters exceeds limit")
	}
	if len(req.Variables) > 20 {
		return errors.New("variables allows at most 20 fields")
	}
	variables := make(map[string]webhookeval.Variable, len(req.Variables))
	for name, v := range req.Variables {
		variables[name] = webhookeval.Variable{Path: v.Path, Type: v.Type, Values: v.Values, Pattern: v.Pattern, Default: v.Default}
	}
	if err := webhookeval.ValidateDefinition(req.Prompt, variables); err != nil {
		return err
	}
	for i, f := range req.Filters {
		if (f.Header == "") == (f.Path == "") {
			return fmt.Errorf("filters[%d] requires exactly one of header or path", i)
		}
		if (len(f.In) > 0) == (len(f.NotIn) > 0) {
			return fmt.Errorf("filters[%d] requires exactly one of in or notIn", i)
		}
		if len(f.In) == 0 && len(f.NotIn) == 0 {
			return fmt.Errorf("filters[%d] requires a non-empty in or notIn", i)
		}
		if len(f.Path) > 0 {
			if _, _, err := webhookeval.ResolvePath([]byte(`{}`), f.Path); err != nil {
				return fmt.Errorf("filters[%d].path: %w", i, err)
			}
		}
	}
	for _, repo := range req.Repositories {
		if err := instances.ValidateSSHRepoURL(repo.URL); err != nil {
			return fmt.Errorf("repositories: %w", err)
		}
	}
	if d := req.Duplicates; d != nil {
		if (d.Header == "") == (d.Path == "") {
			return errors.New("duplicates requires exactly one of header or path")
		}
		if d.Window == "" {
			d.Window = "24h"
		}
		duration, err := parseWebhookDuration(d.Window)
		if err != nil || duration <= 0 || duration > 7*24*time.Hour {
			return errors.New("duplicates.window must be greater than zero and at most 7d")
		}
		if d.Path != "" {
			if _, _, err := webhookeval.ResolvePath([]byte(`{}`), d.Path); err != nil {
				return fmt.Errorf("duplicates.path: %w", err)
			}
		}
	}
	return nil
}

func parseWebhookDuration(value string) (time.Duration, error) {
	if strings.HasSuffix(value, "d") {
		days, err := strconv.ParseInt(strings.TrimSuffix(value, "d"), 10, 64)
		if err != nil || days <= 0 || days > 3650 {
			return 0, errors.New("invalid day duration")
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(value)
}

func (s *Server) webhookOwnerRole(subject string) string {
	var resolver subjectRoleResolver
	if s.localAuth != nil {
		resolver = s.localAuth
	}
	role, ok := resolveOwnerRole(s.authMode, subject, "", "", false, resolver, s.configuredAdminUsers)
	if !ok {
		return "user"
	}
	return role
}

func (s *Server) webhookAdminForeign(r *http.Request, obj v1alpha1.AgentWebhook) bool {
	return roleFromContext(r.Context()) == "admin" && instances.EffectiveOwner(obj.Spec.Owner) != instances.EffectiveOwner(identityFromContext(r.Context()).Subject)
}

func (s *Server) validateWebhookTarget(r *http.Request, req *webhookRequest) error {
	owner := instances.EffectiveOwner(req.Owner)
	role := s.webhookOwnerRole(owner)
	if req.Target.Agent != nil {
		id := req.Target.Agent.ID
		if id == "" {
			return errors.New("target.agent.id is required")
		}
		specs, err := s.provisioner.Specs(r.Context())
		if err != nil {
			return err
		}
		for _, sp := range specs {
			if sp.ID == id {
				if role != "admin" && instances.EffectiveOwner(sp.Owner) != owner {
					return errors.New("target agent is not available to this webhook owner")
				}
				if len(req.Repositories) > 0 && sp.SSHCredentialID == "" {
					return errors.New("target agent needs an SSH key to use webhook repositories")
				}
				return nil
			}
		}
		return errors.New("target agent was not found")
	}
	if s.templateClient == nil {
		return errors.New("template storage is unavailable")
	}
	tpl := &v1alpha1.AgentTemplate{}
	if err := s.templateClient.Get(r.Context(), types.NamespacedName{Name: "tpl-" + req.Target.Template.ID, Namespace: s.definitionNS}, tpl); err != nil {
		return errors.New("target template was not found")
	}
	if !(role == "admin" || tpl.Spec.Shared || builtintemplates.IsBuiltIn(tpl) || instances.EffectiveOwner(tpl.Spec.Owner) == owner) {
		return errors.New("target template is not available to this webhook owner")
	}
	var create instances.CreateRequest
	if err := json.Unmarshal(tpl.Spec.Instance.Raw, &create); err != nil {
		return errors.New("target template is invalid")
	}
	if create.Mode != "task" {
		return errors.New("target template must use task mode")
	}
	open := map[string]v1alpha1.AgentTemplateParameter{}
	for _, p := range tpl.Spec.Parameters {
		open[p.Field] = p
	}
	if _, ok := open["taskInstructions"]; !ok {
		return errors.New("target template must leave taskInstructions open")
	}
	if len(req.Repositories) > 0 {
		p, ok := open["repos"]
		if !ok {
			return errors.New("target template must leave Repositories open when webhook repositories are set")
		}
		if len(p.Allowed) > 0 {
			for i, repo := range req.Repositories {
				allowed := false
				for _, a := range p.Allowed {
					if instances.RepoURLKey(a.URL) == instances.RepoURLKey(repo.URL) && (a.Branch == "" || repo.Branch == "" || a.Branch == repo.Branch) {
						allowed = true
						if a.Branch != "" {
							req.Repositories[i].Branch = a.Branch
						}
					}
				}
				if !allowed {
					return errors.New("webhook repository is outside the template's allowed list")
				}
			}
		}
	}
	if create.VolumeRetentionPolicy == "retain" {
		return errors.New("target template cannot retain volumes")
	}
	provided := map[string]json.RawMessage{}
	if len(req.Target.Template.Parameters.Raw) > 0 {
		if err := json.Unmarshal(req.Target.Template.Parameters.Raw, &provided); err != nil || provided == nil {
			return errors.New("target.template.parameters must be an object")
		}
	}
	for field, raw := range provided {
		p, ok := open[field]
		if !ok {
			return fmt.Errorf("target.template.parameters includes undeclared field %q", field)
		}
		if field == "taskInstructions" {
			return errors.New("target.template.parameters cannot set taskInstructions; the webhook prompt supplies it")
		}
		if field == "repos" && len(req.Repositories) > 0 {
			return errors.New("repositories must be set in one place: webhook repositories or template parameters")
		}
		switch field {
		case "repos":
			var repos []instances.RepoSpec
			if json.Unmarshal(raw, &repos) != nil {
				return errors.New("target.template.parameters.repos must be a list")
			}
			for i, repo := range repos {
				if err := instances.ValidateSSHRepoURL(repo.URL); err != nil {
					return err
				}
				if len(p.Allowed) > 0 {
					allowed := false
					for _, a := range p.Allowed {
						if instances.RepoURLKey(a.URL) == instances.RepoURLKey(repo.URL) && (a.Branch == "" || repo.Ref == "" || a.Branch == repo.Ref) {
							allowed = true
							if a.Branch != "" {
								repos[i].Ref = a.Branch
							}
						}
					}
					if !allowed {
						return fmt.Errorf("repository %q is outside the template's allowed list", repo.URL)
					}
				}
			}
			create.Repos = repos
		case "tags":
			var tags []string
			if json.Unmarshal(raw, &tags) != nil {
				return errors.New("target.template.parameters.tags must be a list of strings")
			}
			canonical, err := instances.ValidateTags(tags)
			if err != nil {
				return fmt.Errorf("target.template.parameters.tags: %w", err)
			}
			create.Tags = canonical
		case "credentials":
			recorder := httptest.NewRecorder()
			if !applyTemplateCredentials(recorder, r, s.creds, tpl.Spec.Parameters, raw, &create) {
				return errors.New("target.template.parameters.credentials are invalid")
			}
		case "llmGateway":
			recorder := httptest.NewRecorder()
			if !s.applyTemplateGateway(recorder, r, raw, &create) {
				return errors.New("target.template.parameters.llmGateway is invalid")
			}
		}
	}
	for field, p := range open {
		if p.Required && field != "taskInstructions" && !(field == "repos" && len(req.Repositories) > 0) {
			if _, ok := provided[field]; !ok {
				return fmt.Errorf("target.template.parameters must provide required field %q", field)
			}
		}
	}
	if (len(req.Repositories) > 0 || len(create.Repos) > 0 || create.RepoURL != "") && create.SSHCredentialID == "" {
		return errors.New("target template needs an SSH key to use webhook repositories")
	}
	return nil
}
func generateWebhookSecret(authType string) (string, bool) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", false
	}
	if authType == "standard-webhooks" {
		return "whsec_" + base64.StdEncoding.EncodeToString(b), true
	}
	return base64.RawURLEncoding.EncodeToString(b), true
}
func (s *Server) writeWebhookSecret(r *http.Request, obj v1alpha1.AgentWebhook, value string) error {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: obj.Name, Namespace: s.definitionNS, OwnerReferences: []metav1.OwnerReference{{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentWebhook", Name: obj.Name, UID: obj.UID, Controller: ptr(true)}}}, Type: corev1.SecretTypeOpaque, Data: map[string][]byte{"secret": []byte(value)}}
	old := &corev1.Secret{}
	key := types.NamespacedName{Name: obj.Name, Namespace: s.definitionNS}
	if err := s.templateClient.Get(r.Context(), key, old); err == nil {
		secret.ResourceVersion = old.ResourceVersion
		secret.OwnerReferences = old.OwnerReferences
		return s.templateClient.Update(r.Context(), secret)
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	return s.templateClient.Create(r.Context(), secret)
}
func ptr[T any](x T) *T { return &x }
func (s *Server) webhookOut(obj v1alpha1.AgentWebhook, hasSecret bool) webhookSummary {
	if !hasSecret {
		secret := &corev1.Secret{}
		err := s.templateClient.Get(context.TODO(), types.NamespacedName{Name: obj.Name, Namespace: s.definitionNS}, secret)
		hasSecret = err == nil && len(secret.Data["secret"]) > 0
	}
	warnings := []string{}
	if !webhookHasAuthorFilter(obj.Spec.Filters) {
		warnings = append(warnings, "No author filter is configured; requests from any sender matching the other filters can start work.")
	}
	return webhookSummary{ID: strings.TrimPrefix(obj.Name, "wh-"), Name: obj.Spec.Name, Description: obj.Spec.Description, Owner: obj.Spec.Owner, Enabled: obj.Spec.Enabled, Auth: obj.Spec.Auth, Filters: obj.Spec.Filters, Variables: obj.Spec.Variables, Prompt: obj.Spec.Prompt, Repositories: obj.Spec.Repositories, Target: obj.Spec.Target, Duplicates: obj.Spec.Duplicates, MaxPerHour: maxInt32(obj.Spec.MaxPerHour, 20), Path: "/hooks/" + strings.TrimPrefix(obj.Name, "wh-"), Warnings: warnings, HasSecret: hasSecret, Status: obj.Status}
}
func writeWebhookResponse(w http.ResponseWriter, status int, summary webhookSummary, secret string, generated bool) {
	if !generated {
		writeJSON(w, status, summary)
		return
	}
	data, err := json.Marshal(summary)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var response map[string]any
	if err := json.Unmarshal(data, &response); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	response["secret"] = secret
	writeJSON(w, status, response)
}
func maxInt32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
func webhookHasAuthorFilter(filters []v1alpha1.AgentWebhookFilter) bool {
	for _, f := range filters {
		p := strings.ToLower(f.Path)
		if strings.Contains(p, "sender.login") || strings.Contains(p, "user.login") || strings.Contains(p, "author") {
			return true
		}
	}
	return false
}
func (s *Server) webhookForCaller(w http.ResponseWriter, r *http.Request) (*v1alpha1.AgentWebhook, bool) {
	id := r.PathValue("id")
	if !strings.HasPrefix(id, "wh-") {
		id = "wh-" + id
	}
	obj := &v1alpha1.AgentWebhook{}
	err := s.templateClient.Get(r.Context(), types.NamespacedName{Name: id, Namespace: s.definitionNS}, obj)
	if apierrors.IsNotFound(err) {
		writeError(w, 404, errors.New("webhook not found"))
		return nil, false
	}
	if err != nil {
		writeError(w, 500, err)
		return nil, false
	}
	if roleFromContext(r.Context()) != "admin" && instances.EffectiveOwner(obj.Spec.Owner) != instances.EffectiveOwner(identityFromContext(r.Context()).Subject) {
		writeError(w, 404, errors.New("webhook not found"))
		return nil, false
	}
	return obj, true
}
