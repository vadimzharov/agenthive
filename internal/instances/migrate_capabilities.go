package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"reflect"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// capabilityLegacyFields are the deprecated top-level capability fields.
// Keep the typed CRD fields during this transition so old records decode.
var capabilityLegacyFields = []string{
	"browserEnabled", "browserHeadlessEnabled", "browserHost", "buildkitEnabled",
	"codeServerEnabled", "codeServerHost", "dockerConfigCredentialIds",
	"k8sAwarenessEnabled", "k8sSandboxEnabled", "opencodeTerminalEnabled",
	"opencodeTerminalHost", "registryEnabled",
}

// MigrateCapabilitiesMap preserves the effective capabilities seen by the
// current reader, writes them to spec.capabilities, and removes legacy aliases.
// A non-nil capabilities map already overrides flat fields; those ignored
// values are intentionally dropped rather than re-enabled.
func (s *Store) MigrateCapabilitiesMap(ctx context.Context) error {
	list, err := s.crs().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("listing instances for capabilities migration: %w", err)
	}
	var migrated int
	for i := range list.Items {
		name := list.Items[i].GetName()
		for attempt := 0; attempt < 5; attempt++ {
			current, getErr := s.crs().Get(ctx, name, metav1.GetOptions{})
			if getErr != nil {
				return fmt.Errorf("reading instance %q for capabilities migration: %w", name, getErr)
			}
			cr, decodeErr := fromUnstructured(current)
			if decodeErr != nil {
				return fmt.Errorf("decoding instance %q for capabilities migration: %w", name, decodeErr)
			}
			before := crToSpec(cr)
			wasSync := !cr.Status.Provisioning && cr.Generation == cr.Status.ObservedGeneration &&
				cr.Annotations[requestAnnotation] == cr.Status.ObservedRequest && cr.Status.ReconcileError == ""
			capMap := cloneCapabilityMap(before.Capabilities)
			if capMap == nil {
				capMap = map[string]json.RawMessage{}
			}
			present := make([]string, 0, len(capabilityLegacyFields))
			specMap, _, _ := unstructured.NestedMap(current.Object, "spec")
			hasLegacy := false
			for _, field := range capabilityLegacyFields {
				if _, ok := specMap[field]; ok {
					hasLegacy = true
					present = append(present, field)
				}
			}
			if !hasLegacy && cr.Spec.Capabilities != nil {
				break
			}
			if cr.Spec.Capabilities != nil && hasLegacy {
				log.Printf("store: instance %q dropping ignored legacy capability fields: %v", cr.Spec.Name, present)
			}
			// Validate the exact planned transformation before persisting it. This
			// catches conversion or normalization changes without risking a partial
			// write to the live object.
			planned := current.DeepCopy()
			if err := unstructured.SetNestedMap(planned.Object, rawCapabilitiesMap(capMap), "spec", "capabilities"); err != nil {
				return fmt.Errorf("preparing capabilities for %q: %w", name, err)
			}
			plannedSpec, _, _ := unstructured.NestedMap(planned.Object, "spec")
			for _, field := range present {
				delete(plannedSpec, field)
			}
			if err := unstructured.SetNestedMap(planned.Object, plannedSpec, "spec"); err != nil {
				return fmt.Errorf("preparing legacy-field removal for %q: %w", name, err)
			}
			plannedCR, decodeErr := fromUnstructured(planned)
			if decodeErr != nil {
				return fmt.Errorf("decoding planned migration for %q: %w", name, decodeErr)
			}
			if !sameEffectiveCapabilities(before, crToSpec(plannedCR)) {
				return fmt.Errorf("verifying planned migration for %q: effective capability settings changed", name)
			}

			ops := []map[string]any{}
			if current.GetResourceVersion() != "" {
				ops = append(ops, map[string]any{"op": "test", "path": "/metadata/resourceVersion", "value": current.GetResourceVersion()})
			}
			capValue, marshalErr := json.Marshal(capMap)
			if marshalErr != nil {
				return fmt.Errorf("marshalling capabilities for %q: %w", name, marshalErr)
			}
			capOp := "add"
			if cr.Spec.Capabilities != nil {
				capOp = "replace"
			}
			ops = append(ops, map[string]any{"op": capOp, "path": "/spec/capabilities", "value": json.RawMessage(capValue)})
			for _, field := range present {
				ops = append(ops, map[string]any{"op": "remove", "path": "/spec/" + field})
			}
			patch, marshalErr := json.Marshal(ops)
			if marshalErr != nil {
				return fmt.Errorf("marshalling migration patch for %q: %w", name, marshalErr)
			}
			updated, patchErr := s.crs().Patch(ctx, name, types.JSONPatchType, patch, metav1.PatchOptions{})
			if patchErr != nil {
				if attempt < 4 {
					continue
				}
				return fmt.Errorf("patching capabilities for %q after retries: %w", name, patchErr)
			}
			verified, verifyErr := s.crs().Get(ctx, name, metav1.GetOptions{})
			if verifyErr != nil {
				return fmt.Errorf("verifying migrated instance %q: %w", name, verifyErr)
			}
			afterCR, decodeErr := fromUnstructured(verified)
			if decodeErr != nil {
				return fmt.Errorf("decoding migrated instance %q: %w", name, decodeErr)
			}
			after := crToSpec(afterCR)
			if !sameEffectiveCapabilities(before, after) {
				return fmt.Errorf("verifying migrated instance %q: effective capability settings changed", name)
			}
			if wasSync {
				if err := s.UpdateStatus(ctx, name, func(st *v1alpha1.AgentInstanceStatus) {
					st.ObservedGeneration = updated.GetGeneration()
				}); err != nil {
					return fmt.Errorf("updating observed generation for migrated instance %q: %w", name, err)
				}
			}
			postSpec, _, _ := unstructured.NestedMap(verified.Object, "spec")
			for _, field := range capabilityLegacyFields {
				if _, ok := postSpec[field]; ok {
					return fmt.Errorf("verifying migrated instance %q: legacy field %q remains", name, field)
				}
			}
			migrated++
			break
		}
	}
	log.Printf("store: capabilities migration complete: %d instances scanned, %d migrated", len(list.Items), migrated)
	return nil
}

