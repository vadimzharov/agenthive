package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/backup"
	"github.com/vadimzharov/agenthive/internal/builtintemplates"
	"github.com/vadimzharov/agenthive/internal/crdseed"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type templateResponse struct {
	ID                    string                            `json:"id"`
	Name                  string                            `json:"name"`
	Owner                 string                            `json:"owner"`
	Shared                bool                              `json:"shared"`
	Description           string                            `json:"description"`
	Instance              json.RawMessage                   `json:"instance"`
	Parameters            []v1alpha1.AgentTemplateParameter `json:"parameters"`
	UpdatedBy             string                            `json:"updatedBy"`
	UpdatedAt             *metav1.Time                      `json:"updatedAt"`
	UsedBy                []string                          `json:"usedBy"`
	BuiltIn               bool                              `json:"builtIn"`
	Edited                bool                              `json:"edited"`
	Hidden                bool                              `json:"hidden"`
	NewerBuiltInAvailable bool                              `json:"newerBuiltInAvailable"`
}

type templateRequest struct {
	Name        string                            `json:"name"`
	Shared      bool                              `json:"shared,omitempty"`
	Description string                            `json:"description,omitempty"`
	Instance    json.RawMessage                   `json:"instance"`
	Parameters  []v1alpha1.AgentTemplateParameter `json:"parameters,omitempty"`
}

var templateNeedIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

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
	if len(req.Parameters) > 5 {
		writeError(w, http.StatusBadRequest, errors.New("parameters allows at most 5 fields"))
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
	if _, ok := fields["serverPassword"]; ok {
		writeError(w, http.StatusBadRequest, errors.New("templates never store passwords; each agent gets its own"))
		return req, false
	}
	if _, ok := fields["labels"]; ok {
		writeError(w, http.StatusBadRequest, errors.New("labels are not supported in Agent Templates yet"))
		return req, false
	}
	var create instances.CreateRequest
	d = json.NewDecoder(bytes.NewReader(req.Instance))
	d.DisallowUnknownFields()
	if err := d.Decode(&create); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid instance: %w", err))
		return req, false
	}
	if create.ServerPassword != "" || hasSurfacePassword(create.Capabilities) {
		writeError(w, http.StatusBadRequest, errors.New("templates never store passwords; each agent gets its own"))
		return req, false
	}
	if create.IngressHost != nil && *create.IngressHost != "" || hasCapabilitySurfaceHost(create.Capabilities) {
		writeError(w, http.StatusBadRequest, errors.New("templates use default hostnames; explicit host overrides are not allowed"))
		return req, false
	}
	if create.SSHCredentialName != "" || len(create.EnvCredentialNames) > 0 || len(create.DockerConfigCredentialNames) > 0 || len(create.FileCredentialNames) > 0 || create.RestoreConfigFrom != "" {
		writeError(w, http.StatusBadRequest, errors.New("templates store references by ID; use the ID fields"))
		return req, false
	}
	if create.Mode == "task" && strings.TrimSpace(create.TaskInstructions) == "" && requiredTemplateParam(req.Parameters, "taskInstructions") {
		create.TaskInstructions = "template parameter supplied at deployment"
	}
	seen := map[string]bool{}
	needIDs := map[string]bool{}
	sshNeeds := 0
	for _, p := range req.Parameters {
		if p.Field != "taskInstructions" && p.Field != "repos" && p.Field != "tags" && p.Field != "credentials" && p.Field != "llmGateway" {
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
		if p.Field != "credentials" && len(p.Needs) > 0 {
			writeError(w, http.StatusBadRequest, errors.New("needs is only valid for credentials parameter"))
			return req, false
		}
		if p.Field == "credentials" && len(p.Needs) == 0 {
			writeError(w, http.StatusBadRequest, errors.New("credentials parameter requires at least one need"))
			return req, false
		}
		if len(p.Needs) > 10 {
			writeError(w, http.StatusBadRequest, errors.New("credentials parameter allows at most 10 needs"))
			return req, false
		}
		for _, need := range p.Needs {
			if !templateNeedIDPattern.MatchString(need.ID) || len(need.ID) > 40 {
				writeError(w, http.StatusBadRequest, errors.New("credential need id must match ^[a-z0-9][a-z0-9-]*$ and be at most 40 characters"))
				return req, false
			}
			if strings.TrimSpace(need.Label) == "" || len(need.Label) > 80 || len(need.Help) > 300 || len(need.EnvVar) > 253 {
				writeError(w, http.StatusBadRequest, errors.New("credential need label, help, or envVar exceeds its length limit"))
				return req, false
			}
			if len(need.AnyKeys) > 20 {
				writeError(w, http.StatusBadRequest, errors.New("credential need anyKeys allows at most 20 keys"))
				return req, false
			}
			for _, key := range need.AnyKeys {
				if key == "" || len(key) > 253 {
					writeError(w, http.StatusBadRequest, errors.New("credential need keys must be 1 to 253 characters"))
					return req, false
				}
			}
			if needIDs[need.ID] {
				writeError(w, http.StatusBadRequest, fmt.Errorf("duplicate credential need id %q", need.ID))
				return req, false
			}
			needIDs[need.ID] = true
			switch need.Kind {
			case "env":
				if need.EnvVar != "" || len(need.AnyKeys) == 0 {
					writeError(w, http.StatusBadRequest, fmt.Errorf("credential need %q of kind env requires anyKeys and cannot set envVar", need.ID))
					return req, false
				}
			case "file":
				if need.EnvVar == "" || len(need.AnyKeys) > 0 {
					writeError(w, http.StatusBadRequest, fmt.Errorf("credential need %q of kind file requires envVar and cannot set anyKeys", need.ID))
					return req, false
				}
			case "ssh":
				sshNeeds++
				if need.EnvVar != "" || len(need.AnyKeys) > 0 {
					writeError(w, http.StatusBadRequest, fmt.Errorf("credential need %q of kind ssh cannot set anyKeys or envVar", need.ID))
					return req, false
				}
			case "registry":
				if need.EnvVar != "" || len(need.AnyKeys) > 0 {
					writeError(w, http.StatusBadRequest, fmt.Errorf("credential need %q of kind registry cannot set anyKeys or envVar", need.ID))
					return req, false
				}
			default:
				writeError(w, http.StatusBadRequest, fmt.Errorf("credential need %q has unsupported kind", need.ID))
				return req, false
			}
		}
		if p.Field == "repos" {
			for _, allowed := range p.Allowed {
				if err := instances.ValidateSSHRepoURL(allowed.URL); err != nil {
					writeError(w, http.StatusBadRequest, err)
					return req, false
				}
			}
		}
	}
	if sshNeeds > 1 {
		writeError(w, http.StatusBadRequest, errors.New("credentials parameter allows at most one ssh need"))
		return req, false
	}
	if sshNeeds > 0 && create.SSHCredentialID != "" {
		writeError(w, http.StatusBadRequest, errors.New("an open ssh credential need cannot be combined with a fixed ssh credential"))
		return req, false
	}
	if create.Mode == "task" && strings.TrimSpace(create.TaskInstructions) == "" && !requiredTemplateParam(req.Parameters, "taskInstructions") {
		writeError(w, http.StatusBadRequest, errors.New("task-mode templates require taskInstructions or a required taskInstructions parameter"))
		return req, false
	}
	return req, true
}

