// Package instances (extension renderer for AgentCapability CRs, issue #325).
package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityrender"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/podadditions"
	apiMeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// instanceTimezone is the agent's timezone as extension templates see it
// (.instance.timezone). It matches the agenthive-instance chart's own
// `timezone` default (values.yaml), which code-server's TZ used before #325;
// AgentHive doesn't set a per-agent timezone yet.
const instanceTimezone = "UTC"

// ExtensionRenderer builds podadditions.Addition objects for each
// attached extension capability in spec.Capabilities that has an
// AgentCapability CR.
type ExtensionRenderer struct {
	capClient    client.Client
	capNamespace string
}

// NewExtensionRenderer creates a new ExtensionRenderer.
func NewExtensionRenderer(c client.Client, namespace string) *ExtensionRenderer {
	return &ExtensionRenderer{capClient: c, capNamespace: namespace}
}

// isHardcodedCatalogID returns true if id is a built-in catalog entry
// built-in catalog entries that do not have a corresponding AgentCapability CR.
func isHardcodedCatalogID(id string) bool {
	switch id {
	case "toolbox", "terminal", "browser", "browser-headless", "buildkit", "agenthive-access", "chat", "agenthive-docs":
		return true
	}
	return false
}

// BuildAdditions builds the list of podadditions.Addition for all
// attached extension capabilities in the given spec. Returns the
// additions, a map of capability ID to skill content (for the skills
// map), and any validation errors (missing or invalid capabilities).
// When errors are returned, the additions are still returned for
// capabilities that rendered successfully.
// routingSettings provides the fleet-wide routing configuration for
// surface rendering (Ingress vs HTTPRoute, labels, annotations).
func (r *ExtensionRenderer) BuildAdditions(ctx context.Context, spec StoredSpec, fleetValues map[string]map[string]interface{}, secrets map[string]map[string]string, routingSettings RoutingSettings) ([]podadditions.Addition, map[string]string, []string) {
	if r.capClient == nil || spec.Capabilities == nil {
		return nil, nil, nil
	}

	// Sort capability IDs for deterministic output.
	ids := make([]string, 0, len(spec.Capabilities))
	for id := range spec.Capabilities {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var additions []podadditions.Addition
	skills := make(map[string]string)
	var errors []string

	for _, id := range ids {
		capRaw := spec.Capabilities[id]
		// Skip if explicitly disabled.
		if capRaw == nil || string(capRaw) == "null" {
			continue
		}

		// Skip hard-coded catalog entries; they are handled by the
		// registered Capability implementations, not AgentCapability CRs.
		if isHardcodedCatalogID(id) {
			continue
		}

		cap, err := r.getCapability(ctx, id)
		if err != nil {
			errors = append(errors, fmt.Sprintf("capability %s is invalid: %v", id, err))
			continue
		}

		if !isCapabilityValid(cap) {
			cond := apiMeta.FindStatusCondition(cap.Status.Conditions, "Valid")
			reason := "unknown"
			if cond != nil {
				reason = cond.Message
			}
			errors = append(errors, fmt.Sprintf("capability %s is invalid: %s", id, reason))
			continue
		}

		// Build fleet values for this capability.
		fv := make(map[string]interface{})
		if fleetValues[id] != nil {
			fv = fleetValues[id]
		}
		// Deep-merge defaults from the capability schema (stored wins).
		for _, s := range cap.Spec.FleetSettings {
			def := parseFleetDefault(s.Default.Raw)
			if def == nil {
				continue
			}
			fv = deepMergeFleetKey(fv, s.Key, def)
		}

		// Build instance settings.
		instanceSettings := make(map[string]interface{})
		if len(capRaw) > 0 && string(capRaw) != "null" {
			_ = json.Unmarshal(capRaw, &instanceSettings)
		}

		inheritAgentContainer := id == "code-server" && instanceSettings["inheritAgentConfig"] == true
		if instanceSettings["inheritAgentConfig"] == true {
			if spec.AgentType != AgentClaude && spec.AgentType != AgentCodex && string(spec.AgentType) != "pi" && string(spec.AgentType) != "opencode" {
				errors = append(errors, "agent configuration inheritance is supported only for Claude Code, Codex, pi and opencode")
				continue
			}
			builtIn := capabilityseeds.BuiltInSpec("code-server")
			if id != "code-server" || builtIn == nil {
				errors = append(errors, "only the built-in code-server capability can inherit agent configuration")
				continue
			}
			liveHash, hashErr := capabilityseeds.SpecHash(cap.Spec)
			builtInHash, builtInErr := capabilityseeds.SpecHash(*builtIn)
			if hashErr != nil || builtInErr != nil || liveHash != builtInHash {
				errors = append(errors, "the code-server definition was modified; restore the built-in definition to use the agent's configuration in the IDE")
				continue
			}
		}

		// Build surface contexts from instance settings and surface passwords.
		surfaceContexts := buildSurfaceContexts(cap, instanceSettings, secrets[id])

		// Build secrets map.
		secretMap := make(map[string]string)
		if secrets[id] != nil {
			secretMap = secrets[id]
		}

		// Render the agent block.
		capNS := ""
		if cap.Spec.ShortName != "" {
			capNS = capabilityNamespaceName(spec.Namespace, cap.Spec.ShortName)
		}
		result, err := capabilityrender.RenderAgentBlock(
			cap,
			id,
			spec.Namespace,
			spec.Name,
			string(spec.AgentType),
			spec.Mode,
			instanceTimezone, // .instance.timezone: the same value the chart uses
			instanceSettings,
			fv,
			secretMap,
			surfaceContexts,
			capNS,
			spec.StorageClassName,
		)
		if err != nil {
			errors = append(errors, fmt.Sprintf("capability %s is invalid: render error: %v", id, err))
			continue
		}
		// The code-server data volume is part of the instance's restorable
		// volume set. Use the same claim-name override as the base volumes so
		// rollback can switch it atomically with the other claims.
		if id == "code-server" {
			claimName := volumeClaimName(spec, "code-server-data")
			for i := range result.Volumes {
				if result.Volumes[i].Name == id+"-data" && result.Volumes[i].PersistentVolumeClaim != nil {
					result.Volumes[i].PersistentVolumeClaim.ClaimName = claimName
				}
			}
			for i := range result.VolumeClaims {
				if result.VolumeClaims[i].Name == spec.Namespace+"-"+id+"-data" {
					result.VolumeClaims[i].Name = claimName
				}
			}
		}

		if result == nil {
			// No agent block, but may have a skill.
			if cap.Spec.Skill != nil {
				skills[cap.Spec.Skill.Name] = cap.Spec.Skill.Content
			}
			continue
		}

		// Convert to podadditions.Addition.
		objects := result.Objects

		// Build surface objects (Service + Ingress/HTTPRoute).
		surfaceObjects, err := buildSurfaceObjectsForCap(cap, id, spec.Namespace, instanceSettings, routingSettings, spec.workloadName())
		if err != nil {
			errors = append(errors, fmt.Sprintf("capability %s is invalid: surface error: %v", id, err))
			continue
		}
		objects = append(objects, surfaceObjects...)

		add := podadditions.Addition{
			Name: id,
			PodAdditions: podadditions.PodAdditions{
				Env:                      result.Env,
				InitContainers:           result.InitContainers,
				Sidecars:                 result.Sidecars,
				Volumes:                  result.Volumes,
				VolumeClaims:             result.VolumeClaims,
				AgentMounts:              result.AgentMounts,
				Objects:                  objects,
				AgentServiceAccountToken: cap.Spec.Agent.ServiceAccountToken,
				InheritAgentContainer:    inheritAgentContainer,
				StageOpencodeForIDE:      inheritAgentContainer && string(spec.AgentType) == "opencode",
				ManagedSecrets:           managedSecretsFor(id, spec.Namespace),
			},
		}
		additions = append(additions, add)

		// Add skill if present.
		if cap.Spec.Skill != nil {
			skills[cap.Spec.Skill.Name] = cap.Spec.Skill.Content
		}
	}

	return additions, skills, errors
}

// ValidateCapabilities checks that all attached extension capabilities
// exist and are valid. Returns a list of errors, or nil if all are valid.
// This is called during the apply step; when errors are returned, the
// apply fails but the agent keeps running as-is.
func (r *ExtensionRenderer) ValidateCapabilities(ctx context.Context, spec StoredSpec) []string {
	if r.capClient == nil || spec.Capabilities == nil {
		return nil
	}

	var errors []string
	for id := range spec.Capabilities {
		capRaw := spec.Capabilities[id]
		if capRaw == nil || string(capRaw) == "null" {
			continue
		}

		// Skip hard-coded catalog entries.
		if isHardcodedCatalogID(id) {
			continue
		}

		cap, err := r.getCapability(ctx, id)
		if err != nil {
			errors = append(errors, fmt.Sprintf("capability %s is invalid: %v", id, err))
			continue
		}

		if !isCapabilityValid(cap) {
			cond := apiMeta.FindStatusCondition(cap.Status.Conditions, "Valid")
			reason := "unknown"
			if cond != nil {
				reason = cond.Message
			}
			errors = append(errors, fmt.Sprintf("capability %s is invalid: %s", id, reason))
		}
	}
	return errors
}

func (r *ExtensionRenderer) getCapability(ctx context.Context, id string) (*v1alpha1.AgentCapability, error) {
	var cap v1alpha1.AgentCapability
	if err := r.capClient.Get(ctx, client.ObjectKey{Namespace: r.capNamespace, Name: id}, &cap); err != nil {
		return nil, fmt.Errorf("not found: %w", err)
	}
	return &cap, nil
}

// GetCapabilityCR returns the AgentCapability CR by ID. Exported for
// fingerprint computation.
func (r *ExtensionRenderer) GetCapabilityCR(ctx context.Context, id string) (*v1alpha1.AgentCapability, error) {
	return r.getCapability(ctx, id)
}

func capabilityTemplateData(spec StoredSpec, capID, capabilityNamespace string, settings, fleet map[string]interface{}) map[string]interface{} {
	return capabilityTemplateDataWithScheduling(spec, capID, capabilityNamespace, settings, fleet, nil, nil)
}

// capabilityTemplateDataWithScheduling adds effective nodeSelector/tolerations
// to the capability template data (issue #793).
func capabilityTemplateDataWithScheduling(spec StoredSpec, capID, capabilityNamespace string, settings, fleet map[string]interface{}, nodeSelector map[string]string, tolerations []Toleration) map[string]interface{} {
	// Capability templates use lower-camel-case map fields (for example
	// .key), while Go structs expose exported field names to the template
	// engine. Round-trip through JSON to provide the same shape as the API.
	var templateTolerations []map[string]interface{}
	if len(tolerations) > 0 {
		data, _ := json.Marshal(tolerations)
		_ = json.Unmarshal(data, &templateTolerations)
	}
	return map[string]interface{}{
		"instance": map[string]interface{}{
			"id":        spec.ID,
			"name":      spec.Name,
			"agentType": string(spec.AgentType),
			"mode":      spec.Mode,
			"timezone":  instanceTimezone,
		},
		"release":        spec.Namespace,
		"agentNamespace": spec.Namespace,
		"namespace":      capabilityNamespace,
		"settings":       settings,
		"fleet":          fleet,
		"secrets":        map[string]string{},
		"surfaces":       map[string]interface{}{},
		"nodeSelector":   nodeSelector,
		"tolerations":    templateTolerations,
	}
}

func isCapabilityValid(cap *v1alpha1.AgentCapability) bool {
	condition := apiMeta.FindStatusCondition(cap.Status.Conditions, "Valid")
	return condition != nil && condition.Status == metav1.ConditionTrue
}

func buildSurfaceContexts(cap *v1alpha1.AgentCapability, settings map[string]interface{}, secretMap map[string]string) map[string]capabilityrender.SurfaceContext {
	if cap.Spec.Agent == nil {
		return nil
	}
	ctxs := make(map[string]capabilityrender.SurfaceContext)
	for _, s := range cap.Spec.Agent.Surfaces {
		host := ""
		url := ""
		auth := "password"
		host, _ = getSurfaceHost(settings, s.Key)
		if sv, ok := settings[s.Key]; ok {
			if sm, ok := sv.(map[string]interface{}); ok {
				url = stringVal(sm["url"])
				external, _ := sm["external"].(bool)
				if surfaceAuth := getSurfaceAuth(settings, s.Key); external && surfaceAuth == "agenthive" && s.SignIn != nil && s.SignIn.Method == "basic" {
					auth = "agenthive"
				}
			}
		}
		// .surfaces.<key>.url is the surface's external URL, so a
		// definition can hand it to the agent (e.g. web-share's
		// AGENTHIVE_SHARE_URL). Empty while the surface isn't exposed.
		if url == "" && host != "" {
			url = "https://" + host
		}
		// Password comes from the extension Secret (surface-<key>-password),
		// not from the stored settings (passwords are write-only). Pass the
		// raw template placeholder so the renderer can detect it as a secret
		// reference and emit a secretKeyRef instead of an inline value.
		password := ""
		if secretMap != nil && secretMap["surface-"+s.Key+"-password"] != "" {
			password = fmt.Sprintf("{{ .surfaces.%s.password }}", s.Key)
		}
		ctxs[s.Key] = capabilityrender.SurfaceContext{
			Host:     host,
			URL:      url,
			Auth:     auth,
			Password: password,
		}
	}
	return ctxs
}

func stringVal(v interface{}) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

// buildSurfaceObjectsForCap generates Service + Ingress/HTTPRoute objects
// for each surface in an extension's AgentCapability.
func buildSurfaceObjectsForCap(
	cap *v1alpha1.AgentCapability,
	capID string,
	namespace string,
	settings map[string]interface{},
	rs RoutingSettings,
	workloadName string,
) ([]*unstructured.Unstructured, error) {
	return BuildSurfaceObjects(cap, capID, namespace, settings, rs.Type, buildParentRefs(rs), rs.IngressClassName, buildLabels(rs), buildAnnotations(rs), map[string]string{"app": workloadName})
}

func buildParentRefs(rs RoutingSettings) []interface{} {
	var refs []interface{}
	for _, ref := range rs.ParentRefs {
		m := map[string]interface{}{"name": ref.Name}
		if ref.Namespace != "" {
			m["namespace"] = ref.Namespace
		}
		if ref.SectionName != "" {
			m["sectionName"] = ref.SectionName
		}
		refs = append(refs, m)
	}
	return refs
}

func buildLabels(rs RoutingSettings) map[string]interface{} {
	if len(rs.Labels) == 0 {
		return nil
	}
	m := make(map[string]interface{})
	for _, e := range rs.Labels {
		m[e.Key] = e.Value
	}
	return m
}

func buildAnnotations(rs RoutingSettings) map[string]interface{} {
	if len(rs.Annotations) == 0 {
		return nil
	}
	m := make(map[string]interface{})
	for _, e := range rs.Annotations {
		m[e.Key] = e.Value
	}
	return m
}

// CapabilityUpdateRequest is the body for PUT /api/capabilities/{id}.
type CapabilityUpdateRequest struct {
	Spec *v1alpha1.AgentCapabilitySpec `json:"spec,omitempty"`
}

// CapabilityValidateRequest is the body for POST /api/capabilities/{id}/validate.
type CapabilityValidateRequest struct {
	// Spec is the spec to validate (optional; if omitted, validates the current CR).
	Spec *v1alpha1.AgentCapabilitySpec `json:"spec,omitempty"`
}

// CapabilityValidateResult is the response for POST /api/capabilities/{id}/validate.
type CapabilityValidateResult struct {
	Valid  bool     `json:"valid"`
	Errors []string `json:"errors,omitempty"`
}

// CapabilityValidationError is a validation error for capability updates.
type CapabilityValidationError struct {
	Reason  string
	Message string
}

func (e *CapabilityValidationError) Error() string {
	return e.Reason + ": " + e.Message
}

// managedSecretsFor lists the Secrets AgentHive writes for an extension
// outside the Helm release, which the extension's containers may reference.
func managedSecretsFor(capID, namespace string) []string {
	return []string{extensionSecretName(namespace, capID)}
}