func capabilityMapsEqual(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		var av, bv any
		if json.Unmarshal(value, &av) != nil || json.Unmarshal(b[key], &bv) != nil || !reflect.DeepEqual(av, bv) {
			return false
		}
	}
	return true
}

func cloneCapabilityMap(in map[string]json.RawMessage) map[string]json.RawMessage {
	if in == nil {
		return map[string]json.RawMessage{}
	}
	out := make(map[string]json.RawMessage, len(in))
	for key, value := range in {
		out[key] = append(json.RawMessage(nil), value...)
	}
	return out
}

func rawCapabilitiesMap(in map[string]json.RawMessage) map[string]any {
	encoded, _ := json.Marshal(in)
	var out map[string]any
	_ = json.Unmarshal(encoded, &out)
	return out
}

func sameEffectiveCapabilities(a, b StoredSpec) bool {
	return capabilityMapsEqual(a.Capabilities, b.Capabilities) &&
		a.OpencodeTerminalHost == b.OpencodeTerminalHost && a.BrowserHost == b.BrowserHost &&
		a.CodeServerHost == b.CodeServerHost &&
		reflect.DeepEqual(a.DockerConfigCredentialIDs, b.DockerConfigCredentialIDs) &&
		a.IngressHost == b.IngressHost && a.BrowserEnabled == b.BrowserEnabled &&
		a.BrowserHeadlessEnabled == b.BrowserHeadlessEnabled &&
		a.CodeServerEnabled == b.CodeServerEnabled && a.OpencodeTerminalEnabled == b.OpencodeTerminalEnabled &&
		a.BuildkitEnabled == b.BuildkitEnabled && a.RegistryEnabled == b.RegistryEnabled &&
		a.K8sSandboxEnabled == b.K8sSandboxEnabled && a.K8sAwarenessEnabled == b.K8sAwarenessEnabled
}