func hasSurfacePassword(caps map[string]json.RawMessage) bool {
	for _, raw := range caps {
		var capability map[string]json.RawMessage
		if json.Unmarshal(raw, &capability) != nil {
			continue
		}
		for _, surfaceRaw := range capability {
			var surface map[string]json.RawMessage
			if json.Unmarshal(surfaceRaw, &surface) == nil {
				if _, ok := surface["password"]; ok {
					return true
				}
			}
		}
	}
	return false
}

func hasCapabilitySurfaceHost(caps map[string]json.RawMessage) bool {
	for _, raw := range caps {
		var capability map[string]json.RawMessage
		if json.Unmarshal(raw, &capability) != nil {
			continue
		}
		for _, surfaceRaw := range capability {
			var surface map[string]json.RawMessage
			if json.Unmarshal(surfaceRaw, &surface) == nil {
				if host, ok := surface["host"]; ok && string(host) != `""` && string(host) != "null" {
					return true
				}
			}
		}
	}
	return false
}

func requiredTemplateParam(ps []v1alpha1.AgentTemplateParameter, field string) bool {
	for _, p := range ps {
		if p.Field == field && p.Required {
			return true
		}
	}
	return false
}

// validateTemplateCreate reuses the ordinary create preflight so catalog,
// capability, credential, repository, runtime and image checks stay aligned.
func (s *Server) validateTemplateCreate(w http.ResponseWriter, r *http.Request, req templateRequest) bool {
	return s.validateTemplateCreateWithStoredProxy(w, r, req, false)
}

func (s *Server) validateTemplateCreateWithStoredProxy(w http.ResponseWriter, r *http.Request, req templateRequest, unchangedStoredProxy bool) bool {
	var create instances.CreateRequest
	d := json.NewDecoder(bytes.NewReader(req.Instance))
	d.DisallowUnknownFields()
	if err := d.Decode(&create); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return false
	}
	identity := identityFromContext(r.Context())
	if identity.Via == "api-key" && identity.APIKeyScope == "instance" && create.EgressProxy != nil && !unchangedStoredProxy {
		writeError(w, http.StatusUnprocessableEntity, errors.New("instance keys cannot set an egress proxy preference in a template"))
		return false
	}
	if create.Mode == "task" && strings.TrimSpace(create.TaskInstructions) == "" && requiredTemplateParam(req.Parameters, "taskInstructions") {
		create.TaskInstructions = "template parameter supplied at deployment"
	}
	if resolveCredentialRequestNames(w, r, s.creds, nil, &create.SSHCredentialID, &create.SSHCredentialName, &create.EnvCredentialIDs, &create.EnvCredentialNames, &create.DockerConfigCredentialIDs, &create.DockerConfigCredentialNames, &create.FileCredentialIDs, &create.FileCredentialNames) != nil {
		return false
	}
	if req.Shared {
		if create.RestoreConfigFromID != "" || create.RestoreConfigFrom != "" {
			writeError(w, http.StatusBadRequest, errors.New("shared templates cannot reference saved configs"))
			return false
		}
		refs := append([]string{}, create.EnvCredentialIDs...)
		refs = append(refs, create.DockerConfigCredentialIDs...)
		refs = append(refs, create.FileCredentialIDs...)
		if create.SSHCredentialID != "" {
			refs = append(refs, create.SSHCredentialID)
		}
		refs = append(refs, instances.TemplateCredentialIDs(create)...)
		seen := map[string]bool{}
		for _, id := range refs {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			meta, found, err := s.creds.CredentialByID(r.Context(), id)
			if err != nil {
				writeError(w, 500, err)
				return false
			}
			if !found {
				writeError(w, 400, fmt.Errorf("shared template credential %q does not exist", id))
				return false
			}
			if !meta.Shared {
				writeError(w, 400, fmt.Errorf("shared template credential %q must be shared", id))
				return false
			}
		}
		repos := append([]instances.RepoSpec{}, create.Repos...)
		if create.RepoURL != "" {
			repos = append(repos, instances.RepoSpec{URL: create.RepoURL})
		}
		for _, p := range req.Parameters {
			if p.Field != "repos" {
				continue
			}
			for _, allowed := range p.Allowed {
				if err := instances.ValidateSSHRepoURL(allowed.URL); err != nil {
					writeError(w, http.StatusBadRequest, err)
					return false
				}
				repos = append(repos, instances.RepoSpec{URL: allowed.URL})
			}
		}
		saved, err := s.agentSettings.ListRepositories(r.Context())
		if err != nil {
			writeError(w, 500, err)
			return false
		}
		for _, want := range repos {
			found := false
			for _, candidate := range saved {
				if instances.RepoURLKey(candidate.URL) == instances.RepoURLKey(want.URL) && candidate.Shared {
					found = true
					break
				}
			}
			if !found {
				writeError(w, 400, fmt.Errorf("shared template repository %q must be a shared saved repository", want.URL))
				return false
			}
		}
	}
	id, err := templateID()
	if err != nil {
		writeError(w, 500, err)
		return false
	}
	create.Name = "template-check-" + id
	create.TemplateOpenSSH = templateHasCredentialNeed(req.Parameters, "ssh") && create.SSHCredentialID == ""
	create.TemplateOpenEnvKeys = templateOpenEnvKeys(req.Parameters)
	if _, err := s.provisioner.CheckCreateAvailableForTemplate(r.Context(), create); err != nil {
		if writeEgressProxyValidationError(w, err) {
			return false
		}
		var fg *instances.FieldGatedError
		if errors.As(err, &fg) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "fields": fg.Fields})
		} else {
			writeError(w, http.StatusBadRequest, err)
		}
		return false
	}
	return true
}

func templateOpenEnvKeys(parameters []v1alpha1.AgentTemplateParameter) []string {
	var keys []string
	for _, parameter := range parameters {
		if parameter.Field != "credentials" {
			continue
		}
		for _, need := range parameter.Needs {
			if need.Kind == "env" {
				keys = append(keys, need.AnyKeys...)
			}
		}
	}
	return keys
}

func templateHasCredentialNeed(parameters []v1alpha1.AgentTemplateParameter, kind string) bool {
	for _, parameter := range parameters {
		if parameter.Field != "credentials" {
			continue
		}
		for _, need := range parameter.Needs {
			if need.Kind == kind {
				return true
			}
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
	return instances.NewID()
}
func templateNameClaim(owner, name string) string {
	return backup.TemplateNameClaim(owner, name)
}
func (s *Server) claimTemplateName(ctx context.Context, owner, name, id string) error {
	return s.templateClient.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: templateNameClaim(owner, name), Namespace: s.definitionNS}, Data: map[string]string{"template": id}})
}
func templateOut(t v1alpha1.AgentTemplate) templateResponse {
	parameters := t.Spec.Parameters
	if parameters == nil {
		// A template with no open fields lists them as [], never null.
		parameters = []v1alpha1.AgentTemplateParameter{}
	}
	return templateResponse{ID: strings.TrimPrefix(t.Name, "tpl-"), Name: t.Spec.Name, Owner: t.Spec.Owner, Shared: t.Spec.Shared, Description: t.Spec.Description, Instance: append(json.RawMessage(nil), t.Spec.Instance.Raw...), Parameters: parameters, UpdatedBy: t.Spec.UpdatedBy, UpdatedAt: t.Spec.UpdatedAt, UsedBy: []string{}, BuiltIn: builtintemplates.IsBuiltIn(&t), Edited: builtintemplates.IsEdited(&t), Hidden: builtintemplates.IsHidden(&t), NewerBuiltInAvailable: t.Status.NewerBuiltInAvailable}
}
func (s *Server) templateVisible(r *http.Request, t v1alpha1.AgentTemplate) bool {
	id := identityFromContext(r.Context())
	if id.APIKeyScope == "instance" {
		return t.Spec.Shared || builtintemplates.IsBuiltIn(&t) || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(id.Subject)
	}
	return roleFromContext(r.Context()) == "admin" || t.Spec.Shared || builtintemplates.IsBuiltIn(&t) || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(id.Subject)
}

func hiddenTemplateUsableByRequest(r *http.Request) bool {
	id := identityFromContext(r.Context())
	return id.APIKeyScope != "instance" && roleFromContext(r.Context()) == "admin"
}

type templateDeployBody struct {
	Name       string                     `json:"name"`
	Template   string                     `json:"template"`
	TemplateID string                     `json:"templateId"`
	Parameters map[string]json.RawMessage `json:"parameters"`
}

func templateCredentialNeed(parameters []v1alpha1.AgentTemplateParameter, id string) (v1alpha1.AgentTemplateCredentialNeed, bool) {
	for _, parameter := range parameters {
		if parameter.Field != "credentials" {
			continue
		}
		for _, need := range parameter.Needs {
			if need.ID == id {
				return need, true
			}
		}
	}
	return v1alpha1.AgentTemplateCredentialNeed{}, false
}

func addTemplateRegistryCredential(req *instances.CreateRequest, id string) error {
	if req.Capabilities == nil {
		req.Capabilities = map[string]json.RawMessage{}
	}
	var buildkit map[string]json.RawMessage
	if raw := req.Capabilities["buildkit"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &buildkit); err != nil || buildkit == nil {
			return errors.New("template buildkit capability must be an object")
		}
	} else {
		buildkit = map[string]json.RawMessage{}
	}
	var ids []string
	if raw := buildkit["registryCredentialIds"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &ids); err != nil || ids == nil {
			return errors.New("template buildkit registryCredentialIds must be a list")
		}
	}
	found := false
	for _, existing := range ids {
		if existing == id {
			found = true
			break
		}
	}
	if !found {
		ids = appendUniqueCredentialID(ids, id)
	}
	rawIDs, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	buildkit["registryCredentialIds"] = rawIDs
	rawBuildkit, err := json.Marshal(buildkit)
	if err != nil {
		return err
	}
	req.Capabilities["buildkit"] = rawBuildkit
	req.DockerConfigCredentialIDs = appendUniqueCredentialID(req.DockerConfigCredentialIDs, id)
	return nil
}

func appendUniqueCredentialID(ids []string, id string) []string {
	for _, existing := range ids {
		if existing == id {
			return ids
		}
	}
	return append(ids, id)
}

func applyTemplateCredentials(w http.ResponseWriter, r *http.Request, manager *credentials.Manager, parameters []v1alpha1.AgentTemplateParameter, raw json.RawMessage, req *instances.CreateRequest) bool {
	hasNeeds := false
	for _, parameter := range parameters {
		if parameter.Field == "credentials" {
			if len(parameter.Needs) == 0 {
				writeError(w, http.StatusBadRequest, errors.New("credentials parameter has no credential needs"))
				return false
			}
			hasNeeds = true
		}
	}
	if !hasNeeds {
		if len(raw) != 0 {
			writeError(w, http.StatusBadRequest, errors.New("template does not declare credential needs"))
			return false
		}
		return true
	}
	if manager == nil {
		writeError(w, http.StatusInternalServerError, errors.New("credential storage is not configured"))
		return false
	}
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	var selected map[string]string
	if err := json.Unmarshal(raw, &selected); err != nil || selected == nil {
		writeError(w, http.StatusBadRequest, errors.New("credentials parameter must be an object of need IDs to credential IDs"))
		return false
	}
	accessible, err := manager.AccessibleCredentialIDs(r.Context(), instances.EffectiveOwner(identityFromContext(r.Context()).Subject))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return false
	}
	allowed := make(map[string]bool, len(accessible))
	for _, id := range accessible {
		allowed[id] = true
	}
	chosen := map[string]bool{}
	selectedIDs := make([]string, 0, len(selected))
	unknownIDs := make([]string, 0)
	for id := range selected {
		if _, ok := templateCredentialNeed(parameters, id); !ok {
			unknownIDs = append(unknownIDs, id)
		}
	}
	sort.Strings(unknownIDs)
	if len(unknownIDs) > 0 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown credential need %q", unknownIDs[0]))
		return false
	}
	for _, parameter := range parameters {
		if parameter.Field != "credentials" {
			continue
		}
		for _, need := range parameter.Needs {
			if _, ok := selected[need.ID]; ok {
				selectedIDs = append(selectedIDs, need.ID)
			}
		}
	}
	for _, id := range selectedIDs {
		credentialID := selected[id]
		need, ok := templateCredentialNeed(parameters, id)
		if !ok {
			continue
		}
		chosen[id] = true
		meta, found, err := manager.CredentialByID(r.Context(), credentialID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return false
		}
		if !found || !allowed[credentialID] {
			writeError(w, http.StatusBadRequest, fmt.Errorf("credential need %q requires a credential you can use", need.Label))
			return false
		}
		if meta.Kind != need.Kind {
			writeError(w, http.StatusBadRequest, fmt.Errorf("credential for need %q must be kind %s", need.Label, need.Kind))
			return false
		}
		if need.Kind == "env" {
			matched := false
			for _, key := range need.AnyKeys {
				for _, have := range meta.EnvKeys {
					if key == have {
						matched = true
					}
				}
			}
			if !matched {
				writeError(w, http.StatusBadRequest, fmt.Errorf("credential for need %q must contain at least one required key", need.Label))
				return false
			}
		}
		if need.Kind == "file" && meta.EnvVar != need.EnvVar {
			writeError(w, http.StatusBadRequest, fmt.Errorf("credential for need %q must use environment variable %s", need.Label, need.EnvVar))
			return false
		}
		switch need.Kind {
		case "ssh":
			req.SSHCredentialID = credentialID
		case "env":
			req.EnvCredentialIDs = appendUniqueCredentialID(req.EnvCredentialIDs, credentialID)
		case "file":
			req.FileCredentialIDs = appendUniqueCredentialID(req.FileCredentialIDs, credentialID)
		case "registry":
			if err := addTemplateRegistryCredential(req, credentialID); err != nil {
				writeError(w, http.StatusBadRequest, fmt.Errorf("credential need %q: %w", need.Label, err))
				return false
			}
		}
	}
	for _, parameter := range parameters {
		if parameter.Field == "credentials" {
			for _, need := range parameter.Needs {
				if need.Required && !chosen[need.ID] {
					writeError(w, http.StatusBadRequest, fmt.Errorf("required credential %q is missing", need.Label))
					return false
				}
			}
		}
	}
	return true
}

func (s *Server) applyTemplateGateway(w http.ResponseWriter, r *http.Request, raw json.RawMessage, req *instances.CreateRequest) bool {
	var name string
	if err := json.Unmarshal(raw, &name); err != nil || strings.TrimSpace(name) == "" {
		writeError(w, http.StatusBadRequest, errors.New("llmGateway parameter must be a saved endpoint name"))
		return false
	}
	if s.agentSettings == nil {
		writeError(w, http.StatusInternalServerError, errors.New("LLM gateway settings are not configured"))
		return false
	}
	endpoints, err := s.agentSettings.GetLLMEndpoints(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return false
	}
	for _, endpoint := range endpoints {
		if endpoint.Name == name {
			req.LLMBaseURL = endpoint.BaseURL
			req.LLMModels = append([]string(nil), endpoint.Models...)
			if req.AgentType == string(instances.AgentOpenCode) {
				enabled := true
				req.LLMSetDefault = &enabled
			}
			return true
		}
	}
	names := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		names = append(names, endpoint.Name)
	}
	writeError(w, http.StatusBadRequest, fmt.Errorf("LLM gateway %q was not found; available endpoints: %s", name, strings.Join(names, ", ")))
	return false
}

func (s *Server) decodeCreateRequest(w http.ResponseWriter, r *http.Request) (instances.CreateRequest, bool) {
	var fields map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&fields); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return instances.CreateRequest{}, false
	}
	_, byName := fields["template"]
	_, byID := fields["templateId"]
	if !byName && !byID {
		b, _ := json.Marshal(fields)
		r.Body = io.NopCloser(bytes.NewReader(b))
		var req instances.CreateRequest
		if err := decodeInstanceRequest(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return req, false
		}
		return req, true
	}
	var body templateDeployBody
	b, _ := json.Marshal(fields)
	if err := json.Unmarshal(b, &body); err != nil {
		writeError(w, 400, err)
		return instances.CreateRequest{}, false
	}
	allowed := map[string]bool{"name": true, "template": true, "templateId": true, "parameters": true}
	extra := []string{}
	for field := range fields {
		if !allowed[field] {
			extra = append(extra, field)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		writeError(w, 400, fmt.Errorf("template create does not accept other create fields: %s", strings.Join(extra, ", ")))
		return instances.CreateRequest{}, false
	}
	if body.Name == "" || byName == byID || body.Template == "" && byName || body.TemplateID == "" && byID {
		writeError(w, 400, errors.New("name and exactly one of template or templateId are required"))
		return instances.CreateRequest{}, false
	}
	if !s.templateClientOrFail(w) {
		return instances.CreateRequest{}, false
	}
	var tpl *v1alpha1.AgentTemplate
	if byID {
		var err error
		tpl, err = s.getTemplate(r.Context(), "tpl-"+body.TemplateID)
		if apierrors.IsNotFound(err) || err == nil && (builtintemplates.IsHidden(tpl) && !hiddenTemplateUsableByRequest(r) || !s.templateVisible(r, *tpl)) {
			writeError(w, 404, errors.New("template not found"))
			return instances.CreateRequest{}, false
		}
		if err != nil {
			writeError(w, 500, err)
			return instances.CreateRequest{}, false
		}
	} else {
		list := &v1alpha1.AgentTemplateList{}
		if err := s.templateClient.List(r.Context(), list, client.InNamespace(s.definitionNS)); err != nil {
			writeError(w, 500, err)
			return instances.CreateRequest{}, false
		}
		id := identityFromContext(r.Context())
		own := []v1alpha1.AgentTemplate{}
		shared := []v1alpha1.AgentTemplate{}
		builtins := []v1alpha1.AgentTemplate{}
		for _, item := range list.Items {
			if strings.EqualFold(item.Spec.Name, body.Template) {
				if builtintemplates.IsBuiltIn(&item) {
					if !builtintemplates.IsHidden(&item) || hiddenTemplateUsableByRequest(r) {
						builtins = append(builtins, item)
					}
					continue
				}
				if !item.Spec.Shared && instances.EffectiveOwner(item.Spec.Owner) == instances.EffectiveOwner(id.Subject) {
					own = append(own, item)
				} else if item.Spec.Shared {
					shared = append(shared, item)
				}
			}
		}
		matches := own
		if len(matches) == 0 {
			matches = shared
		}
		if len(matches) == 0 {
			matches = builtins
		}
		if len(matches) == 0 {
			writeError(w, 404, errors.New("template not found"))
			return instances.CreateRequest{}, false
		}
		if len(matches) > 1 {
			writeError(w, 400, errors.New("template name is ambiguous; use templateId"))
			return instances.CreateRequest{}, false
		}
		tpl = &matches[0]
	}
	if allowed, restricted := s.instanceTemplateAllowed(r, strings.TrimPrefix(tpl.Name, "tpl-")); restricted && !allowed {
		writeError(w, http.StatusNotFound, errors.New("template not found"))
		return instances.CreateRequest{}, false
	}
	var req instances.CreateRequest
	d := json.NewDecoder(bytes.NewReader(tpl.Spec.Instance.Raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		writeError(w, 400, fmt.Errorf("invalid template instance: %w", err))
		return req, false
	}
	req.Name = body.Name
	req.Template = tpl.Spec.Name
	req.TemplateID = strings.TrimPrefix(tpl.Name, "tpl-")
	declared := map[string]v1alpha1.AgentTemplateParameter{}
	for _, p := range tpl.Spec.Parameters {
		declared[p.Field] = p
	}
	for key := range body.Parameters {
		if _, ok := declared[key]; !ok {
			writeError(w, 400, fmt.Errorf("template does not declare parameter %q", key))
			return req, false
		}
	}
	if !applyTemplateCredentials(w, r, s.creds, tpl.Spec.Parameters, body.Parameters["credentials"], &req) {
		return req, false
	}
	if raw, ok := body.Parameters["llmGateway"]; ok && !s.applyTemplateGateway(w, r, raw, &req) {
		return req, false
	}
	for key, p := range declared {
		raw, ok := body.Parameters[key]
		if !ok {
			if p.Required {
				writeError(w, 400, fmt.Errorf("required parameter %q is missing", key))
				return req, false
			}
			continue
		}
		switch key {
		case "taskInstructions":
			var v string
			if json.Unmarshal(raw, &v) != nil {
				writeError(w, 400, errors.New("taskInstructions parameter must be a string"))
				return req, false
			}
			req.TaskInstructions = v
		case "repos":
			var repos []instances.RepoSpec
			if json.Unmarshal(raw, &repos) != nil {
				writeError(w, 400, errors.New("repos parameter must be a list of {url, ref?}"))
				return req, false
			}
			for i := range repos {
				if err := instances.ValidateSSHRepoURL(repos[i].URL); err != nil {
					writeError(w, 400, err)
					return req, false
				}
				if len(p.Allowed) > 0 {
					found := false
					for _, a := range p.Allowed {
						if instances.RepoURLKey(a.URL) == instances.RepoURLKey(repos[i].URL) {
							found = true
							if a.Branch != "" {
								if repos[i].Ref != "" && repos[i].Ref != a.Branch {
									writeError(w, 400, fmt.Errorf("repo %q must use branch %q", repos[i].URL, a.Branch))
									return req, false
								}
								repos[i].Ref = a.Branch
							}
							break
						}
					}
					if !found {
						writeError(w, 400, fmt.Errorf("repository %q is not allowed by this template", repos[i].URL))
						return req, false
					}
				}
			}
			req.Repos = repos
			req.RepoURL = ""
		case "tags":
			var tags []string
			if json.Unmarshal(raw, &tags) != nil {
				writeError(w, 400, errors.New("tags parameter must be a list of strings"))
				return req, false
			}
			seen := map[string]bool{}
			for _, tag := range req.Tags {
				seen[tag] = true
			}
			for _, tag := range tags {
				if !seen[tag] {
					req.Tags = append(req.Tags, tag)
					seen[tag] = true
				}
			}
		case "credentials":
			// Resolved before the ordinary fields above.
		case "llmGateway":
			// Resolved in the gateway-specific branch above.
		}
	}
	return req, true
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
	instanceKey := id.APIKeyScope == "instance"
	owner := r.URL.Query().Get("owner")
	if owner != "" && !admin {
		writeError(w, 403, errors.New("owner filter requires admin"))
		return
	}
	out := make([]templateResponse, 0)
	usage, err := s.templateOrchestratorUsageMap(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	for _, t := range list.Items {
		if builtintemplates.IsHidden(&t) && !hiddenTemplateUsableByRequest(r) {
			continue
		}
		if instanceKey {
			if allowed, restricted := s.instanceTemplateAllowed(r, strings.TrimPrefix(t.Name, "tpl-")); restricted && allowed {
				item := templateOut(t)
				item.UsedBy = usedByOrEmpty(usage[strings.TrimPrefix(t.Name, "tpl-")])
				out = append(out, item)
			} else if !restricted && (t.Spec.Shared || builtintemplates.IsBuiltIn(&t) || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(id.Subject)) {
				item := templateOut(t)
				item.UsedBy = usedByOrEmpty(usage[strings.TrimPrefix(t.Name, "tpl-")])
				out = append(out, item)
			}
		} else if admin {
			if owner == "" || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(owner) {
				item := templateOut(t)
				item.UsedBy = usedByOrEmpty(usage[strings.TrimPrefix(t.Name, "tpl-")])
				out = append(out, item)
			}
		} else if t.Spec.Shared || builtintemplates.IsBuiltIn(&t) || instances.EffectiveOwner(t.Spec.Owner) == instances.EffectiveOwner(id.Subject) {
			item := templateOut(t)
			item.UsedBy = usedByOrEmpty(usage[strings.TrimPrefix(t.Name, "tpl-")])
			out = append(out, item)
		}
	}
	sortTemplates(out)
	writeJSON(w, 200, out)
}

// sortTemplates orders templates by name, then ID. The cache returns them in
// random order.
func sortTemplates(out []templateResponse) {
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
}

func (s *Server) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	if allowed, restricted := s.instanceTemplateAllowed(r, r.PathValue("id")); restricted && !allowed {
		writeError(w, http.StatusNotFound, errors.New("template not found"))
		return
	}
	t, err := s.getTemplate(r.Context(), "tpl-"+r.PathValue("id"))
	if apierrors.IsNotFound(err) || err == nil && (builtintemplates.IsHidden(t) && !hiddenTemplateUsableByRequest(r) || !s.templateVisible(r, *t)) {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	if err != nil {
		writeError(w, 500, err)
		return
	}
	item := templateOut(*t)
	item.UsedBy = s.templateOrchestrators(r, strings.TrimPrefix(t.Name, "tpl-"))
	writeJSON(w, 200, item)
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
	if !s.validateTemplateCreate(w, r, req) {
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
	if err := s.claimTemplateName(r.Context(), owner, req.Name, t.Name); err != nil {
		if apierrors.IsAlreadyExists(err) {
			writeError(w, http.StatusConflict, errors.New("template name is already in use by this owner"))
		} else {
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	if err := s.templateClient.Create(r.Context(), t); err != nil {
		_ = s.templateClient.Delete(r.Context(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: templateNameClaim(owner, req.Name), Namespace: s.definitionNS}})
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 201, templateOut(*t))
}

func (s *Server) handleSaveInstanceAsTemplate(w http.ResponseWriter, r *http.Request) {
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}
	var body struct {
		Name        string `json:"name"`
		Shared      bool   `json:"shared,omitempty"`
		Description string `json:"description,omitempty"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		writeError(w, 400, err)
		return
	}
	if body.Name == "" {
		writeError(w, 400, errors.New("name is required"))
		return
	}
	if body.Shared && roleFromContext(r.Context()) != "admin" {
		writeError(w, 403, errors.New("sharing templates requires admin"))
		return
	}
	defaults, err := s.provisioner.CreateTemplateDefaults(r.Context(), spec.AgentType)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	create, err := createRequestFromStored(*spec, defaults)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	create.FollowedToolboxImageID = spec.FollowedToolboxImageID
	create.FollowedToolboxImageName = spec.FollowedToolboxImageName
	if raw, ok := create.Capabilities["toolbox"]; ok {
		var settings map[string]json.RawMessage
		if json.Unmarshal(raw, &settings) != nil {
			writeError(w, 400, errors.New("toolbox settings are invalid"))
			return
		}
		if s.agentSettings == nil {
			writeError(w, 500, errors.New("toolbox catalog is not configured"))
			return
		}
		images, _, err := s.agentSettings.GetHarnessToolImages(r.Context())
		if err != nil {
			writeError(w, 500, err)
			return
		}
		normalizeTemplateToolbox(&create, images)
	}
	if body.Shared {
		create.RestoreConfigFromID = ""
		create.RestoreConfigFrom = ""
	}
	createFields, err := json.Marshal(create)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(createFields, &fields); err != nil {
		writeError(w, 500, err)
		return
	}
	dropDefaultTemplateFields(fields, defaults)
	delete(fields, "name")
	raw, err := json.Marshal(fields)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	treq := templateRequest{Name: body.Name, Shared: body.Shared, Description: body.Description, Instance: raw}
	validatedBody, err := json.Marshal(treq)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	if _, ok := s.decodeTemplateRequest(w, httptest.NewRequest(http.MethodPost, "/api/templates", bytes.NewReader(validatedBody))); !ok {
		return
	}
	if !s.validateTemplateCreate(w, r, treq) {
		return
	}
	owner := instances.EffectiveOwner(identityFromContext(r.Context()).Subject)
	id, err := templateID()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	now := metav1.NewTime(time.Now().UTC())
	t := &v1alpha1.AgentTemplate{ObjectMeta: metav1.ObjectMeta{Name: "tpl-" + id, Namespace: s.definitionNS}, Spec: v1alpha1.AgentTemplateSpec{Name: body.Name, Owner: owner, Shared: body.Shared, Description: body.Description, Instance: runtimeJSON(raw), UpdatedBy: actor.From(r.Context()), UpdatedAt: &now}}
	if err := s.claimTemplateName(r.Context(), owner, body.Name, t.Name); err != nil {
		if apierrors.IsAlreadyExists(err) {
			writeError(w, 409, errors.New("template name is already in use by this owner"))
		} else {
			writeError(w, 500, err)
		}
		return
	}
	if err := s.templateClient.Create(r.Context(), t); err != nil {
		_ = s.templateClient.Delete(r.Context(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: templateNameClaim(owner, body.Name), Namespace: s.definitionNS}})
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 201, templateOut(*t))
}

func createRequestFromStored(spec instances.StoredSpec, defaults map[string]string) (instances.CreateRequest, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return instances.CreateRequest{}, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(b, &fields); err != nil {
		return instances.CreateRequest{}, err
	}
	for _, key := range []string{"name", "id", "namespace", "owner", "parentId", "template", "provisioning", "stopped", "workloadName", "taskRecords", "taskStatus", "taskOutput", "taskCompletedAt", "serverPassword", "ingressHost", "labels"} {
		delete(fields, key)
	}
	delete(fields, "restoredConfigFrom")
	for _, key := range []string{"sshCredentialName", "envCredentialNames", "dockerConfigCredentialNames", "fileCredentialNames"} {
		delete(fields, key)
	}
	if value, ok := fields["restoredConfigFromId"]; ok {
		fields["restoreConfigFromId"] = value
		delete(fields, "restoredConfigFromId")
	}
	allowed := map[string]bool{}
	typeOfCreate := reflect.TypeOf(instances.CreateRequest{})
	for i := 0; i < typeOfCreate.NumField(); i++ {
		name := strings.Split(typeOfCreate.Field(i).Tag.Get("json"), ",")[0]
		if name != "" && name != "-" {
			allowed[name] = true
		}
	}
	for key := range fields {
		if !allowed[key] {
			delete(fields, key)
		}
	}
	// The capabilities map is canonical. Older persisted specs may also
	// include legacy flat aliases that CreateRequest accepts for migration.
	for _, key := range []string{"codeServerEnabled", "browserEnabled", "browserHeadlessEnabled", "opencodeTerminalEnabled", "buildkitEnabled", "registryEnabled", "k8sSandboxEnabled", "k8sAwarenessEnabled", "terminalEnabled", "toolboxEnabled"} {
		delete(fields, key)
	}
	// Convert persisted capability surfaces to default hostnames and omit any
	// password fields. These values are never copied into a template.
	if raw, ok := fields["capabilities"]; ok {
		var caps map[string]json.RawMessage
		if json.Unmarshal(raw, &caps) == nil {
			for name, rawCap := range caps {
				var cap map[string]json.RawMessage
				if json.Unmarshal(rawCap, &cap) != nil || cap == nil {
					continue
				}
				for surfaceName, rawSurface := range cap {
					var surface map[string]json.RawMessage
					if json.Unmarshal(rawSurface, &surface) != nil || surface == nil {
						continue
					}
					delete(surface, "host")
					delete(surface, "password")
					cleanSurface, _ := json.Marshal(surface)
					cap[surfaceName] = cleanSurface
				}
				cleanCap, _ := json.Marshal(cap)
				caps[name] = cleanCap
			}
			clean, _ := json.Marshal(caps)
			fields["capabilities"] = clean
		}
	}
	b, err = json.Marshal(fields)
	if err != nil {
		return instances.CreateRequest{}, err
	}
	var req instances.CreateRequest
	if err = json.Unmarshal(b, &req); err != nil {
		return req, err
	}
	return req, nil
}

func dropDefaultTemplateFields(fields map[string]json.RawMessage, defaults map[string]string) {
	for key, raw := range fields {
		var value string
		if json.Unmarshal(raw, &value) != nil {
			continue
		}
		if value == "" || value == defaults[key] && defaults[key] != "" {
			delete(fields, key)
		}
	}
}

// usedByOrEmpty keeps "usedBy" an array in responses, never null.
func usedByOrEmpty(names []string) []string {
	if names == nil {
		return []string{}
	}
	return names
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
	if builtintemplates.IsBuiltIn(t) && !admin {
		writeError(w, 403, errors.New("editing built-in templates requires admin"))
		return
	}
	if !builtintemplates.IsBuiltIn(t) && ((!t.Spec.Shared && instances.EffectiveOwner(t.Spec.Owner) != instances.EffectiveOwner(identityFromContext(r.Context()).Subject)) || t.Spec.Shared && !admin) {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	req, ok := s.decodeTemplateRequest(w, r)
	if !ok {
		return
	}
	if builtintemplates.IsBuiltIn(t) && (req.Name != t.Spec.Name || req.Shared != t.Spec.Shared) {
		writeError(w, 400, errors.New("built-in template name and sharing are fixed"))
		return
	}
	if req.Shared != t.Spec.Shared && !admin {
		writeError(w, 403, errors.New("changing shared requires admin"))
		return
	}
	var previous instances.CreateRequest
	_ = json.Unmarshal(t.Spec.Instance.Raw, &previous)
	var proposedProxy instances.CreateRequest
	_ = json.Unmarshal(req.Instance, &proposedProxy)
	unchangedStoredProxy := previous.EgressProxy == nil && proposedProxy.EgressProxy == nil || previous.EgressProxy != nil && proposedProxy.EgressProxy != nil && *previous.EgressProxy == *proposedProxy.EgressProxy
	if !s.validateTemplateCreateWithStoredProxy(w, r, req, unchangedStoredProxy) {
		return
	}
	var referencingWebhooks v1alpha1.AgentWebhookList
	if err := s.templateClient.List(r.Context(), &referencingWebhooks, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var candidate instances.CreateRequest
	_ = json.Unmarshal(req.Instance, &candidate)
	for _, hook := range referencingWebhooks.Items {
		if hook.Spec.Target.Template == nil || hook.Spec.Target.Template.ID != strings.TrimPrefix(t.Name, "tpl-") {
			continue
		}
		if candidate.Mode != "task" || candidate.VolumeRetentionPolicy == "retain" || !templateParameterOpen(req.Parameters, "taskInstructions") || len(hook.Spec.Repositories) > 0 && !templateParameterOpen(req.Parameters, "repos") {
			writeError(w, http.StatusConflict, fmt.Errorf("template edit would make it unusable by webhook %q", hook.Spec.Name))
			return
		}
	}
	oldName := t.Spec.Name
	if !strings.EqualFold(strings.TrimSpace(oldName), strings.TrimSpace(req.Name)) {
		if err := s.claimTemplateName(r.Context(), t.Spec.Owner, req.Name, t.Name); err != nil {
			if apierrors.IsAlreadyExists(err) {
				writeError(w, http.StatusConflict, errors.New("template name is already in use by this owner"))
			} else {
				writeError(w, http.StatusInternalServerError, err)
			}
			return
		}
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
		if !strings.EqualFold(strings.TrimSpace(oldName), strings.TrimSpace(req.Name)) {
			_ = s.templateClient.Delete(r.Context(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: templateNameClaim(t.Spec.Owner, req.Name), Namespace: s.definitionNS}})
		}
		writeError(w, 500, err)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(oldName), strings.TrimSpace(req.Name)) {
		_ = s.templateClient.Delete(r.Context(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: templateNameClaim(t.Spec.Owner, oldName), Namespace: s.definitionNS}})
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
	if builtintemplates.IsBuiltIn(t) {
		writeError(w, 409, errors.New("built-in templates cannot be deleted; hide the template instead"))
		return
	}
	if (!t.Spec.Shared && instances.EffectiveOwner(t.Spec.Owner) != instances.EffectiveOwner(identityFromContext(r.Context()).Subject)) || t.Spec.Shared && !admin {
		writeError(w, 404, errors.New("template not found"))
		return
	}
	used, hidden, err := s.templateOrchestratorUsage(r, strings.TrimPrefix(t.Name, "tpl-"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(used) > 0 || hidden > 0 {
		writeError(w, http.StatusConflict, errors.New(templateDeleteConflictMessage(used, hidden)))
		return
	}
	var webhooks v1alpha1.AgentWebhookList
	if err := s.templateClient.List(r.Context(), &webhooks, client.InNamespace(s.definitionNS)); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	var names []string
	for _, hook := range webhooks.Items {
		if hook.Spec.Target.Template != nil && hook.Spec.Target.Template.ID == strings.TrimPrefix(t.Name, "tpl-") {
			names = append(names, hook.Spec.Name)
		}
	}
	if len(names) > 0 {
		sort.Strings(names)
		writeError(w, http.StatusConflict, fmt.Errorf("template is used by webhooks: %s", strings.Join(names, ", ")))
		return
	}
	if err := s.templateClient.Delete(r.Context(), t); err != nil {
		writeError(w, 500, err)
		return
	}
	_ = s.templateClient.Delete(r.Context(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: templateNameClaim(t.Spec.Owner, t.Spec.Name), Namespace: s.definitionNS}})
	w.WriteHeader(http.StatusNoContent)
}

func templateDeleteConflictMessage(visible []string, hidden int) string {
	if len(visible) == 0 {
		return fmt.Sprintf("template is allowed by %d orchestrator(s) you can't see", hidden)
	}
	message := "template is allowed by orchestrators: " + strings.Join(visible, ", ")
	if hidden > 0 {
		message += fmt.Sprintf(" and %d other agent(s)", hidden)
	}
	return message
}

func normalizeTemplateToolbox(create *instances.CreateRequest, images []instances.HarnessToolImage) {
	raw, ok := create.Capabilities["toolbox"]
	if !ok {
		return
	}
	var settings map[string]json.RawMessage
	if json.Unmarshal(raw, &settings) != nil || settings == nil {
		return
	}
	var match *instances.HarnessToolImage
	for _, image := range images {
		if create.FollowedToolboxImageID != "" && image.ID == create.FollowedToolboxImageID {
			match = &image
			break
		}
	}
	if match == nil {
		for _, image := range images {
			if create.FollowedToolboxImageName != "" && image.Name == create.FollowedToolboxImageName {
				match = &image
				break
			}
		}
	}
	for _, image := range images {
		if match != nil {
			break
		}
		if image.Repository == create.ToolsImageRepository && image.Tag == create.ToolsImageTag || create.ToolsImageRepository == "" && create.ToolsImageTag == "" && image.IsDefault {
			match = &image
			break
		}
	}
	if match == nil {
		return
	}
	if match.IsDefault {
		delete(settings, "image")
	} else {
		settings["image"], _ = json.Marshal(match.Name)
	}
	create.ToolsImageRepository, create.ToolsImageTag = "", ""
	create.Capabilities["toolbox"], _ = json.Marshal(settings)
}

func (s *Server) handleResetTemplate(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	if roleFromContext(r.Context()) != "admin" {
		writeError(w, 403, errors.New("resetting built-in templates requires admin"))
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
	if !builtintemplates.IsBuiltIn(t) {
		writeError(w, 400, errors.New("only built-in templates can be reset"))
		return
	}
	spec, baseline, ok := builtintemplates.ResetTemplateSpec(strings.TrimPrefix(t.Name, "tpl-builtin-"))
	if !ok {
		writeError(w, 404, errors.New("built-in template seed not found"))
		return
	}
	t.Spec = spec
	if t.Annotations == nil {
		t.Annotations = map[string]string{}
	}
	t.Annotations[crdseed.SeededSpecHashAnnotation] = baseline
	t.Annotations[crdseed.SeededSpecHashSourceAnnotation] = "live"
	now := metav1.NewTime(time.Now().UTC())
	t.Spec.UpdatedAt = &now
	t.Spec.UpdatedBy = actor.From(r.Context())
	if err := s.templateClient.Update(r.Context(), t); err != nil {
		writeError(w, 500, err)
		return
	}
	t.Status.NewerBuiltInAvailable = false
	if err := s.templateClient.Status().Update(r.Context(), t); err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, templateOut(*t))
}

func (s *Server) handleSetTemplateHidden(w http.ResponseWriter, r *http.Request) {
	if !s.templateClientOrFail(w) {
		return
	}
	if roleFromContext(r.Context()) != "admin" {
		writeError(w, 403, errors.New("changing built-in visibility requires admin"))
		return
	}
	var body struct {
		Hidden *bool `json:"hidden"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		writeError(w, 400, err)
		return
	}
	if body.Hidden == nil {
		writeError(w, http.StatusBadRequest, errors.New("hidden is required"))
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
	if !builtintemplates.IsBuiltIn(t) {
		writeError(w, 400, errors.New("visibility can only be changed for built-in templates"))
		return
	}
	if *body.Hidden {
		used, hidden, err := s.templateOrchestratorUsage(r, strings.TrimPrefix(t.Name, "tpl-"))
		if err != nil {
			writeError(w, 500, err)
			return
		}
		if len(used) > 0 || hidden > 0 {
			writeError(w, 409, errors.New(templateDeleteConflictMessage(used, hidden)))
			return
		}
	}
	if t.Annotations == nil {
		t.Annotations = map[string]string{}
	}
	if *body.Hidden {
		t.Annotations[builtintemplates.HiddenAnnotation] = "true"
	} else {
		delete(t.Annotations, builtintemplates.HiddenAnnotation)
	}
	if err := s.templateClient.Update(r.Context(), t); err != nil {
		writeError(w, 500, err)
		return
	}
	item := templateOut(*t)
	item.UsedBy = s.templateOrchestrators(r, strings.TrimPrefix(t.Name, "tpl-"))
	writeJSON(w, 200, item)
}
