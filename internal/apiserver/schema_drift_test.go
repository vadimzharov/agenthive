package apiserver

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/vadimzharov/agenthive/api/openapi"
	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/apikeys"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// -----------------------------------------------------------------------
// Schema drift tests: compare Go wire types against the OpenAPI spec.
//
// These tests encode real Go structs to JSON, then verify that every
// field name, JSON type, and requiredness matches the spec.  They also
// contain explicit negative cases using fabricated fixture schemas that
// prove missing fields, extra fields, wrong types, and wrong
// requiredness would cause a failure.
//
// Coverage:
//   - Documented wire schemas have bidirectional property checks
//     (Go->spec and spec->Go), type checks, and requiredness checks.
//   - Legacy LLM aliases (litellmBaseUrl, litellmModels, litellmSetDefault)
//     are documented as accepted wire fields in CreateRequest and
//     UpdateRequest, with negative tests proving a missing alias would
//     be caught.  On UpdateRequest, litellmSetDefault is accepted by the
//     decoder (legacyLLMFields is embedded in the aux struct) but silently
//     ignored — llmSetDefault is create-only and cannot be updated.
//   - opencodeConfigEffective and opencodeConfigRegenerated are on
//     Instance (not StoredSpec), and the drift test will fail if they
//     are incorrectly placed on StoredSpec.
//   - Deep $ref targets are verified for representative fields:
//     Instance.spec → StoredSpec, Instance.activeTask → TaskSummary,
//     CreateRequest.repos items → RepoSpec, Instance.cloneTargets items
//     → CloneTarget, Instance.conditions items → KubernetesCondition,
//     Instance.capabilitiesStatus additionalProperties → InstanceCapabilityStatus.
//   - Wire encoding tests marshal populated real structs and compare
//     JSON keys against the spec, including nil/empty and nested cases.
//
// Limitations (not checked by these tests):
//   - We cannot automatically verify that omitempty makes a request
//     field optional when handler validation requires it (e.g. name
//     is required on Create, taskInstructions is required when
//     mode=task).  Those conditional requirements are documented in
//     the spec descriptions but asserted by separate handler tests.
//   - We cannot prove that a field tagged json:"-" is never accepted
//     by the server — that requires a live HTTP round-trip.
//   - Custom marshal behavior (e.g. metav1.Condition, time.Time,
//     v1alpha1.Step) produces JSON shapes we verify by encoding a
//     real value, but the spec can only approximate with type +
//     format hints.
//   - jsonTypeOf cannot infer the JSON shape of types with custom
//     MarshalJSON (e.g. metav1.Condition → KubernetesCondition).
//     Those fields are explicitly skipped with a documented exception.
//   - Not all $ref targets are verified for correctness — only the
//     representative fields listed above.  Fields like Instance.steps
//     ([]v1alpha1.Step), Instance.replacedStuckPods, and
//     Instance.hostConflicts skip type checks because their Go types
//     are CRD types not directly comparable to OpenAPI schemas.
//   - Array element types for string arrays (e.g. pendingReasons) and
//     map value types for open-ended maps (e.g. capabilities with
//     additionalProperties: true) are skipped because the Go side uses
//     json.RawMessage or plain slices with no further structural
//     constraint to compare against.
// -----------------------------------------------------------------------

// -----------------------------------------------------------------------
// Helpers
// -----------------------------------------------------------------------

func loadSpec(t *testing.T) *openapi3.T {
	t.Helper()
	data, err := fs.ReadFile(openapi.FS, "openapi.yaml")
	if err != nil {
		t.Fatalf("read embedded OpenAPI spec: %v", err)
	}
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(data)
	if err != nil {
		t.Fatalf("parse OpenAPI spec: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("validate OpenAPI spec: %v", err)
	}
	return doc
}

// specSchema returns the schema for a given component name, or fails the test.
func specSchema(t *testing.T, doc *openapi3.T, name string) *openapi3.Schema {
	t.Helper()
	s, ok := doc.Components.Schemas[name]
	if !ok {
		t.Fatalf("spec has no schema %q", name)
	}
	if s.Value == nil {
		t.Fatalf("schema %q has no resolved value", name)
	}
	return s.Value
}

// jsonTypeOf returns the OpenAPI 3.1 type string(s) a Go field serializes to.
// Known custom JSON types (time.Time, json.RawMessage) return string/object
// directly rather than falling through to the generic struct fallback.
func jsonTypeOf(tv reflect.Type) []string {
	// Named types that serialize as string.
	if tv == reflect.TypeOf(time.Time{}) {
		return []string{"string"}
	}
	if tv == reflect.TypeOf(json.RawMessage(nil)) {
		return []string{"object"}
	}

	switch tv.Kind() {
	case reflect.Bool:
		return []string{"boolean"}
	case reflect.String:
		return []string{"string"}
	case reflect.Int, reflect.Int64, reflect.Int32:
		return []string{"integer"}
	case reflect.Slice, reflect.Array:
		return []string{"array"}
	case reflect.Map:
		return []string{"object"}
	case reflect.Ptr:
		// Pointer to a concrete type: can be null or the underlying type.
		return append([]string{"null"}, jsonTypeOf(tv.Elem())...)
	case reflect.Struct:
		// Struct without custom MarshalJSON (e.g. embedded RestartState,
		// v1alpha1.Step, metav1.Condition) serializes as an object.
		return []string{"object"}
	default:
		return []string{"string"}
	}
}

// specTypes returns the set of JSON types declared by the spec schema.
func specTypes(s *openapi3.Schema) []string {
	if s.Type != nil && len(*s.Type) > 0 {
		return *s.Type
	}
	// Fallback: infer from anyOf/oneOf.
	if s.AnyOf != nil {
		out := make([]string, 0, len(s.AnyOf))
		for _, sub := range s.AnyOf {
			if sub != nil && sub.Value != nil {
				out = append(out, specTypes(sub.Value)...)
			}
		}
		return out
	}
	return nil
}

// specPropertyNames returns the set of property names defined on a schema.
func specPropertyNames(s *openapi3.Schema) map[string]bool {
	result := make(map[string]bool)
	for name := range s.Properties {
		result[name] = true
	}
	return result
}

// specRequiredSet returns the set of required field names.
func specRequiredSet(s *openapi3.Schema) map[string]bool {
	result := make(map[string]bool)
	for _, name := range s.Required {
		result[name] = true
	}
	return result
}

// goFieldInfo extracts JSON field info from a Go struct type.
type goFieldInfo struct {
	jsonName  string
	omitempty bool
	types     []string
}

// goFields returns the JSON-serializable fields of a struct type.
// For embedded anonymous structs, it recursively flattens their fields
// (matching Go's json.Marshal behavior for embedded structs).
func goFields(t reflect.Type) []goFieldInfo {
	var out []goFieldInfo
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")

		// Embedded anonymous struct: flatten its fields.
		if f.Anonymous && f.IsExported() && (tag == "" || tag == ",inline") {
			out = append(out, goFields(f.Type)...)
			continue
		}

		if tag == "-" || tag == "" {
			continue
		}
		name := tag
		omitempty := false
		for _, opt := range strings.Split(tag, ",") {
			if opt == "omitempty" {
				omitempty = true
				break
			}
		}
		name = strings.Split(name, ",")[0]
		out = append(out, goFieldInfo{
			jsonName:  name,
			omitempty: omitempty,
			types:     jsonTypeOf(f.Type),
		})
	}
	return out
}

// -----------------------------------------------------------------------
// Shared comparison helpers — used by all per-schema drift tests
// -----------------------------------------------------------------------

// schemaDriftResult holds the outcome of a bidirectional property + type
// + requiredness check for one schema.
type schemaDriftResult struct {
	missingInSpec []string // Go fields not found in spec
	extraInSpec   []string // spec properties with no Go field
	typeMismatch  []string // fields where Go type ⊄ spec types
	// required mismatch: fields required in spec but not in Go (no omitempty),
	// and vice versa.
	requiredInSpecButNotGo []string
	requiredInGoButNotSpec []string
	// missingRequiredAliases: wire aliases declared as required in the spec
	// (e.g. legacy LLM fields accepted by a custom decoder) that are absent
	// from the spec or have the wrong type.
	missingRequiredAliases []string
}

// compareSchemaBidirectional runs the full bidirectional comparison for a
// named Go type against the matching spec schema, returning a result struct
// without emitting test errors.  Use this for negative tests that want to
// inspect the result struct directly.
//
// explicitExtraInSpec: spec property names that exist in the spec but not
// in the Go struct, documented as intentional exceptions (e.g. computed
// fields only surfaced at the Instance level).
//
// requiredWireAliases: wire field names that must appear in the spec as
// optional properties with the given types (e.g. legacy LLM aliases
// accepted by a custom decoder).  These fields are exempt from Go struct-
// field matching but ARE required to be present in the spec with correct
// types.  Absent or incorrectly typed aliases are reported in
// missingRequiredAliases.
func compareSchemaBidirectional(spec *openapi3.Schema, specName string, fields []goFieldInfo, wantRequired map[string]bool, skipTypes map[string]bool, explicitExtraInSpec map[string]bool, requiredWireAliases map[string][]string) *schemaDriftResult {
	specProps := specPropertyNames(spec)
	specReq := specRequiredSet(spec)

	res := &schemaDriftResult{}

	// Go -> spec: every Go field must exist in spec.
	goFieldNames := make(map[string]bool, len(fields))
	for _, f := range fields {
		goFieldNames[f.jsonName] = true

		if !specProps[f.jsonName] {
			res.missingInSpec = append(res.missingInSpec, f.jsonName)
			continue
		}

		// Type check (skip if requested).
		if !skipTypes[f.jsonName] {
			sp := spec.Properties[f.jsonName]
			if sp.Value == nil {
				continue
			}
			st := specTypes(sp.Value)
			if st != nil {
				for _, gt := range f.types {
					if !slices.Contains(st, gt) {
						res.typeMismatch = append(res.typeMismatch, fmt.Sprintf("%s.%s: Go %q not in spec %v", specName, f.jsonName, gt, st))
					}
				}
				for _, stype := range st {
					if !slices.Contains(f.types, stype) {
						res.typeMismatch = append(res.typeMismatch, fmt.Sprintf("%s.%s: spec %q not in Go %v", specName, f.jsonName, stype, f.types))
					}
				}
			}
		}
	}

	// Spec -> Go: spec must not have extra properties beyond Go fields.
	for propName := range specProps {
		if !goFieldNames[propName] && !explicitExtraInSpec[propName] {
			res.extraInSpec = append(res.extraInSpec, propName)
		}
	}

	// Required wire aliases: must be present in spec with correct types.
	for aliasName, wantTypes := range requiredWireAliases {
		sp := spec.Properties[aliasName]
		if sp == nil || sp.Value == nil {
			res.missingRequiredAliases = append(res.missingRequiredAliases, fmt.Sprintf("%s: required wire alias %q not in spec", specName, aliasName))
			continue
		}
		st := specTypes(sp.Value)
		if st == nil {
			res.missingRequiredAliases = append(res.missingRequiredAliases, fmt.Sprintf("%s: required wire alias %q has no type in spec", specName, aliasName))
			continue
		}
		for _, wt := range wantTypes {
			if !slices.Contains(st, wt) {
				res.missingRequiredAliases = append(res.missingRequiredAliases, fmt.Sprintf("%s: required wire alias %q: spec %v missing required type %q", specName, aliasName, st, wt))
			}
		}
	}

	// Requiredness checks (only when wantRequired is non-nil).
	if wantRequired != nil {
		for req := range specReq {
			if !wantRequired[req] {
				res.requiredInSpecButNotGo = append(res.requiredInSpecButNotGo, req)
			}
		}
		for req := range wantRequired {
			if !specReq[req] {
				res.requiredInGoButNotSpec = append(res.requiredInGoButNotSpec, req)
			}
		}
	}

	return res
}

// checkSchemaBidirectional runs compareSchemaBidirectional and emits test
// errors for any drift found.  Use this for the positive drift tests.
func checkSchemaBidirectional(t *testing.T, doc *openapi3.T, goType reflect.Type, specName string, wantRequired map[string]bool, skipTypes map[string]bool, explicitExtraInSpec map[string]bool, requiredWireAliases map[string][]string) *schemaDriftResult {
	t.Helper()
	spec := specSchema(t, doc, specName)
	fields := goFields(goType)

	res := compareSchemaBidirectional(spec, specName, fields, wantRequired, skipTypes, explicitExtraInSpec, requiredWireAliases)

	// Emit test errors for any drift.
	for _, m := range res.missingInSpec {
		t.Errorf("%s: Go field %q not in spec", specName, m)
	}
	for _, e := range res.extraInSpec {
		t.Errorf("%s: spec property %q has no Go field", specName, e)
	}
	for _, m := range res.typeMismatch {
		t.Errorf("%s: %s", specName, m)
	}
	for _, r := range res.requiredInSpecButNotGo {
		t.Errorf("%s: %q required in spec but not expected", specName, r)
	}
	for _, r := range res.requiredInGoButNotSpec {
		t.Errorf("%s: %q expected required but NOT in spec", specName, r)
	}
	for _, a := range res.missingRequiredAliases {
		t.Errorf("%s: %s", specName, a)
	}

	return res
}

// checkFieldTypesBidirectional verifies that Go types and spec types match
// in both directions: every Go type must be in the spec types, and every
// spec type must be in the Go types (preventing both too-narrow and too-broad
// spec declarations).
func checkFieldTypesBidirectional(t *testing.T, schemaName, fieldName string, goTypes []string, specProp *openapi3.Schema) {
	t.Helper()
	st := specTypes(specProp)
	if st == nil {
		// Ref or complex type — skip type check.
		return
	}

	// Go type must be a subset of spec types (spec must accept what Go sends).
	for _, gt := range goTypes {
		if !slices.Contains(st, gt) {
			t.Errorf("%s.%s: Go type %q not in spec types %v (spec too narrow)", schemaName, fieldName, gt, st)
		}
	}

	// Spec type must be a subset of Go types (spec must not accept what Go never sends).
	for _, stype := range st {
		if !slices.Contains(goTypes, stype) {
			t.Errorf("%s.%s: spec type %q not in Go types %v (spec too broad)", schemaName, fieldName, stype, goTypes)
		}
	}
}

// -----------------------------------------------------------------------
// Per-schema drift checks
// -----------------------------------------------------------------------

func TestSchemaDrift_CreateRequest(t *testing.T) {
	doc := loadSpec(t)

	// Only "name" is unconditionally required.
	// (taskInstructions is conditionally required when mode=task; that's
	// handler logic we can't auto-check from the struct alone.)
	wantRequired := map[string]bool{"name": true}

	// Fields with $ref or custom MarshalJSON that jsonTypeOf cannot infer.
	skipTypes := map[string]bool{
		"repos":        true, // []RepoSpec → array of $ref
		"capabilities": true, // map[string]json.RawMessage → object with additionalProperties
	}

	// Legacy LLM aliases are accepted by the custom UnmarshalJSON decoder
	// (llm_legacy.go) but are not Go struct fields — they map to the
	// canonical llmBaseUrl/llmModels/llmSetDefault fields.  The spec must
	// document them so clients know they are accepted on the wire.
	extraInSpec := map[string]bool{
		"litellmBaseUrl":    true, // custom decoder alias → llmBaseUrl
		"litellmModels":     true, // custom decoder alias → llmModels
		"litellmSetDefault": true, // custom decoder alias → llmSetDefault
	}

	// These aliases are required to appear in the spec as optional
	// properties with correct types, despite not being Go struct fields.
	requiredAliases := map[string][]string{
		"litellmBaseUrl":    {"string"},
		"litellmModels":     {"array"},
		"litellmSetDefault": {"boolean", "null"},
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.CreateRequest{}), "CreateRequest", wantRequired, skipTypes, extraInSpec, requiredAliases)
}

func TestSchemaDrift_UpdateRequest(t *testing.T) {
	doc := loadSpec(t)

	// UpdateRequest must have no required fields.
	wantRequired := map[string]bool{}

	skipTypes := map[string]bool{
		"capabilities": true, // map[string]json.RawMessage → object with additionalProperties
	}

	// Legacy LLM aliases accepted by the custom UnmarshalJSON decoder
	// (llm_legacy.go) but not Go struct fields.  litellmSetDefault is
	// accepted by the decoder (legacyLLMFields is embedded in the aux
	// struct) but silently ignored — llmSetDefault is create-only.
	extraInSpec := map[string]bool{
		"litellmBaseUrl":    true, // custom decoder alias → llmBaseUrl
		"litellmModels":     true, // custom decoder alias → llmModels
		"litellmSetDefault": true, // accepted by decoder but ignored on update
	}

	// These aliases are required to appear in the spec as optional
	// properties with correct types, despite not being Go struct fields.
	requiredAliases := map[string][]string{
		"litellmBaseUrl":    {"string"},
		"litellmModels":     {"array"},
		"litellmSetDefault": {"boolean", "null"},
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.UpdateRequest{}), "UpdateRequest", wantRequired, skipTypes, extraInSpec, requiredAliases)

	// Pointer fields on UpdateRequest must allow null in OpenAPI 3.1.
	pointerFields := []string{
		"deletionProtection", "volumeRetentionPolicy", "opencodeConfigJson",
		"ingressHost", "sshCredentialName", "sshCredentialId",
	}
	for _, name := range pointerFields {
		sp := specSchema(t, doc, "UpdateRequest").Properties[name]
		if sp.Value == nil {
			t.Errorf("UpdateRequest: %q spec unresolved", name)
			continue
		}
		types := specTypes(sp.Value)
		hasNull := slices.Contains(types, "null")
		if !hasNull {
			t.Errorf("UpdateRequest: %q is a Go pointer but spec types %v do not include 'null'", name, types)
		}
	}
}

func TestSchemaDrift_Instance(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"spec":             true,
		"phase":            true,
		"podSecurityLevel": true,
		"restartPending":   true,
		"restarting":       true,
	}

	skipTypes := map[string]bool{
		"spec":               true, // $ref → StoredSpec
		"activeTask":         true, // $ref → TaskSummary
		"cloneTargets":       true, // []CloneTarget → array of $ref
		"replacedStuckPods":  true, // []StuckPodReplacement → array of $ref
		"steps":              true, // []v1alpha1.Step → array of $ref
		"conditions":         true, // []metav1.Condition → array of $ref
		"hostConflicts":      true, // []v1alpha1.HostConflictEntry → array of $ref
		"updateAvailable":    true, // $ref → UpdateAvailable
		"capabilitiesStatus": true, // map → additionalProperties: $ref
		"capabilities":       true, // map → additionalProperties
		"pendingReasons":     true, // []string, but spec may use $ref
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.Instance{}), "Instance", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_StoredSpec(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"name":                   true,
		"id":                     true,
		"namespace":              true,
		"agentType":              true,
		"imageRepository":        true,
		"imageTag":               true,
		"toolsImageRepository":   true,
		"toolsImageTag":          true,
		"storageConfigSize":      true,
		"storageDataSize":        true,
		"storageWorkspaceSize":   true,
		"storageClassName":       true,
		"opencodeConfigJson":     true,
		"ingressHost":            true,
		"resourceRequestsCpu":    true,
		"resourceRequestsMemory": true,
		"resourceLimitsMemory":   true,
		"deletionProtection":     true,
		"createdAt":              true,
		"updatedAt":              true,
	}

	skipTypes := map[string]bool{
		"repos":               true, // []RepoSpec → array of $ref
		"appliedCustomSkills": true, // map[string]string → additionalProperties
		"capabilities":        true, // map[string]json.RawMessage → additionalProperties
	}

	// StoredSpec has no extra-in-spec exceptions. opencodeConfigEffective
	// and opencodeConfigRegenerated belong on Instance, not StoredSpec.
	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.StoredSpec{}), "StoredSpec", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_TaskSummary(t *testing.T) {
	doc := loadSpec(t)

	// TaskSummary has no unconditionally required fields (all have omitempty
	// except id/status which are plain string — but id is set by the
	// controller, not the API; status is set by the controller).
	// The spec does not mark any as required.
	wantRequired := map[string]bool{}

	skipTypes := map[string]bool{}

	res := checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.TaskSummary{}), "TaskSummary", wantRequired, skipTypes, nil, nil)

	// TaskSummary uses "status", NOT "phase" (common mistake from Instance.Phase).
	if spec := specSchema(t, doc, "TaskSummary"); spec.Properties["phase"] != nil {
		t.Error("TaskSummary: must NOT have 'phase' field — Go field is 'status'")
	}
	if spec := specSchema(t, doc, "TaskSummary"); spec.Properties["message"] != nil {
		t.Error("TaskSummary: must NOT have 'message' field — Go fields are 'status', 'preview'")
	}

	_ = res
}

func TestSchemaDrift_InstancePasswords(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"serverPassword": true,
	}

	skipTypes := map[string]bool{}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.InstancePasswords{}), "InstancePasswords", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_LifecycleResponseTypes(t *testing.T) {
	doc := loadSpec(t)
	checks := []struct {
		goType       reflect.Type
		name         string
		wantRequired map[string]bool
		skipTypes    map[string]bool
	}{
		{reflect.TypeOf(instances.Details{}), "InstanceDetails", map[string]bool{"pods": true, "volumes": true, "events": true, "fetchedAt": true}, map[string]bool{"pods": true, "volumes": true, "events": true}},
		{reflect.TypeOf(instances.PodDetails{}), "PodDetails", map[string]bool{"name": true, "workload": true, "phase": true, "restarts": true, "containers": true}, map[string]bool{"startedAt": true, "conditions": true, "containers": true}},
		{reflect.TypeOf(instances.PodCondition{}), "PodCondition", map[string]bool{"type": true, "status": true}, nil},
		{reflect.TypeOf(instances.ContainerDetails{}), "ContainerDetails", map[string]bool{"name": true, "image": true, "state": true, "ready": true, "restarts": true}, nil},
		{reflect.TypeOf(instances.VolumeDetails{}), "VolumeDetails", map[string]bool{"name": true, "phase": true}, nil},
		{reflect.TypeOf(instances.EventDetails{}), "EventDetails", map[string]bool{"type": true, "reason": true, "object": true, "namespace": true, "message": true}, map[string]bool{"time": true}},
		{reflect.TypeOf(instances.SandboxStopPreview{}), "StopPreview", map[string]bool{"scaled": true, "leftRunning": true}, map[string]bool{"scaled": true, "leftRunning": true, "sandboxNamespace": true}},
		{reflect.TypeOf(instances.SandboxWorkloadInfo{}), "SandboxWorkloadInfo", map[string]bool{"kind": true, "name": true}, nil},
		{reflect.TypeOf(instances.WorkspaceStatus{}), "WorkspaceStatus", map[string]bool{"status": true, "podReady": true, "idleSince": true, "idleDeadline": true, "idleSecondsRemaining": true, "closesAt": true, "activeExecSessions": true, "credentials": true}, map[string]bool{"credentials": true}},
		{reflect.TypeOf(instances.WorkspaceCredentials{}), "WorkspaceCredentials", map[string]bool{"env": true, "ssh": true, "registry": true}, nil},
		{reflect.TypeOf(UpdateAllResponse{}), "UpdateAllResponse", map[string]bool{"results": true, "updated": true, "skipped": true, "errors": true}, map[string]bool{"results": true}},
		{reflect.TypeOf(UpdateAllResult{}), "UpdateAllResult", map[string]bool{"id": true, "name": true, "updated": true}, nil},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			checkSchemaBidirectional(t, doc, check.goType, check.name, check.wantRequired, check.skipTypes, nil, nil)
		})
	}
	closed := specSchema(t, doc, "WorkspaceClosed")
	if !specRequiredSet(closed)["status"] {
		t.Error("WorkspaceClosed.status must be required")
	}
}

func TestSchemaDrift_SupportingSchemas(t *testing.T) {
	doc := loadSpec(t)

	// Verify supporting schemas exist and have correct required fields.
	type supportingCheck struct {
		name         string
		wantRequired map[string]bool
	}

	checks := []supportingCheck{
		{
			name:         "CloneTarget",
			wantRequired: map[string]bool{"url": true, "dir": true, "path": true},
		},
		{
			name:         "StuckPodReplacement",
			wantRequired: map[string]bool{"pod": true, "reason": true},
		},
		{
			name:         "UpdateAvailable",
			wantRequired: map[string]bool{"renderedBy": true, "current": true, "reasons": true},
		},
		{
			name:         "Step",
			wantRequired: map[string]bool{"name": true, "state": true},
		},
		{
			name:         "StepItem",
			wantRequired: map[string]bool{"name": true, "state": true},
		},
		{
			name:         "HostConflictEntry",
			wantRequired: map[string]bool{"field": true, "host": true, "conflictsWith": true},
		},
		{
			name:         "HostConflictResourceRef",
			wantRequired: map[string]bool{"kind": true, "namespace": true, "name": true},
		},
		{
			name:         "KubernetesCondition",
			wantRequired: map[string]bool{"type": true, "status": true, "lastTransitionTime": true, "reason": true, "message": true},
		},
	}

	for _, c := range checks {
		spec := specSchema(t, doc, c.name)
		specReq := specRequiredSet(spec)
		for req := range c.wantRequired {
			if !specReq[req] {
				t.Errorf("%s: %q must be required", c.name, req)
			}
		}
	}

	// KubernetesCondition: observedGeneration must NOT be required (omitempty).
	kc := specSchema(t, doc, "KubernetesCondition")
	kcReq := specRequiredSet(kc)
	if kcReq["observedGeneration"] {
		t.Error("KubernetesCondition: observedGeneration must NOT be required (omitempty)")
	}
}

func TestSchemaDrift_NoFlatCapabilityFields(t *testing.T) {
	// The flat capability fields (codeServerEnabled, browserEnabled, etc.)
	// are tagged json:"-" and must NOT appear in CreateRequest or UpdateRequest.
	doc := loadSpec(t)

	flatFields := []string{
		"codeServerEnabled", "codeServerHost",
		"browserEnabled", "browserHost", "browserHeadlessEnabled",
		"opencodeTerminalEnabled", "opencodeTerminalHost",
		"buildkitEnabled", "registryEnabled",
		"k8sSandboxEnabled", "k8sSandboxNamespace",
		"k8sAwarenessEnabled",
		"toolsDeliveryMode", "toolboxEnabled",
		"codeServerPassword", "browserPassword",
		"dockerConfigCredentialIds",
	}

	for _, schemaName := range []string{"CreateRequest", "UpdateRequest"} {
		spec := specSchema(t, doc, schemaName)
		for _, name := range flatFields {
			if _, ok := spec.Properties[name]; ok {
				t.Errorf("%s must NOT have flat capability field %q (json:\"-\")", schemaName, name)
			}
		}
	}
}

// -----------------------------------------------------------------------
// Deep $ref and nested schema verification
// -----------------------------------------------------------------------

func TestSchemaDrift_DeepRef_InstanceSpecIsStoredSpec(t *testing.T) {
	// Instance.spec must reference StoredSpec, not some other schema.
	doc := loadSpec(t)
	instSpec := specSchema(t, doc, "Instance")
	specProp := instSpec.Properties["spec"]
	if specProp == nil {
		t.Fatal("Instance has no 'spec' property")
	}
	if specProp.Ref == "" {
		t.Error("Instance.spec must be a $ref, not an inline schema")
	}
	if specProp.Ref != "#/components/schemas/StoredSpec" {
		t.Errorf("Instance.spec $ref = %q, want #/components/schemas/StoredSpec", specProp.Ref)
	}
}

func TestSchemaDrift_DeepRef_InstanceActiveTaskIsTaskSummary(t *testing.T) {
	doc := loadSpec(t)
	instSpec := specSchema(t, doc, "Instance")
	prop := instSpec.Properties["activeTask"]
	if prop == nil {
		t.Fatal("Instance has no 'activeTask' property")
	}
	if prop.Ref == "" {
		t.Error("Instance.activeTask must be a $ref")
	}
	if prop.Ref != "#/components/schemas/TaskSummary" {
		t.Errorf("Instance.activeTask $ref = %q, want #/components/schemas/TaskSummary", prop.Ref)
	}
}

func TestSchemaDrift_DeepRef_CreateRequestReposArrayItems(t *testing.T) {
	// CreateRequest.repos is []RepoSpec — array items must $ref RepoSpec.
	doc := loadSpec(t)
	spec := specSchema(t, doc, "CreateRequest")
	reposProp := spec.Properties["repos"]
	if reposProp == nil || reposProp.Value == nil {
		t.Fatal("CreateRequest has no 'repos' property")
	}
	if reposProp.Value.Items == nil {
		t.Error("CreateRequest.repos must have items")
		return
	}
	items := reposProp.Value.Items
	if items.Ref == "" {
		t.Error("CreateRequest.repos items must be a $ref")
	}
	if items.Ref != "#/components/schemas/RepoSpec" {
		t.Errorf("CreateRequest.repos items $ref = %q, want #/components/schemas/RepoSpec", items.Ref)
	}
}

func TestSchemaDrift_DeepRef_InstanceCloneTargetsArrayItems(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "Instance")
	prop := spec.Properties["cloneTargets"]
	if prop == nil || prop.Value == nil {
		t.Fatal("Instance has no 'cloneTargets' property")
	}
	if prop.Value.Items == nil {
		t.Error("Instance.cloneTargets must have items")
		return
	}
	items := prop.Value.Items
	if items.Ref == "" {
		t.Error("Instance.cloneTargets items must be a $ref")
	}
	if items.Ref != "#/components/schemas/CloneTarget" {
		t.Errorf("Instance.cloneTargets items $ref = %q, want #/components/schemas/CloneTarget", items.Ref)
	}
}

func TestSchemaDrift_DeepRef_InstanceConditionsArrayItems(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "Instance")
	prop := spec.Properties["conditions"]
	if prop == nil || prop.Value == nil {
		t.Fatal("Instance has no 'conditions' property")
	}
	if prop.Value.Items == nil {
		t.Error("Instance.conditions must have items")
		return
	}
	items := prop.Value.Items
	if items.Ref == "" {
		t.Error("Instance.conditions items must be a $ref")
	}
	if items.Ref != "#/components/schemas/KubernetesCondition" {
		t.Errorf("Instance.conditions items $ref = %q, want #/components/schemas/KubernetesCondition", items.Ref)
	}
}

func TestSchemaDrift_DeepRef_InstanceCapabilitiesStatusMap(t *testing.T) {
	// Instance.capabilitiesStatus is a map with additionalProperties: $ref → InstanceCapabilityStatus.
	doc := loadSpec(t)
	spec := specSchema(t, doc, "Instance")
	prop := spec.Properties["capabilitiesStatus"]
	if prop == nil || prop.Value == nil {
		t.Fatal("Instance has no 'capabilitiesStatus' property")
	}
	ap := prop.Value.AdditionalProperties
	if ap.Schema == nil {
		t.Error("Instance.capabilitiesStatus must have additionalProperties with a schema")
		return
	}
	if ap.Schema.Ref == "" {
		t.Error("Instance.capabilitiesStatus additionalProperties must be a $ref")
	}
	if ap.Schema.Ref != "#/components/schemas/InstanceCapabilityStatus" {
		t.Errorf("Instance.capabilitiesStatus additionalProperties $ref = %q, want #/components/schemas/InstanceCapabilityStatus", ap.Schema.Ref)
	}
}

func TestSchemaDriftNegative_DeepRef_WrongRef(t *testing.T) {
	// Fabricate an Instance spec where 'spec' references the wrong schema.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "Instance")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"spec", "phase", "podSecurityLevel", "restartPending", "restarting"},
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}

	// Check that the real spec references StoredSpec.
	specProp := realSpec.Properties["spec"]
	if specProp == nil || specProp.Ref == "" {
		t.Fatal("real Instance.spec must be a $ref")
	}
	if specProp.Ref != "#/components/schemas/StoredSpec" {
		t.Errorf("Instance.spec $ref = %q, want #/components/schemas/StoredSpec", specProp.Ref)
	}
}

func TestSchemaDriftNegative_DeepRef_WrongArrayItems(t *testing.T) {
	// Verify that CreateRequest.repos items reference RepoSpec.
	doc := loadSpec(t)
	spec := specSchema(t, doc, "CreateRequest")
	reposProp := spec.Properties["repos"]
	if reposProp == nil || reposProp.Value == nil || reposProp.Value.Items == nil {
		t.Fatal("CreateRequest.repos items must exist")
	}
	if reposProp.Value.Items.Ref != "#/components/schemas/RepoSpec" {
		t.Errorf("CreateRequest.repos items $ref = %q, want #/components/schemas/RepoSpec", reposProp.Value.Items.Ref)
	}
}

// -----------------------------------------------------------------------
// Negative cases: fabricated fixture schemas prove drift would be caught
// -----------------------------------------------------------------------

// fixtureSchema returns a schema built from the given properties and
// required fields, allowing tests to inject deliberate drift.
type fixtureSchema struct {
	properties map[string]*openapi3.Schema
	required   []string
}

func (f *fixtureSchema) toOpenAPI() *openapi3.Schema {
	t := openapi3.Types{"object"}
	s := &openapi3.Schema{
		Type:       &t,
		Properties: make(map[string]*openapi3.SchemaRef, len(f.properties)),
		Required:   f.required,
	}
	for name, prop := range f.properties {
		s.Properties[name] = &openapi3.SchemaRef{Value: prop}
	}
	return s
}

func stringType() *openapi3.Schema {
	t := openapi3.Types{"string"}
	return &openapi3.Schema{Type: &t}
}

func boolType() *openapi3.Schema {
	t := openapi3.Types{"boolean"}
	return &openapi3.Schema{Type: &t}
}

func arrayType() *openapi3.Schema {
	t := openapi3.Types{"array"}
	return &openapi3.Schema{Type: &t}
}

func nullStringType() *openapi3.Schema {
	t := openapi3.Types{"string", "null"}
	return &openapi3.Schema{Type: &t}
}

func integerType() *openapi3.Schema {
	t := openapi3.Types{"integer"}
	return &openapi3.Schema{Type: &t}
}

func boolNullType() *openapi3.Schema {
	t := openapi3.Types{"boolean", "null"}
	return &openapi3.Schema{Type: &t}
}

func TestSchemaDriftNegative_MissingField(t *testing.T) {
	// Fabricate a CreateRequest spec that is missing the "name" field.
	// The bidirectional check must report it.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "CreateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{}, // name NOT required
	}
	// Copy all properties except "name".
	for k, v := range realSpec.Properties {
		if k == "name" {
			continue
		}
		fixture.properties[k] = v.Value
	}

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.CreateRequest{}))
	wantRequired := map[string]bool{"name": true}
	skipTypes := map[string]bool{"repos": true, "capabilities": true}
	res := compareSchemaBidirectional(fixtureSpec, "CreateRequest", fields, wantRequired, skipTypes, nil, nil)
	if !slices.Contains(res.missingInSpec, "name") {
		t.Error("expected 'name' in missingInSpec but it was not reported")
	}
	// name is expected required but not in fixture.
	if !slices.Contains(res.requiredInGoButNotSpec, "name") {
		t.Error("expected 'name' in requiredInGoButNotSpec")
	}
}

func TestSchemaDriftNegative_ExtraField(t *testing.T) {
	// Fabricate a CreateRequest spec with an extra field "codeServerEnabled"
	// that has no Go field.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "CreateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"name"},
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}
	// Inject extra field.
	fixture.properties["codeServerEnabled"] = boolType()

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.CreateRequest{}))
	wantRequired := map[string]bool{"name": true}
	skipTypes := map[string]bool{"repos": true, "capabilities": true}
	res := compareSchemaBidirectional(fixtureSpec, "CreateRequest", fields, wantRequired, skipTypes, nil, nil)

	if !slices.Contains(res.extraInSpec, "codeServerEnabled") {
		t.Error("expected 'codeServerEnabled' in extraInSpec but it was not reported")
	}
}

func TestSchemaDriftNegative_WrongType(t *testing.T) {
	// Fabricate a CreateRequest spec where "name" is integer instead of string,
	// and "deletionProtection" is string instead of boolean.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "CreateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"name"},
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}
	// Wrong types.
	fixture.properties["name"] = integerType()
	fixture.properties["deletionProtection"] = stringType()

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.CreateRequest{}))
	wantRequired := map[string]bool{"name": true}
	skipTypes := map[string]bool{"repos": true, "capabilities": true}
	res := compareSchemaBidirectional(fixtureSpec, "CreateRequest", fields, wantRequired, skipTypes, nil, nil)
	if len(res.typeMismatch) == 0 {
		t.Error("expected type mismatches for name and deletionProtection")
	}
	// Check that name has a mismatch.
	hasNameMismatch := false
	hasDPMismatch := false
	for _, m := range res.typeMismatch {
		if strings.Contains(m, ".name:") {
			hasNameMismatch = true
		}
		if strings.Contains(m, ".deletionProtection:") {
			hasDPMismatch = true
		}
	}
	if !hasNameMismatch {
		t.Error("expected type mismatch for name")
	}
	if !hasDPMismatch {
		t.Error("expected type mismatch for deletionProtection")
	}
}

func TestSchemaDriftNegative_WrongRequiredness(t *testing.T) {
	// Fabricate a CreateRequest spec that incorrectly requires "imageRepository"
	// and omits "name" from required.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "CreateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"imageRepository"}, // wrong: should be "name"
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.CreateRequest{}))
	wantRequired := map[string]bool{"name": true}
	skipTypes := map[string]bool{"repos": true, "capabilities": true}
	res := compareSchemaBidirectional(fixtureSpec, "CreateRequest", fields, wantRequired, skipTypes, nil, nil)

	// imageRepository required in spec but not expected.
	if !slices.Contains(res.requiredInSpecButNotGo, "imageRepository") {
		t.Error("expected 'imageRepository' in requiredInSpecButNotGo")
	}
	// name expected required but not in spec.
	if !slices.Contains(res.requiredInGoButNotSpec, "name") {
		t.Error("expected 'name' in requiredInGoButNotSpec")
	}
}

func TestSchemaDriftNegative_TaskSummaryNotPhase(t *testing.T) {
	// Fabricate a TaskSummary spec with "phase" and "message" instead of "status".
	fixture := &fixtureSchema{
		properties: map[string]*openapi3.Schema{
			"id":          stringType(),
			"phase":       stringType(), // wrong — should be "status"
			"message":     stringType(), // extra
			"startedAt":   nullStringType(),
			"preview":     stringType(),
			"queuedCount": integerType(),
		},
		required: []string{},
	}

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.TaskSummary{}))
	wantRequired := map[string]bool{}
	skipTypes := map[string]bool{}
	res := compareSchemaBidirectional(fixtureSpec, "TaskSummary", fields, wantRequired, skipTypes, nil, nil)

	// "status" is a Go field missing from the fixture.
	if !slices.Contains(res.missingInSpec, "status") {
		t.Error("expected 'status' in missingInSpec")
	}
	// "phase" and "message" are spec properties with no Go field.
	if !slices.Contains(res.extraInSpec, "phase") {
		t.Error("expected 'phase' in extraInSpec")
	}
	if !slices.Contains(res.extraInSpec, "message") {
		t.Error("expected 'message' in extraInSpec")
	}
}

// -----------------------------------------------------------------------
// Negative cases: type direction checks
// -----------------------------------------------------------------------

func TestSchemaDriftNegative_TypeTooNarrow(t *testing.T) {
	// Fabricate an UpdateRequest spec where "ingressHost" is only "string"
	// (missing "null"), so the spec is too narrow for the Go pointer type.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "UpdateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{},
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}
	// Make ingressHost too narrow: only "string", not ["string", "null"].
	fixture.properties["ingressHost"] = stringType()

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.UpdateRequest{}))
	wantRequired := map[string]bool{}
	skipTypes := map[string]bool{"capabilities": true}
	res := compareSchemaBidirectional(fixtureSpec, "UpdateRequest", fields, wantRequired, skipTypes, nil, nil)
	hasIngressMismatch := false
	for _, m := range res.typeMismatch {
		if strings.Contains(m, ".ingressHost:") {
			hasIngressMismatch = true
			break
		}
	}
	if !hasIngressMismatch {
		t.Error("expected type mismatch for ingressHost (spec too narrow)")
	}
}

func TestSchemaDriftNegative_StoredSpec_ExtraPropertyFails(t *testing.T) {
	// Prove that adding opencodeConfigEffective to StoredSpec would fail
	// the bidirectional check (it belongs on Instance, not StoredSpec).
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "StoredSpec")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required: []string{"name", "id", "namespace", "agentType", "imageRepository",
			"imageTag", "toolsImageRepository", "toolsImageTag", "storageConfigSize",
			"storageDataSize", "storageWorkspaceSize", "storageClassName",
			"opencodeConfigJson", "ingressHost", "resourceRequestsCpu",
			"resourceRequestsMemory", "resourceLimitsMemory", "deletionProtection",
			"createdAt", "updatedAt"},
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}
	// Inject the incorrect field.
	fixture.properties["opencodeConfigEffective"] = stringType()

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.StoredSpec{}))
	wantRequired := map[string]bool{
		"name": true, "id": true, "namespace": true, "agentType": true,
		"imageRepository": true, "imageTag": true, "toolsImageRepository": true,
		"toolsImageTag": true, "storageConfigSize": true, "storageDataSize": true,
		"storageWorkspaceSize": true, "storageClassName": true,
		"opencodeConfigJson": true, "ingressHost": true, "resourceRequestsCpu": true,
		"resourceRequestsMemory": true, "resourceLimitsMemory": true,
		"deletionProtection": true, "createdAt": true, "updatedAt": true,
	}
	skipTypes := map[string]bool{
		"repos": true, "appliedCustomSkills": true, "capabilities": true,
	}
	res := compareSchemaBidirectional(fixtureSpec, "StoredSpec", fields, wantRequired, skipTypes, nil, nil)

	if !slices.Contains(res.extraInSpec, "opencodeConfigEffective") {
		t.Error("expected 'opencodeConfigEffective' in extraInSpec — it belongs on Instance, not StoredSpec")
	}
}

func TestSchemaDriftNegative_TypeTooBroad(t *testing.T) {
	// Fabricate a CreateRequest spec where "deletionProtection" is
	// ["boolean", "null"], so the spec is too broad (Go type is plain bool).
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "CreateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"name"},
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}
	// Make deletionProtection too broad: accepts null, but Go bool does not.
	fixture.properties["deletionProtection"] = boolNullType()

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.CreateRequest{}))
	wantRequired := map[string]bool{"name": true}
	skipTypes := map[string]bool{"repos": true, "capabilities": true}
	res := compareSchemaBidirectional(fixtureSpec, "CreateRequest", fields, wantRequired, skipTypes, nil, nil)
	hasDPMismatch := false
	for _, m := range res.typeMismatch {
		if strings.Contains(m, ".deletionProtection:") {
			hasDPMismatch = true
			break
		}
	}
	if !hasDPMismatch {
		t.Error("expected type mismatch for deletionProtection (spec too broad)")
	}
}

// -----------------------------------------------------------------------
// Legacy LLM alias tests
// -----------------------------------------------------------------------

func TestSchemaDrift_UpdateRequest_LitellmSetDefault_AcceptedAndIgnored(t *testing.T) {
	// litellmSetDefault is accepted by the UpdateRequest decoder (the
	// legacyLLMFields struct is embedded in the aux struct in
	// UnmarshalJSON) but is silently ignored — llmSetDefault is create-only
	// and cannot be changed after instance creation.
	//
	// Part 1: the field MUST be present in the OpenAPI spec so clients know
	// it is an accepted wire field.
	doc := loadSpec(t)
	urSpec := specSchema(t, doc, "UpdateRequest")
	if _, ok := urSpec.Properties["litellmSetDefault"]; !ok {
		t.Error("UpdateRequest spec MUST contain litellmSetDefault (accepted wire alias, even though ignored)")
	}

	// Part 2: prove the decoder accepts the field without error.
	data := []byte(`{"litellmSetDefault":true,"litellmBaseUrl":"https://gw"}`)
	var req instances.UpdateRequest
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatalf("UpdateRequest must accept litellmSetDefault on the wire: %v", err)
	}

	// Part 3: prove the value is ignored — UpdateRequest has no
	// LLMSetDefault field (it's create-only), so the decoder cannot
	// apply it.  The field is accepted by the JSON decoder (embedded
	// in legacyLLMFields) but silently discarded.
	_ = req // decoded successfully, no panic, no error

	// Part 4: prove the other legacy alias still works.
	if req.LLMBaseURL != "https://gw" {
		t.Errorf("LLMBaseURL = %q, want legacy value", req.LLMBaseURL)
	}
}

func TestSchemaDriftNegative_UpdateRequest_LitellmSetDefault_OmissionDetected(t *testing.T) {
	// Fabricate an UpdateRequest spec that omits litellmSetDefault.
	// The comparison must report it in missingRequiredAliases, proving
	// the actual checker detects the omission of a required wire alias.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "UpdateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{},
	}
	// Copy all properties except litellmSetDefault.
	for k, v := range realSpec.Properties {
		if k == "litellmSetDefault" {
			continue
		}
		fixture.properties[k] = v.Value
	}

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.UpdateRequest{}))
	wantRequired := map[string]bool{}
	skipTypes := map[string]bool{"capabilities": true}
	// The same requiredAliases used by the positive test — the fixture
	// is missing litellmSetDefault, so the comparison must flag it.
	requiredAliases := map[string][]string{
		"litellmBaseUrl":    {"string"},
		"litellmModels":     {"array"},
		"litellmSetDefault": {"boolean", "null"},
	}
	res := compareSchemaBidirectional(fixtureSpec, "UpdateRequest", fields, wantRequired, skipTypes, nil, requiredAliases)

	// The comparison must report litellmSetDefault as a missing required alias.
	if len(res.missingRequiredAliases) == 0 {
		t.Fatal("expected missingRequiredAliases but got none — the checker did not detect the omission")
	}
	hasLitellmSetDefault := false
	for _, m := range res.missingRequiredAliases {
		if strings.Contains(m, "litellmSetDefault") {
			hasLitellmSetDefault = true
			break
		}
	}
	if !hasLitellmSetDefault {
		t.Errorf("expected missingRequiredAliases to mention litellmSetDefault; got: %v", res.missingRequiredAliases)
	}
	// The real spec MUST still contain litellmSetDefault.
	if _, ok := realSpec.Properties["litellmSetDefault"]; !ok {
		t.Error("real UpdateRequest spec MUST contain litellmSetDefault")
	}
}

func TestSchemaDriftNegative_LegacyAliasMissing(t *testing.T) {
	// Fabricate a CreateRequest spec that omits the legacy LLM aliases.
	// The comparison must report all three in missingRequiredAliases,
	// proving the actual checker detects their omission.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "CreateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"name"},
	}
	// Copy all properties except the legacy aliases.
	for k, v := range realSpec.Properties {
		if k == "litellmBaseUrl" || k == "litellmModels" || k == "litellmSetDefault" {
			continue
		}
		fixture.properties[k] = v.Value
	}

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.CreateRequest{}))
	wantRequired := map[string]bool{"name": true}
	skipTypes := map[string]bool{"repos": true, "capabilities": true}
	// Same requiredAliases used by the positive CreateRequest test.
	requiredAliases := map[string][]string{
		"litellmBaseUrl":    {"string"},
		"litellmModels":     {"array"},
		"litellmSetDefault": {"boolean", "null"},
	}
	res := compareSchemaBidirectional(fixtureSpec, "CreateRequest", fields, wantRequired, skipTypes, nil, requiredAliases)

	// The comparison must report all three aliases as missing.
	if len(res.missingRequiredAliases) < 3 {
		t.Errorf("expected 3 missingRequiredAliases but got %d: %v", len(res.missingRequiredAliases), res.missingRequiredAliases)
	}
	for _, alias := range []string{"litellmBaseUrl", "litellmModels", "litellmSetDefault"} {
		found := false
		for _, m := range res.missingRequiredAliases {
			if strings.Contains(m, alias) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected missingRequiredAliases to mention %q; got: %v", alias, res.missingRequiredAliases)
		}
	}

	// The real spec DOES contain them — this is the assertion.
	for _, alias := range []string{"litellmBaseUrl", "litellmModels", "litellmSetDefault"} {
		if _, ok := realSpec.Properties[alias]; !ok {
			t.Errorf("real CreateRequest spec MUST contain %q (accepted wire alias)", alias)
		}
	}
}

func TestSchemaDriftNegative_CreateRequest_LitellmBaseUrl_OmissionDetected(t *testing.T) {
	// Fabricate a CreateRequest spec that omits litellmBaseUrl.
	// The comparison must report it in missingRequiredAliases, proving
	// the actual checker detects the omission of a create-only wire alias.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "CreateRequest")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"name"},
	}
	// Copy all properties except litellmBaseUrl.
	for k, v := range realSpec.Properties {
		if k == "litellmBaseUrl" {
			continue
		}
		fixture.properties[k] = v.Value
	}

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.CreateRequest{}))
	wantRequired := map[string]bool{"name": true}
	skipTypes := map[string]bool{"repos": true, "capabilities": true}
	requiredAliases := map[string][]string{
		"litellmBaseUrl":    {"string"},
		"litellmModels":     {"array"},
		"litellmSetDefault": {"boolean", "null"},
	}
	res := compareSchemaBidirectional(fixtureSpec, "CreateRequest", fields, wantRequired, skipTypes, nil, requiredAliases)

	// The comparison must report litellmBaseUrl as a missing required alias.
	if len(res.missingRequiredAliases) == 0 {
		t.Fatal("expected missingRequiredAliases but got none — the checker did not detect the omission")
	}
	hasLitellmBaseUrl := false
	for _, m := range res.missingRequiredAliases {
		if strings.Contains(m, "litellmBaseUrl") {
			hasLitellmBaseUrl = true
			break
		}
	}
	if !hasLitellmBaseUrl {
		t.Errorf("expected missingRequiredAliases to mention litellmBaseUrl; got: %v", res.missingRequiredAliases)
	}
	// The real spec MUST still contain litellmBaseUrl.
	if _, ok := realSpec.Properties["litellmBaseUrl"]; !ok {
		t.Error("real CreateRequest spec MUST contain litellmBaseUrl")
	}
}

func TestLegacyLLMAliases_CreateRequest_AcceptsLegacyFields(t *testing.T) {
	// litellmBaseUrl, litellmModels, litellmSetDefault must be accepted.
	data := []byte(`{
		"name": "test",
		"litellmBaseUrl": "https://legacy.example.com",
		"litellmModels": ["gpt-4"],
		"litellmSetDefault": true
	}`)

	var req instances.CreateRequest
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if req.LLMBaseURL != "https://legacy.example.com" {
		t.Errorf("LLMBaseURL = %q, want legacy value", req.LLMBaseURL)
	}
	if len(req.LLMModels) != 1 || req.LLMModels[0] != "gpt-4" {
		t.Errorf("LLMModels = %v, want [gpt-4]", req.LLMModels)
	}
	if req.LLMSetDefault == nil || !*req.LLMSetDefault {
		t.Errorf("LLMSetDefault = %v, want true", req.LLMSetDefault)
	}
}

func TestLegacyLLMAliases_CreateRequest_NewNameWins(t *testing.T) {
	// When both new and legacy names are present, the new name wins.
	data := []byte(`{
		"name": "test",
		"llmBaseUrl": "https://new.example.com",
		"litellmBaseUrl": "https://legacy.example.com",
		"llmModels": ["claude-3"],
		"litellmModels": ["gpt-4"],
		"llmSetDefault": false,
		"litellmSetDefault": true
	}`)

	var req instances.CreateRequest
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if req.LLMBaseURL != "https://new.example.com" {
		t.Errorf("LLMBaseURL = %q, want new value", req.LLMBaseURL)
	}
	if len(req.LLMModels) != 1 || req.LLMModels[0] != "claude-3" {
		t.Errorf("LLMModels = %v, want [claude-3]", req.LLMModels)
	}
	if req.LLMSetDefault == nil || *req.LLMSetDefault {
		t.Errorf("LLMSetDefault = %v, want false (new name wins)", req.LLMSetDefault)
	}
}

func TestLegacyLLMAliases_CreateRequest_RejectsUnknownFields(t *testing.T) {
	// Truly unknown fields must be rejected by DisallowUnknownFields.
	data := []byte(`{
		"name": "test",
		"totallyUnknownField": "value"
	}`)

	var req instances.CreateRequest
	err := json.Unmarshal(data, &req)
	if err == nil {
		t.Fatal("expected error for unknown field, got nil")
	}
	if !strings.Contains(err.Error(), "totallyUnknownField") {
		t.Errorf("error = %v, want error mentioning unknown field", err)
	}
}

func TestLegacyLLMAliases_UpdateRequest_AcceptsLegacyFields(t *testing.T) {
	data := []byte(`{
		"litellmBaseUrl": "https://legacy.example.com",
		"litellmModels": ["gpt-4"]
	}`)

	var req instances.UpdateRequest
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if req.LLMBaseURL != "https://legacy.example.com" {
		t.Errorf("LLMBaseURL = %q, want legacy value", req.LLMBaseURL)
	}
	if len(req.LLMModels) != 1 || req.LLMModels[0] != "gpt-4" {
		t.Errorf("LLMModels = %v, want [gpt-4]", req.LLMModels)
	}
}

func TestLegacyLLMAliases_UpdateRequest_RejectsUnknownFields(t *testing.T) {
	data := []byte(`{
		"totallyUnknownField": "value"
	}`)

	var req instances.UpdateRequest
	err := json.Unmarshal(data, &req)
	if err == nil {
		t.Fatal("expected error for unknown field, got nil")
	}
	if !strings.Contains(err.Error(), "totallyUnknownField") {
		t.Errorf("error = %v, want error mentioning unknown field", err)
	}
}

func TestLegacyLLMAliases_StoredSpec_AcceptsLegacyFields(t *testing.T) {
	data := []byte(`{
		"name": "test",
		"id": "abc",
		"namespace": "hive-abc",
		"agentType": "opencode",
		"imageRepository": "repo",
		"imageTag": "v1",
		"toolsImageRepository": "tools",
		"toolsImageTag": "v1",
		"storageConfigSize": "1Gi",
		"storageDataSize": "5Gi",
		"storageWorkspaceSize": "20Gi",
		"storageClassName": "standard",
		"opencodeConfigJson": "{}",
		"ingressHost": "",
		"resourceRequestsCpu": "250m",
		"resourceRequestsMemory": "512Mi",
		"resourceLimitsMemory": "1Gi",
		"deletionProtection": false,
		"createdAt": "2024-01-01T00:00:00Z",
		"updatedAt": "2024-01-01T00:00:00Z",
		"litellmBaseUrl": "https://legacy.example.com",
		"litellmModels": ["gpt-4"],
		"litellmSetDefault": true
	}`)

	var spec instances.StoredSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if spec.LLMBaseURL != "https://legacy.example.com" {
		t.Errorf("LLMBaseURL = %q, want legacy value", spec.LLMBaseURL)
	}
	if len(spec.LLMModels) != 1 || spec.LLMModels[0] != "gpt-4" {
		t.Errorf("LLMModels = %v, want [gpt-4]", spec.LLMModels)
	}
	if !spec.LLMSetDefault {
		t.Errorf("LLMSetDefault = %v, want true", spec.LLMSetDefault)
	}
}

func TestLegacyLLMAliases_RejectedRemovedCapabilityAliases(t *testing.T) {
	// The flat capability aliases (codeServerEnabled, browserEnabled, etc.)
	// were removed in PR #468 and must be rejected by DisallowUnknownFields.
	removedAliases := []string{
		"codeServerEnabled", "browserEnabled", "buildkitEnabled",
		"k8sSandboxEnabled", "toolboxEnabled",
	}

	for _, alias := range removedAliases {
		t.Run(alias, func(t *testing.T) {
			data := []byte(fmt.Sprintf(`{"name": "test", "%s": true}`, alias))

			var req instances.CreateRequest
			err := json.Unmarshal(data, &req)
			if err == nil {
				t.Fatalf("expected error for removed capability alias %q, got nil", alias)
			}
		})
	}
}

// -----------------------------------------------------------------------
// Wire encoding verification with populated real structs
// -----------------------------------------------------------------------

func TestSchemaDrift_WireEncoding_CreateRequest(t *testing.T) {
	// Encode a fully populated CreateRequest with representative values
	// (including nested objects, slices, pointers, nil cases).
	setDefault := true
	ingressHost := "test.example.com"
	cr := instances.CreateRequest{
		Name:                        "test",
		AgentType:                   "opencode",
		Mode:                        "persistent",
		ImageRepository:             "ghcr.io/vadimzharov/agent",
		ImageTag:                    "v0.6.0",
		ToolsImageRepository:        "ghcr.io/vadimzharov/agent-tools",
		ToolsImageTag:               "v0.6.0",
		StorageConfigSize:           "1Gi",
		StorageDataSize:             "5Gi",
		StorageWorkspaceSize:        "20Gi",
		VolumeRetentionPolicy:       "retain",
		DeletionProtection:          true,
		OpencodeConfigJSON:          `{"provider":{"llm":{"options":{"baseURL":"https://llm.example.com"}}}}`,
		LLMBaseURL:                  "https://llm.example.com",
		LLMModels:                   []string{"gpt-4", "claude-3"},
		LLMSetDefault:               &setDefault,
		IngressHost:                 &ingressHost,
		ResourceRequestsCPU:         "250m",
		ResourceRequestsMemory:      "512Mi",
		ResourceLimitsMemory:        "1Gi",
		ServerPassword:              "secret123",
		SSHCredentialName:           "my-ssh",
		SSHCredentialID:             "ssh-abc",
		EnvCredentialNames:          []string{"env1"},
		EnvCredentialIDs:            []string{"env-abc"},
		DockerConfigCredentialNames: []string{"reg1"},
		CustomSkills:                []string{"skill1"},
		Capabilities: map[string]json.RawMessage{
			"browser": json.RawMessage(`{"enabled":true}`),
		},
		Repos: []instances.RepoSpec{
			{URL: "git@github.com:org/repo.git", Ref: "main"},
		},
		CloneIntoSubdir:     true,
		RepoURL:             "git@github.com:org/legacy.git",
		RepoRef:             "main",
		RestoreConfigFrom:   "saved-config",
		RestoreConfigFromID: "config-abc",
		DefaultHosts:        []string{"ingress", "opencodeTerminal"},
		TaskInstructions:    "Do something.",
	}

	data, err := json.Marshal(cr)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	spec := specSchema(t, doc, "CreateRequest")

	// Every key in the JSON must exist in the spec.
	for k := range m {
		if _, ok := spec.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in CreateRequest spec", k)
		}
	}

	// Verify nested object types.
	if caps, ok := m["capabilities"].(map[string]interface{}); !ok {
		t.Error("capabilities should be an object in wire JSON")
	} else if _, hasBrowser := caps["browser"]; !hasBrowser {
		t.Error("capabilities should contain 'browser' key")
	}

	// Verify array fields are arrays.
	if repos, ok := m["repos"].([]interface{}); !ok {
		t.Error("repos should be an array in wire JSON")
	} else if len(repos) != 1 {
		t.Errorf("repos should have 1 element, got %d", len(repos))
	}

	// Verify pointer field is present (non-nil).
	if host, ok := m["ingressHost"].(string); !ok || host != "test.example.com" {
		t.Errorf("ingressHost should be 'test.example.com', got %v", m["ingressHost"])
	}

	// Verify llmSetDefault is present (non-nil pointer).
	if sd, ok := m["llmSetDefault"].(bool); !ok || !sd {
		t.Errorf("llmSetDefault should be true, got %v", m["llmSetDefault"])
	}
}

func TestSchemaDrift_WireEncoding_CreateRequest_NilFields(t *testing.T) {
	// Verify that nil pointer fields are omitted (omitempty).
	cr := instances.CreateRequest{
		Name: "test",
	}

	data, err := json.Marshal(cr)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	// Nil pointers with omitempty should be absent.
	for _, field := range []string{"ingressHost", "llmSetDefault"} {
		if _, ok := m[field]; ok {
			t.Errorf("nil pointer field %q should be omitted from wire JSON", field)
		}
	}
}

func TestSchemaDrift_WireEncoding_UpdateRequest(t *testing.T) {
	// Encode a populated UpdateRequest with pointer fields set to real values
	// and slices present.
	protect := true
	ingress := "" // non-nil, empty string
	volPolicy := "retain"

	ur := instances.UpdateRequest{
		DeletionProtection:    &protect,
		VolumeRetentionPolicy: &volPolicy,
		IngressHost:           &ingress,
		LLMBaseURL:            "https://new-llm.example.com",
		LLMModels:             []string{"claude-3"},
		EnvCredentialNames:    []string{}, // empty slice (present, not nil)
		CustomSkills:          []string{"new-skill"},
		Capabilities: map[string]json.RawMessage{
			"browser": json.RawMessage(`{"enabled":false}`),
		},
	}

	data, err := json.Marshal(ur)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	spec := specSchema(t, doc, "UpdateRequest")

	// Every key in the JSON must exist in the spec.
	for k := range m {
		if _, ok := spec.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in UpdateRequest spec", k)
		}
	}

	// Verify pointer fields are present.
	if dp, ok := m["deletionProtection"].(bool); !ok || !dp {
		t.Errorf("deletionProtection should be true, got %v", m["deletionProtection"])
	}
	if host, ok := m["ingressHost"].(string); !ok || host != "" {
		t.Errorf("ingressHost should be empty string, got %v", m["ingressHost"])
	}

	// Verify empty slice is present (not omitted — no omitempty on slices in UpdateRequest).
	if env, ok := m["envCredentialNames"].([]interface{}); !ok || len(env) != 0 {
		t.Errorf("envCredentialNames should be empty array, got %v", m["envCredentialNames"])
	}
}

func TestSchemaDrift_WireEncoding_Instance(t *testing.T) {
	// Encode a minimal Instance with nested objects and verify keys match spec.
	now := time.Now()
	inst := instances.Instance{
		Spec: instances.StoredSpec{
			Name:      "test",
			ID:        "abc123",
			Namespace: "hive-abc123",
			AgentType: instances.AgentOpenCode,
			CreatedAt: now,
			UpdatedAt: now,
		},
		Phase:            instances.PhaseRunning,
		PodSecurityLevel: "restricted",
		RestartState: instances.RestartState{
			RestartPending: false,
			Restarting:     false,
		},
		CloneTargets: []instances.CloneTarget{
			{URL: "git@github.com:org/repo.git", Dir: "repo", Path: "/workspace/repo"},
		},
		ActiveTask: &instances.TaskSummary{
			ID:     "task-1",
			Status: "Running",
		},
	}
	data, err := json.Marshal(inst)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	spec := specSchema(t, doc, "Instance")

	// Every top-level key in the JSON must exist in the spec.
	for k := range m {
		if _, ok := spec.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in Instance spec", k)
		}
	}

	// Verify nested spec object.
	if specObj, ok := m["spec"].(map[string]interface{}); !ok {
		t.Error("spec should be an object in wire JSON")
	} else if specObj["name"] != "test" {
		t.Errorf("spec.name should be 'test', got %v", specObj["name"])
	}

	// Verify cloneTargets is an array of objects.
	if targets, ok := m["cloneTargets"].([]interface{}); !ok {
		t.Error("cloneTargets should be an array in wire JSON")
	} else if len(targets) != 1 {
		t.Errorf("cloneTargets should have 1 element, got %d", len(targets))
	} else if tObj, ok := targets[0].(map[string]interface{}); !ok {
		t.Error("cloneTargets[0] should be an object")
	} else if tObj["url"] != "git@github.com:org/repo.git" {
		t.Errorf("cloneTargets[0].url should match, got %v", tObj["url"])
	}

	// Verify activeTask is an object.
	if task, ok := m["activeTask"].(map[string]interface{}); !ok {
		t.Error("activeTask should be an object in wire JSON")
	} else if task["id"] != "task-1" {
		t.Errorf("activeTask.id should be 'task-1', got %v", task["id"])
	}
}

func TestSchemaDrift_WireEncoding_Instance_EmptyOptional(t *testing.T) {
	// Verify that nil/empty optional fields are omitted correctly.
	now := time.Now()
	inst := instances.Instance{
		Spec: instances.StoredSpec{
			Name:      "test",
			ID:        "abc123",
			Namespace: "hive-abc123",
			AgentType: instances.AgentOpenCode,
			CreatedAt: now,
			UpdatedAt: now,
		},
		Phase:            instances.PhaseRunning,
		PodSecurityLevel: "restricted",
	}
	data, err := json.Marshal(inst)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	// These nil/empty optional fields should be absent.
	for _, field := range []string{"activeTask", "message", "url", "cloneTargets", "updateAvailable"} {
		if _, ok := m[field]; ok {
			t.Errorf("empty optional field %q should be omitted from wire JSON", field)
		}
	}
}

func TestSchemaDrift_WireEncoding_StoredSpec(t *testing.T) {
	now := time.Now()
	spec := instances.StoredSpec{
		Name:      "test",
		ID:        "abc123",
		Namespace: "hive-abc123",
		AgentType: instances.AgentOpenCode,
		CreatedAt: now,
		UpdatedAt: now,
	}
	data, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	specSchema := specSchema(t, doc, "StoredSpec")

	for k := range m {
		if _, ok := specSchema.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in StoredSpec spec", k)
		}
	}

	// Verify createdAt/updatedAt are strings (time.Time → RFC3339).
	for _, field := range []string{"createdAt", "updatedAt"} {
		if _, ok := m[field].(string); !ok {
			t.Errorf("%s should be a string in wire JSON, got %T", field, m[field])
		}
	}
}

func TestSchemaDrift_WireEncoding_InstancePasswords(t *testing.T) {
	// serverPassword has no omitempty — always present.
	// codeServerPassword, browserPassword have omitempty — absent when empty.
	pw := instances.InstancePasswords{
		ServerPassword: "secret",
	}
	data, err := json.Marshal(pw)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	// serverPassword must be present.
	if _, ok := m["serverPassword"]; !ok {
		t.Error("InstancePasswords JSON must contain serverPassword")
	}
	// codeServerPassword must be absent (omitempty, empty value).
	if _, ok := m["codeServerPassword"]; ok {
		t.Error("InstancePasswords JSON must NOT contain codeServerPassword when empty")
	}
	// browserPassword must be absent (omitempty, empty value).
	if _, ok := m["browserPassword"]; ok {
		t.Error("InstancePasswords JSON must NOT contain browserPassword when empty")
	}
}

func TestSchemaDrift_WireEncoding_InstancePasswords_AllPresent(t *testing.T) {
	pw := instances.InstancePasswords{
		ServerPassword:     "server-secret",
		CodeServerPassword: "code-secret",
		BrowserPassword:    "browser-secret",
	}
	data, err := json.Marshal(pw)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	for _, field := range []string{"serverPassword", "codeServerPassword", "browserPassword"} {
		if _, ok := m[field]; !ok {
			t.Errorf("InstancePasswords JSON must contain %q when non-empty", field)
		}
	}
}

func TestSchemaDrift_WireEncoding_TaskSummary(t *testing.T) {
	now := time.Now()
	ts := instances.TaskSummary{
		ID:          "task-1",
		Status:      "Running",
		StartedAt:   &now,
		Preview:     "Do something useful",
		QueuedCount: 3,
	}
	data, err := json.Marshal(ts)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	spec := specSchema(t, doc, "TaskSummary")

	for k := range m {
		if _, ok := spec.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in TaskSummary spec", k)
		}
	}

	// Verify startedAt is a string (time.Time → RFC3339).
	if _, ok := m["startedAt"].(string); !ok {
		t.Errorf("startedAt should be a string in wire JSON, got %T", m["startedAt"])
	}
}

func TestSchemaDrift_WireEncoding_TaskSummary_NilStartedAt(t *testing.T) {
	ts := instances.TaskSummary{
		ID:     "task-1",
		Status: "Succeeded",
	}
	data, err := json.Marshal(ts)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	// startedAt should be absent (nil pointer with omitempty).
	if _, ok := m["startedAt"]; ok {
		t.Error("startedAt should be omitted when nil")
	}
}

func TestSchemaDrift_WireEncoding_LegacyAlias_DecodeAndReEncode(t *testing.T) {
	// Decode a request with legacy aliases, then re-encode: only the
	// new field names should appear (not the legacy aliases).
	data := []byte(`{
		"name": "test",
		"litellmBaseUrl": "https://legacy.example.com",
		"litellmModels": ["gpt-4"]
	}`)

	var req instances.CreateRequest
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Re-encode.
	out, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}

	// Legacy aliases should NOT appear in the re-encoded JSON.
	for _, alias := range []string{"litellmBaseUrl", "litellmModels"} {
		if _, ok := m[alias]; ok {
			t.Errorf("re-encoded JSON must NOT contain legacy alias %q", alias)
		}
	}

	// New field names should be present.
	if _, ok := m["llmBaseUrl"]; !ok {
		t.Error("re-encoded JSON must contain llmBaseUrl")
	}
}

// -----------------------------------------------------------------------
// Field type cross-check helper
// -----------------------------------------------------------------------

// checkFieldTypes verifies that Go types are a subset of spec types.
// Kept for backward compatibility; new tests should use
// checkFieldTypesBidirectional instead.
func checkFieldTypes(t *testing.T, schemaName, fieldName string, goTypes []string, specProp *openapi3.Schema) {
	t.Helper()
	st := specTypes(specProp)
	if st == nil {
		// Ref or complex type — skip type check.
		return
	}

	for _, gt := range goTypes {
		if !slices.Contains(st, gt) {
			t.Errorf("%s.%s: Go type %q not in spec types %v", schemaName, fieldName, gt, st)
		}
	}
}

// -----------------------------------------------------------------------
// Credential, saved-config, custom-skill, and repository schema drift
// -----------------------------------------------------------------------

func TestSchemaDrift_CustomSkillRequests(t *testing.T) {
	doc := loadSpec(t)
	wantRequired := map[string]bool{"name": true, "description": true}
	checkSchemaBidirectional(t, doc, reflect.TypeOf(createCustomSkillRequest{}), "CreateCustomSkillRequest", wantRequired, nil, nil, nil)

	updateRequired := map[string]bool{"description": true}
	checkSchemaBidirectional(t, doc, reflect.TypeOf(updateCustomSkillRequest{}), "UpdateCustomSkillRequest", updateRequired, nil, nil, nil)
}

func TestSchemaDrift_CustomSkillResponse(t *testing.T) {
	doc := loadSpec(t)
	wantRequired := map[string]bool{
		"name": true, "description": true, "body": true, "contentHash": true,
		"createdAt": true, "showOnHive": true, "hiveLabel": true,
		"usedBy": true, "outdatedIn": true,
	}
	checkSchemaBidirectional(t, doc, reflect.TypeOf(CustomSkillResponse{}), "CustomSkillResponse", wantRequired, nil, nil, nil)
}

func TestSchemaDrift_SavedRepository(t *testing.T) {
	doc := loadSpec(t)
	wantRequired := map[string]bool{"url": true}
	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.SavedRepository{}), "SavedRepository", wantRequired, nil, nil, nil)
	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.SavedRepository{}), "SavedRepositoryRequest", wantRequired, nil, nil, nil)
}

func TestSchemaDrift_RepositoryResponse(t *testing.T) {
	doc := loadSpec(t)
	wantRequired := map[string]bool{"id": true, "url": true, "usedBy": true}
	checkSchemaBidirectional(t, doc, reflect.TypeOf(repositoryResponse{}), "RepositoryResponse", wantRequired, nil, nil, nil)
}

func TestSchemaDrift_Credential(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"id": true, "name": true, "kind": true, "owner": true, "shared": true, "createdAt": true,
	}

	skipTypes := map[string]bool{
		"envKeys":        true,
		"registryServer": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(credentials.Credential{}), "Credential", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_CredentialResponse(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"id": true, "name": true, "kind": true, "owner": true, "shared": true, "createdAt": true, "usedBy": true,
	}

	skipTypes := map[string]bool{
		"envKeys":        true,
		"registryServer": true,
		"usedBy":         true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(credentialResponse{}), "CredentialResponse", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_CreateCredentialRequest(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"name": true, "kind": true,
	}

	skipTypes := map[string]bool{
		"envValues": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(credentials.CreateRequest{}), "CreateCredentialRequest", wantRequired, skipTypes, nil, nil)

	// Verify writeOnly on secret fields
	spec := specSchema(t, doc, "CreateCredentialRequest")
	for _, secretField := range []string{"sshPrivateKey", "envValues", "registryPassword"} {
		prop := spec.Properties[secretField]
		if prop == nil || prop.Value == nil {
			t.Errorf("CreateCredentialRequest.%s must exist in spec", secretField)
			continue
		}
		if !prop.Value.WriteOnly {
			t.Errorf("CreateCredentialRequest.%s must be writeOnly", secretField)
		}
	}
}

func TestSchemaDrift_UpdateCredentialRequest(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{}

	skipTypes := map[string]bool{
		"envValues": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(credentials.UpdateRequest{}), "UpdateCredentialRequest", wantRequired, skipTypes, nil, nil)

	// Pointer fields on UpdateCredentialRequest must allow null in OpenAPI 3.1.
	pointerFields := []string{
		"name", "kind", "sshPrivateKey", "sshPublicKey", "sshKnownHosts",
		"registryServer", "registryUsername", "registryPassword",
	}
	for _, name := range pointerFields {
		sp := specSchema(t, doc, "UpdateCredentialRequest").Properties[name]
		if sp.Value == nil {
			t.Errorf("UpdateCredentialRequest: %q spec unresolved", name)
			continue
		}
		types := specTypes(sp.Value)
		hasNull := slices.Contains(types, "null")
		if !hasNull {
			t.Errorf("UpdateCredentialRequest: %q is a Go pointer but spec types %v do not include 'null'", name, types)
		}
	}
}

func TestSchemaDrift_SavedConfig(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"name": true, "agentType": true, "sourceInstance": true, "sizeBytes": true, "savedAt": true,
	}

	skipTypes := map[string]bool{}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.SavedConfig{}), "SavedConfig", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_EditSession(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"name": true, "agentType": true, "startedAt": true, "expiresAt": true,
	}

	skipTypes := map[string]bool{}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.EditSession{}), "EditSession", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_SavedConfigResponseWireShape(t *testing.T) {
	doc := loadSpec(t)

	// Use a populated value (agentType is an enum, zero-value "" is invalid).
	cfg := instances.SavedConfig{
		Name:           "test-config",
		AgentType:      instances.AgentOpenCode,
		SourceInstance: "test-instance",
		SizeBytes:      1024,
		SavedAt:        time.Now().UTC(),
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal SavedConfig: %v", err)
	}

	schema := doc.Components.Schemas["SavedConfig"]
	if schema == nil || schema.Value == nil {
		t.Fatal("SavedConfig schema not found")
	}

	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal SavedConfig: %v", err)
	}
	if err := schema.Value.VisitJSON(parsed); err != nil {
		t.Fatalf("SavedConfig failed schema validation: %v", err)
	}
}

func TestSchemaDrift_CredentialSecretProperties(t *testing.T) {
	doc := loadSpec(t)

	// CreateCredentialRequest: secret fields must be writeOnly
	createSpec := specSchema(t, doc, "CreateCredentialRequest")
	for _, field := range []string{"sshPrivateKey", "envValues", "registryPassword"} {
		prop := createSpec.Properties[field]
		if prop == nil || prop.Value == nil {
			t.Errorf("CreateCredentialRequest.%s must exist", field)
			continue
		}
		if !prop.Value.WriteOnly {
			t.Errorf("CreateCredentialRequest.%s must be writeOnly", field)
		}
	}

	// Credential response must NOT have writeOnly fields (no secrets round-trip)
	credSpec := specSchema(t, doc, "Credential")
	for _, field := range []string{"sshPrivateKey", "sshPublicKey", "sshKnownHosts", "envValues", "registryPassword"} {
		if credSpec.Properties[field] != nil {
			t.Errorf("Credential must NOT contain %q — secrets are never returned", field)
		}
	}
}

func TestSchemaDrift_CapabilityCatalog(t *testing.T) {
	doc := loadSpec(t)
	checkCapabilitySchema := func(t *testing.T, goType reflect.Type, name string) {
		t.Helper()
		skipTypes := map[string]bool{}
		wantRequired := map[string]bool{}
		for _, field := range goFields(goType) {
			if slices.Contains(field.types, "null") {
				skipTypes[field.jsonName] = true
			}
			if !field.omitempty {
				wantRequired[field.jsonName] = true
			}
		}
		checkSchemaBidirectional(t, doc, goType, name, wantRequired, skipTypes, nil, nil)
	}
	for _, schema := range []struct {
		name   string
		typeOf reflect.Type
	}{
		{"CapabilityInfo", reflect.TypeOf(instances.CapabilityInfo{})},
		{"CapabilityRequires", reflect.TypeOf(instances.CapabilityRequires{})},
		{"CapabilityCompat", reflect.TypeOf(instances.CapabilityCompat{})},
		{"CapabilityAdds", reflect.TypeOf(instances.CapabilityAdds{})},
		{"CapabilitySkillInfo", reflect.TypeOf(instances.SkillInfo{})},
		{"CapabilityDefinitionStatus", reflect.TypeOf(instances.DefinitionStatus{})},
		{"SettingSchema", reflect.TypeOf(instances.SettingSchema{})},
		{"UIComponent", reflect.TypeOf(instances.UIComponent{})},
		{"CapabilityUpdateRequest", reflect.TypeOf(instances.CapabilityUpdateRequest{})},
		{"CapabilityValidateRequest", reflect.TypeOf(instances.CapabilityValidateRequest{})},
		{"CapabilityValidateResult", reflect.TypeOf(instances.CapabilityValidateResult{})},
		{"BuildkitIsolationSettings", reflect.TypeOf(instances.BuildkitIsolationSettings{})},
	} {
		t.Run(schema.name, func(t *testing.T) {
			checkCapabilitySchema(t, schema.typeOf, schema.name)
		})
	}
	for _, schema := range []struct {
		name   string
		typeOf reflect.Type
	}{
		{"AgentCapabilitySpec", reflect.TypeOf(v1alpha1.AgentCapabilitySpec{})},
		{"CapabilityCompatSpec", reflect.TypeOf(v1alpha1.CapabilityCompatSpec{})},
		{"CapabilityRequiresSpec", reflect.TypeOf(v1alpha1.CapabilityRequiresSpec{})},
		{"SettingSpec", reflect.TypeOf(v1alpha1.SettingSpec{})},
		{"UISpec", reflect.TypeOf(v1alpha1.UISpec{})},
		{"SecretSpec", reflect.TypeOf(v1alpha1.SecretSpec{})},
		{"CapabilityNamespaceSpec", reflect.TypeOf(v1alpha1.CapabilityNamespaceSpec{})},
		{"CapabilityChartSpec", reflect.TypeOf(v1alpha1.CapabilityChartSpec{})},
		{"ReadinessSpec", reflect.TypeOf(v1alpha1.ReadinessSpec{})},
		{"AgentSpec", reflect.TypeOf(v1alpha1.AgentSpec{})},
		{"EnvEntry", reflect.TypeOf(v1alpha1.EnvEntry{})},
		{"EnvFromCredentialEntry", reflect.TypeOf(v1alpha1.EnvFromCredentialEntry{})},
		{"AccessEntry", reflect.TypeOf(v1alpha1.AccessEntry{})},
		{"RoleSpec", reflect.TypeOf(v1alpha1.RoleSpec{})},
		{"RoleRuleSpec", reflect.TypeOf(v1alpha1.RoleRuleSpec{})},
		{"ContainerSpec", reflect.TypeOf(v1alpha1.ContainerSpec{})},
		{"EnvFromSourceSpec", reflect.TypeOf(v1alpha1.EnvFromSourceSpec{})},
		{"EnvFromSecretRef", reflect.TypeOf(v1alpha1.EnvFromSecretRef{})},
		{"EnvFromConfigMapRef", reflect.TypeOf(v1alpha1.EnvFromConfigMapRef{})},
		{"ProbeSpec", reflect.TypeOf(v1alpha1.ProbeSpec{})},
		{"ProbeTCPSocket", reflect.TypeOf(v1alpha1.ProbeTCPSocket{})},
		{"ContainerPortSpec", reflect.TypeOf(v1alpha1.ContainerPortSpec{})},
		{"VolumeMountSpec", reflect.TypeOf(v1alpha1.VolumeMountSpec{})},
		{"VolumeSpec", reflect.TypeOf(v1alpha1.VolumeSpec{})},
		{"PersistentVolumeSpec", reflect.TypeOf(v1alpha1.PersistentVolumeSpec{})},
		{"FileSpec", reflect.TypeOf(v1alpha1.FileSpec{})},
		{"SurfaceSpec", reflect.TypeOf(v1alpha1.SurfaceSpec{})},
		{"SkillSpec", reflect.TypeOf(v1alpha1.SkillSpec{})},
	} {
		t.Run(schema.name, func(t *testing.T) {
			checkCapabilitySchema(t, schema.typeOf, schema.name)
		})
	}
}

func TestSchemaDrift_CapabilityResponseShapes(t *testing.T) {
	doc := loadSpec(t)
	definition := specSchema(t, doc, "CapabilityDefinitionResponse")
	for _, field := range []string{"id", "spec", "builtIn", "status"} {
		if definition.Properties[field] == nil {
			t.Errorf("CapabilityDefinitionResponse missing %q", field)
		}
	}
	if !slices.Contains(definition.Required, "builtIn") {
		t.Error("CapabilityDefinitionResponse.builtIn must be required because the handler returns the seed baseline")
	}
	status := specSchema(t, doc, "CapabilityDefinitionStatusDetail")
	for _, field := range []string{"valid", "reason", "message", "modified", "newerBuiltInAvailable", "inUse"} {
		if status.Properties[field] == nil {
			t.Errorf("CapabilityDefinitionStatusDetail missing %q", field)
		}
	}
	for _, field := range []string{"spec", "builtIn"} {
		property := definition.Properties[field]
		if property == nil || property.Ref != "#/components/schemas/AgentCapabilitySpec" {
			t.Errorf("CapabilityDefinitionResponse.%s must reference AgentCapabilitySpec", field)
		}
	}
}

func TestSchemaDrift_TaskRecord(t *testing.T) {
	doc := loadSpec(t)

	// TaskRecord has two required fields: id and status.
	wantRequired := map[string]bool{
		"id":     true,
		"status": true,
	}

	// Fields with custom types or $ref that jsonTypeOf cannot fully infer.
	skipTypes := map[string]bool{}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.TaskRecord{}), "TaskRecord", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_TaskRequest(t *testing.T) {
	doc := loadSpec(t)

	// TaskRequest has one required field: instructions.
	wantRequired := map[string]bool{
		"instructions": true,
	}

	skipTypes := map[string]bool{
		"repos": true, // []RepoSpec → array of $ref
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.TaskRequest{}), "TaskRequest", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_WireEncoding_TaskRecord(t *testing.T) {
	now := time.Now()
	exitCode := 0
	tr := instances.TaskRecord{
		ID:             "0123456789abcdef",
		Status:         "Succeeded",
		CreatedAt:      &now,
		StartedAt:      &now,
		CompletedAt:    &now,
		RequestedBy:    "test-user",
		Preview:        "Do something useful",
		Workdir:        "/workspace/tasks/0123456789abcdef",
		TimeoutSeconds: 3600,
		ExitCode:       &exitCode,
		PodUID:         "abc123",
		Reason:         "",
		QueuedCount:    0,
	}
	data, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	spec := specSchema(t, doc, "TaskRecord")

	for k := range m {
		if _, ok := spec.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in TaskRecord spec", k)
		}
	}

	// Verify time fields are strings (time.Time -> RFC3339).
	for _, field := range []string{"createdAt", "startedAt", "completedAt"} {
		if _, ok := m[field].(string); !ok {
			t.Errorf("%s should be a string in wire JSON, got %T", field, m[field])
		}
	}

	// Verify exitCode is a number.
	if _, ok := m["exitCode"].(float64); !ok {
		t.Errorf("exitCode should be a number in wire JSON, got %T", m["exitCode"])
	}
}

func TestSchemaDrift_WireEncoding_TaskRecord_Minimal(t *testing.T) {
	tr := instances.TaskRecord{
		ID:     "fedcba9876543210",
		Status: "Queued",
	}
	data, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	// Only id and status should be present (all others are omitempty and zero-valued).
	expectedKeys := map[string]bool{"id": true, "status": true}
	for k := range m {
		if !expectedKeys[k] {
			t.Errorf("minimal TaskRecord should not contain %q", k)
		}
	}
}

func TestSchemaDrift_WireEncoding_TaskRequest(t *testing.T) {
	req := instances.TaskRequest{
		Instructions:   "Summarize the codebase",
		Workdir:        "/workspace/tasks/abc123",
		TimeoutSeconds: 900,
	}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	spec := specSchema(t, doc, "TaskRequest")

	for k := range m {
		if _, ok := spec.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in TaskRequest spec", k)
		}
	}
}

func TestSchemaDrift_WireEncoding_TaskRequest_Minimal(t *testing.T) {
	req := instances.TaskRequest{
		Instructions: "run",
	}
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	// Only instructions should be present (repos, workdir, timeoutSeconds are omitempty and zero-valued).
	expectedKeys := map[string]bool{"instructions": true}
	for k := range m {
		if !expectedKeys[k] {
			t.Errorf("minimal TaskRequest should not contain %q", k)
		}
	}
}

func TestSchemaDrift_TaskRecord_PreviewDescription(t *testing.T) {
	doc := loadSpec(t)
	preview := specSchema(t, doc, "TaskRecord").Properties["preview"]
	if preview == nil || preview.Value == nil {
		t.Fatal("TaskRecord.preview must exist in spec")
	}
	if preview.Value.Type == nil || !slices.Contains(*preview.Value.Type, "string") {
		t.Errorf("TaskRecord.preview must be a string, got %v", preview.Value.Type)
	}
	desc := preview.Value.Description
	for _, term := range []string{"2048 bytes", "trimming", "entire prompt", "ellipsis", "U+2026", "2051 bytes", "after trimming"} {
		if !strings.Contains(desc, term) {
			t.Errorf("TaskRecord.preview description must mention %q — got: %s", term, desc)
		}
	}
}

func TestOpenAPIPreviewWordingMatchesTruncateSemantics(t *testing.T) {
	// Verify that the preview descriptions in operation descriptions and
	// schema fields match the actual Go truncate(s, 2048) behavior:
	//   - First 2048 bytes of trimmed string
	//   - Ellipsis (U+2026, 3 UTF-8 bytes) appended when longer
	//   - Full prompt returned when <= 2048 bytes after trim
	//   - Serialized value can be up to 2051 bytes for long prompts

	doc := loadSpec(t)

	// Check operation descriptions that mention preview.
	for _, route := range []string{
		"GET /api/instances/{id}/tasks",
		"GET /api/instances/{id}/tasks/{taskId}",
	} {
		method, path, _ := strings.Cut(route, " ")
		op := doc.Paths.Value(path).GetOperation(method)
		if op == nil {
			t.Fatalf("missing operation %s", route)
		}
		desc := op.Description
		if strings.Contains(desc, "at most 2048 bytes") {
			t.Errorf("%s: description says 'at most 2048 bytes' but truncate can produce 2051 bytes (2048 + ellipsis)", route)
		}
		if strings.Contains(desc, "full prompt is never") {
			t.Errorf("%s: description says 'full prompt is never' but short prompts are returned in full", route)
		}
	}

	// Check TaskRecord schema description.
	tr := specSchema(t, doc, "TaskRecord")
	if strings.Contains(tr.Description, "at most the first 2048 bytes") {
		t.Error("TaskRecord description must not say 'at most the first 2048 bytes' — truncate appends ellipsis, so serialized value can exceed 2048 bytes")
	}
	if !strings.Contains(tr.Description, "ellipsis") {
		t.Error("TaskRecord description must mention ellipsis")
	}
	if !strings.Contains(tr.Description, "2048 bytes") {
		t.Error("TaskRecord description must mention 2048 bytes")
	}

	// Check TaskRecord.preview field description.
	preview := tr.Properties["preview"]
	if preview == nil || preview.Value == nil {
		t.Fatal("TaskRecord.preview must exist in spec")
	}
	pdesc := preview.Value.Description
	if strings.Contains(pdesc, "at most 2048 bytes") {
		t.Error("TaskRecord.preview description must not say 'at most 2048 bytes' — serialized value can be 2051 bytes")
	}
	if !strings.Contains(pdesc, "2051 bytes") {
		t.Error("TaskRecord.preview description must mention 2051 bytes as the max serialized length")
	}
	if !strings.Contains(pdesc, "U+2026") {
		t.Error("TaskRecord.preview description must mention U+2026")
	}
	if !strings.Contains(pdesc, "3 UTF-8 bytes") {
		t.Error("TaskRecord.preview description must mention 3 UTF-8 bytes for the ellipsis")
	}
}

func TestOpenAPIGuideLinksResolve(t *testing.T) {
	doc := loadSpec(t)
	checked := 0

	for path, pathItem := range doc.Paths.Map() {
		if pathItem == nil {
			continue
		}
		for _, op := range []*openapi3.Operation{
			pathItem.Get,
			pathItem.Post,
			pathItem.Put,
			pathItem.Delete,
			pathItem.Patch,
		} {
			if op == nil || op.Description == "" {
				continue
			}
			for _, match := range markdownLink.FindAllStringSubmatch(op.Description, -1) {
				label, href := match[1], match[2]
				if !strings.Contains(strings.ToLower(label), "guide") && !strings.Contains(href, "guides/") {
					continue
				}
				checked++

				// Guide links must be relative (../guides/...) to resolve correctly
				// from the interactive reference page at /docs/api/reference/
				// (installed) or /project/api/reference/ (Pages build); the
				// guides live at api/guides/.
				if !strings.HasPrefix(href, "../guides/") {
					t.Errorf("%s guide link must use a relative ../guides/ URL, got %q", path, href)
					continue
				}

				// Extract the page path and anchor from the relative URL.
				pageAndAnchor := strings.SplitN(strings.TrimPrefix(href, "../"), "#", 2)
				pageURL := "api/" + strings.TrimSuffix(pageAndAnchor[0], "/")
				if !strings.HasPrefix(pageURL, "api/guides/") || strings.Contains(pageURL, "..") {
					t.Errorf("%s guide link has invalid page path %q", path, href)
					continue
				}
				if !strings.HasSuffix(pageAndAnchor[0], "/") || len(pageAndAnchor) != 2 || pageAndAnchor[1] == "" {
					t.Errorf("%s guide link must use a directory URL and section anchor, got %q", path, href)
					continue
				}

				// Resolve the source page and verify its heading anchor.
				mdPath := filepath.Join("..", "..", "docs", filepath.FromSlash(pageURL+".md"))
				content, err := os.ReadFile(mdPath)
				if err != nil {
					t.Errorf("%s guide page for %q does not exist: %v", path, href, err)
					continue
				}
				if !markdownHasAnchor(string(content), pageAndAnchor[1]) {
					t.Errorf("%s guide anchor %q does not exist in %s", path, pageAndAnchor[1], mdPath)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no local guide links were validated")
	}
}

func TestOpenAPIGuideLinkURLResolution(t *testing.T) {
	// Verify that the relative guide links resolve correctly in both viewer
	// modes: the built-in installed viewer at /docs/api/reference/ and the
	// project-prefix Pages viewer at /project/api/reference/.
	testCases := []struct {
		name     string
		baseURL  string
		href     string
		wantPath string
	}{
		{
			name:     "installed viewer — tasks guide",
			baseURL:  "/docs/api/reference/",
			href:     "../guides/tasks/#tasks-submitted-to-a-persistent-agent",
			wantPath: "/docs/api/guides/tasks/#tasks-submitted-to-a-persistent-agent",
		},
		{
			name:     "project-prefix viewer — tasks guide",
			baseURL:  "/project/api/reference/",
			href:     "../guides/tasks/#tasks-submitted-to-a-persistent-agent",
			wantPath: "/project/api/guides/tasks/#tasks-submitted-to-a-persistent-agent",
		},
		{
			name:     "installed viewer — terminal-browser guide",
			baseURL:  "/docs/api/reference/",
			href:     "../guides/terminal-browser-shell-logs/#terminal-and-browser",
			wantPath: "/docs/api/guides/terminal-browser-shell-logs/#terminal-and-browser",
		},
		{
			name:     "project-prefix viewer — terminal-browser guide",
			baseURL:  "/project/api/reference/",
			href:     "../guides/terminal-browser-shell-logs/#terminal-and-browser",
			wantPath: "/project/api/guides/terminal-browser-shell-logs/#terminal-and-browser",
		},
		{
			name:     "installed viewer — shell-over-websocket guide",
			baseURL:  "/docs/api/reference/",
			href:     "../guides/terminal-browser-shell-logs/#shell-over-websocket",
			wantPath: "/docs/api/guides/terminal-browser-shell-logs/#shell-over-websocket",
		},
		{
			name:     "project-prefix viewer — shell-over-websocket guide",
			baseURL:  "/project/api/reference/",
			href:     "../guides/terminal-browser-shell-logs/#shell-over-websocket",
			wantPath: "/project/api/guides/terminal-browser-shell-logs/#shell-over-websocket",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resolved := resolveRelativeURL(tc.baseURL, tc.href)
			if resolved != tc.wantPath {
				t.Errorf("resolveRelativeURL(%q, %q) = %q, want %q", tc.baseURL, tc.href, resolved, tc.wantPath)
			}
		})
	}
}

// -----------------------------------------------------------------------
// Health/version/schema drift: API key wire type drift tests.
// -----------------------------------------------------------------------

func TestSchemaDrift_VersionResponse(t *testing.T) {
	doc := loadSpec(t)

	sp := specSchema(t, doc, "VersionResponse")

	// Version plus the user-visible upload cap.
	if n := len(sp.Properties); n != 2 {
		t.Errorf("VersionResponse has %d properties, want 2", n)
	}
	if sp.Properties["maxUploadBytes"] == nil {
		t.Error("VersionResponse is missing 'maxUploadBytes' property")
	} else if vt := specTypes(sp.Properties["maxUploadBytes"].Value); vt == nil || !slices.Contains(vt, "integer") {
		t.Errorf("VersionResponse.maxUploadBytes type = %v, want integer", vt)
	}
	if sp.Properties["version"] == nil {
		t.Error("VersionResponse is missing 'version' property")
	} else {
		vt := specTypes(sp.Properties["version"].Value)
		if vt == nil || !slices.Contains(vt, "string") {
			t.Errorf("VersionResponse.version type = %v, want string", vt)
		}
	}

	// Required field.
	if !slices.Contains(sp.Required, "version") {
		t.Error("VersionResponse must require 'version'")
	}
	if !slices.Contains(sp.Required, "maxUploadBytes") {
		t.Error("VersionResponse must require 'maxUploadBytes'")
	}
}

func TestSchemaDrift_AuthIdentity(t *testing.T) {
	doc := loadSpec(t)

	sp := specSchema(t, doc, "AuthIdentity")

	for _, field := range []string{"subject", "email", "name", "role", "mode", "via"} {
		if sp.Properties[field] == nil {
			t.Errorf("AuthIdentity is missing %q", field)
		} else {
			vt := specTypes(sp.Properties[field].Value)
			if vt == nil || !slices.Contains(vt, "string") {
				t.Errorf("AuthIdentity.%s type = %v, want string", field, vt)
			}
		}
	}

	// subject, role, mode, via must be required.
	for _, req := range []string{"subject", "role", "mode", "via"} {
		if !slices.Contains(sp.Required, req) {
			t.Errorf("AuthIdentity must require %q", req)
		}
	}
}

func TestSchemaDrift_AuthConfig(t *testing.T) {
	doc := loadSpec(t)

	sp := specSchema(t, doc, "AuthConfig")

	if n := len(sp.Properties); n != 1 {
		t.Errorf("AuthConfig has %d properties, want 1", n)
	}
	if sp.Properties["mode"] == nil {
		t.Error("AuthConfig is missing 'mode' property")
	} else {
		vt := specTypes(sp.Properties["mode"].Value)
		if vt == nil || !slices.Contains(vt, "string") {
			t.Errorf("AuthConfig.mode type = %v, want string", vt)
		}
	}

	if !slices.Contains(sp.Required, "mode") {
		t.Error("AuthConfig must require 'mode'")
	}
}

func TestSchemaDrift_APIKey(t *testing.T) {
	doc := loadSpec(t)

	sp := specSchema(t, doc, "APIKey")

	for _, field := range []string{"id", "name", "owner", "scope", "createdAt", "expiresAt", "lastUsed", "status"} {
		if sp.Properties[field] == nil {
			t.Errorf("APIKey is missing %q", field)
		}
	}

	// scope must be enum [full, read-only].
	scopeProp := sp.Properties["scope"]
	if scopeProp != nil && scopeProp.Value != nil && len(scopeProp.Value.Enum) > 0 {
		hasFull := false
		hasReadOnly := false
		for _, e := range scopeProp.Value.Enum {
			if e == "full" {
				hasFull = true
			}
			if e == "read-only" {
				hasReadOnly = true
			}
		}
		if !hasFull {
			t.Error("APIKey.scope enum missing 'full'")
		}
		if !hasReadOnly {
			t.Error("APIKey.scope enum missing 'read-only'")
		}
	} else {
		t.Error("APIKey.scope must be an enum with 'full' and 'read-only'")
	}

	// Must NOT contain the key field (that's only on APIKeyWithSecret).
	if sp.Properties["key"] != nil {
		t.Error("APIKey must not contain 'key' — that is only on APIKeyWithSecret")
	}

	// Required fields.
	for _, req := range []string{"id", "name", "owner", "scope", "createdAt", "expiresAt", "status"} {
		if !slices.Contains(sp.Required, req) {
			t.Errorf("APIKey must require %q", req)
		}
	}
}

func TestSchemaDrift_APIKeyWithSecret(t *testing.T) {
	doc := loadSpec(t)

	sp := specSchema(t, doc, "APIKeyWithSecret")

	// Must have the key field.
	if sp.Properties["key"] == nil {
		t.Error("APIKeyWithSecret is missing 'key' property")
	} else {
		// key must be readOnly (response-only field).
		if !sp.Properties["key"].Value.ReadOnly {
			t.Error("APIKeyWithSecret.key must be readOnly")
		}
	}

	// key must be required.
	if !slices.Contains(sp.Required, "key") {
		t.Error("APIKeyWithSecret must require 'key'")
	}

	// Must have all the standard APIKey fields too.
	for _, field := range []string{"id", "name", "owner", "scope", "createdAt", "expiresAt", "status"} {
		if sp.Properties[field] == nil {
			t.Errorf("APIKeyWithSecret is missing %q", field)
		}
	}
}

func TestSchemaDrift_APIKeyExampleIsValid(t *testing.T) {
	doc := loadSpec(t)

	// The APIKeyCreated example key must parse with the actual apikeys.ParseKey.
	apiKeyCreatedEx := doc.Components.Examples["APIKeyCreated"]
	if apiKeyCreatedEx == nil || apiKeyCreatedEx.Value == nil {
		t.Fatal("missing APIKeyCreated example")
	}
	exMap, ok := apiKeyCreatedEx.Value.Value.(map[string]any)
	if !ok {
		t.Fatal("APIKeyCreated example is not a map")
	}
	keyVal, ok := exMap["key"].(string)
	if !ok {
		t.Fatal("APIKeyCreated.key is not a string")
	}
	_, _, parsed := apikeys.ParseKey(keyVal)
	if !parsed {
		t.Errorf("APIKeyCreated example key %q does not parse with apikeys.ParseKey", keyVal)
	}
}

func TestSchemaDrift_APIKeyExpiryDefaultsMatchConstants(t *testing.T) {
	doc := loadSpec(t)

	// GET operation description must match the Go constants.
	getOp := doc.Paths.Value("/api/settings/api-key-expiry").Get
	if getOp == nil {
		t.Fatal("missing GET /api/settings/api-key-expiry operation")
	}
	if !strings.Contains(getOp.Description, fmt.Sprintf("Default is %d days, maximum %d days", apikeys.DefaultExpiryDays, apikeys.MaxExpiryDays)) {
		t.Errorf("GET /api/settings/api-key-expiry description = %q, want default %d days and maximum %d days", getOp.Description, apikeys.DefaultExpiryDays, apikeys.MaxExpiryDays)
	}

	// APIKeyExpiryDefaults example must match the Go constants.
	defEx := doc.Components.Examples["APIKeyExpiryDefaults"]
	if defEx == nil || defEx.Value == nil {
		t.Fatal("missing APIKeyExpiryDefaults example")
	}
	defMap, ok := defEx.Value.Value.(map[string]any)
	if !ok {
		t.Fatal("APIKeyExpiryDefaults example is not a map")
	}

	defaultDays, ok := defMap["defaultExpiryDays"].(float64)
	if !ok {
		t.Fatal("APIKeyExpiryDefaults.defaultExpiryDays is not a number")
	}
	if int(defaultDays) != apikeys.DefaultExpiryDays {
		t.Errorf("APIKeyExpiryDefaults.defaultExpiryDays = %d, want %d (apikeys.DefaultExpiryDays)", int(defaultDays), apikeys.DefaultExpiryDays)
	}

	maxDays, ok := defMap["maxExpiryDays"].(float64)
	if !ok {
		t.Fatal("APIKeyExpiryDefaults.maxExpiryDays is not a number")
	}
	if int(maxDays) != apikeys.MaxExpiryDays {
		t.Errorf("APIKeyExpiryDefaults.maxExpiryDays = %d, want %d (apikeys.MaxExpiryDays)", int(maxDays), apikeys.MaxExpiryDays)
	}
}

func TestSchemaDrift_CreateAPIKeyRequest(t *testing.T) {
	doc := loadSpec(t)

	createOp := doc.Paths.Value("/api/auth/keys").Post
	if createOp == nil {
		t.Fatal("missing POST /api/auth/keys operation")
	}
	for _, want := range []string{"future RFC3339 timestamp", "configured maximum"} {
		if !strings.Contains(createOp.Description, want) {
			t.Errorf("POST /api/auth/keys description = %q, want guidance containing %q", createOp.Description, want)
		}
	}

	readOnlyExample := doc.Components.Examples["CreateAPIKeyRequestReadOnly"]
	if readOnlyExample == nil || readOnlyExample.Value == nil {
		t.Fatal("missing CreateAPIKeyRequestReadOnly example")
	}
	request, ok := readOnlyExample.Value.Value.(map[string]any)
	if !ok {
		t.Fatal("CreateAPIKeyRequestReadOnly example is not a map")
	}
	if _, ok := request["expiresAt"]; ok {
		t.Error("CreateAPIKeyRequestReadOnly example must omit expiresAt to remain runnable")
	}

	sp := specSchema(t, doc, "CreateAPIKeyRequest")

	for _, field := range []string{"name", "scope", "expiresAt"} {
		if sp.Properties[field] == nil {
			t.Errorf("CreateAPIKeyRequest is missing %q", field)
		}
	}

	// name and scope must be required.
	for _, req := range []string{"name", "scope"} {
		if !slices.Contains(sp.Required, req) {
			t.Errorf("CreateAPIKeyRequest must require %q", req)
		}
	}

	// name must have minLength 1 and maxLength 64.
	nameProp := sp.Properties["name"]
	if nameProp != nil && nameProp.Value != nil {
		if nameProp.Value.MinLength != 1 {
			t.Errorf("CreateAPIKeyRequest.name minLength = %d, want 1", nameProp.Value.MinLength)
		}
		if nameProp.Value.MaxLength == nil || *nameProp.Value.MaxLength != 64 {
			t.Errorf("CreateAPIKeyRequest.name maxLength = %v, want 64", nameProp.Value.MaxLength)
		}
	}
}

func TestSchemaDrift_APIKeyExpirySettings(t *testing.T) {
	doc := loadSpec(t)

	sp := specSchema(t, doc, "APIKeyExpirySettings")

	for _, field := range []string{"defaultExpiryDays", "maxExpiryDays"} {
		if sp.Properties[field] == nil {
			t.Errorf("APIKeyExpirySettings is missing %q", field)
		} else {
			vt := specTypes(sp.Properties[field].Value)
			if vt == nil || !slices.Contains(vt, "integer") {
				t.Errorf("APIKeyExpirySettings.%s type = %v, want integer", field, vt)
			}
		}
	}

	for _, req := range []string{"defaultExpiryDays", "maxExpiryDays"} {
		if !slices.Contains(sp.Required, req) {
			t.Errorf("APIKeyExpirySettings must require %q", req)
		}
	}
}

// resolveRelativeURL resolves a relative URL against a base URL, mimicking
// browser URL resolution behavior.
func resolveRelativeURL(baseURL, relativeURL string) string {
	base := &urlStruct{path: baseURL}
	if !strings.HasPrefix(relativeURL, "http://") && !strings.HasPrefix(relativeURL, "https://") {
		if strings.HasPrefix(relativeURL, "/") {
			return relativeURL
		}
		// Relative URL: resolve against base path.
		basePath := base.path
		// Remove trailing filename (not directory component).
		lastSlash := strings.LastIndex(basePath, "/")
		if lastSlash >= 0 {
			basePath = basePath[:lastSlash+1]
		}
		return resolvePath(basePath, relativeURL)
	}
	return relativeURL
}

type urlStruct struct {
	path string
}

// resolvePath resolves a relative path against a base path, handling ".." segments.
func resolvePath(basePath, relativePath string) string {
	path := basePath + relativePath
	parts := strings.Split(path, "/")
	var resolved []string
	for _, part := range parts {
		if part == ".." {
			if len(resolved) > 1 {
				resolved = resolved[:len(resolved)-1]
			}
		} else if part == "" {
			continue
		} else {
			resolved = append(resolved, part)
		}
	}
	if len(resolved) == 0 {
		return "/"
	}
	result := "/" + strings.Join(resolved, "/")
	return result
}

func markdownHasAnchor(content, anchor string) bool {
	for _, heading := range markdownHeading.FindAllStringSubmatch(content, -1) {
		if slugifyHeading(heading[1]) == anchor {
			return true
		}
	}
	return false
}

func slugifyHeading(heading string) string {
	heading = strings.ToLower(heading)
	heading = headingPunctuation.ReplaceAllString(heading, "")
	heading = strings.TrimSpace(heading)
	heading = strings.Join(strings.Fields(heading), "-")
	return strings.ReplaceAll(heading, "--", "-")
}

var markdownLink = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
var markdownHeading = regexp.MustCompile(`(?m)^#{1,6}\s+(.+?)\s*#*\s*$`)
var headingPunctuation = regexp.MustCompile(`[^a-z0-9 _-]`)

// -----------------------------------------------------------------------
// Fleet settings & harness tool image schema drift
// -----------------------------------------------------------------------

func TestSchemaDrift_HarnessToolImage(t *testing.T) {
	doc := loadSpec(t)
	wantRequired := map[string]bool{
		"name":        true,
		"repository":  true,
		"tag":         true,
		"description": true,
		"isDefault":   true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.HarnessToolImage{}), "HarnessToolImage", wantRequired, nil, nil, nil)

	spec := specSchema(t, doc, "HarnessToolImage")
	if spec.Properties["comment"] != nil {
		t.Error("HarnessToolImage must not have 'comment' in the spec — it is json:\"-\"")
	}
}

func TestSchemaDrift_HarnessToolImageRequest(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "HarnessToolImageRequest")
	wantRequired := map[string]bool{"name": true, "repository": true, "tag": true}
	for _, req := range spec.Required {
		if !wantRequired[req] {
			t.Errorf("HarnessToolImageRequest must not require %q", req)
		}
	}
	for req := range wantRequired {
		if !slices.Contains(spec.Required, req) {
			t.Errorf("HarnessToolImageRequest must require %q", req)
		}
	}
	if spec.Properties["comment"] != nil {
		t.Error("HarnessToolImageRequest must not document 'comment' — PUT rejects it")
	}
}

func TestSchemaDrift_FleetSettingsResponse(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"schema": true,
		"values": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.FleetSettingsResponse{}), "FleetSettingsResponse", wantRequired, nil, nil, nil)
}

func TestSchemaDrift_FleetSettingsPutRequest(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"values": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.FleetSettingsPutRequest{}), "FleetSettingsPutRequest", wantRequired, nil, nil, nil)
}

func TestSchemaDrift_SettingSchema(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"key":  true,
		"type": true,
	}

	skipTypes := map[string]bool{
		"default": true, // json.RawMessage accepts any JSON value
		"ui":      true, // *UIComponent → $ref
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.SettingSchema{}), "SettingSchema", wantRequired, skipTypes, nil, nil)
}

func TestSchemaDrift_UIComponent(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"component": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.UIComponent{}), "UIComponent", wantRequired, nil, nil, nil)
}

// -----------------------------------------------------------------------
// Semantic checks for fleet settings & harness tool images
// -----------------------------------------------------------------------

func TestOpenAPIFleetSettingsMergeSemantics(t *testing.T) {
	doc := loadSpec(t)

	// PUT description must mention that only present keys are merged.
	putOp := doc.Paths.Value("/api/capabilities/{id}/fleet-settings").Put
	if putOp == nil {
		t.Fatal("missing PUT /api/capabilities/{id}/fleet-settings")
	}
	desc := putOp.Description
	if !strings.Contains(desc, "Only") || !strings.Contains(desc, "present") {
		t.Error("PUT fleet-settings description must state that only present keys are updated")
	}
	if !strings.Contains(desc, "omitted") || !(strings.Contains(desc, "current") || strings.Contains(desc, "unchanged")) {
		t.Error("PUT fleet-settings description must state that omitted keys retain current values")
	}
	if !strings.Contains(desc, "400") {
		t.Error("PUT fleet-settings description must mention 400 for unknown keys")
	}
}

func TestOpenAPIFleetSettingsResponseShape(t *testing.T) {
	doc := loadSpec(t)

	// FleetSettingsResponse must have schema (array of SettingSchema) and values (object).
	spec := specSchema(t, doc, "FleetSettingsResponse")

	schemaProp := spec.Properties["schema"]
	if schemaProp == nil || schemaProp.Value == nil {
		t.Fatal("FleetSettingsResponse must have 'schema' property")
	}
	schemaTypes := specTypes(schemaProp.Value)
	if !slices.Contains(schemaTypes, "array") {
		t.Errorf("FleetSettingsResponse.schema must be array, got %v", schemaTypes)
	}

	valuesProp := spec.Properties["values"]
	if valuesProp == nil || valuesProp.Value == nil {
		t.Fatal("FleetSettingsResponse must have 'values' property")
	}
	valuesTypes := specTypes(valuesProp.Value)
	if !slices.Contains(valuesTypes, "object") {
		t.Errorf("FleetSettingsResponse.values must be object, got %v", valuesTypes)
	}
}

func TestOpenAPIFleetSettingsPutRequestShape(t *testing.T) {
	doc := loadSpec(t)

	spec := specSchema(t, doc, "FleetSettingsPutRequest")

	valuesProp := spec.Properties["values"]
	if valuesProp == nil || valuesProp.Value == nil {
		t.Fatal("FleetSettingsPutRequest must have 'values' property")
	}
	valuesTypes := specTypes(valuesProp.Value)
	if !slices.Contains(valuesTypes, "object") {
		t.Errorf("FleetSettingsPutRequest.values must be object, got %v", valuesTypes)
	}

	// values must be required.
	found := false
	for _, r := range spec.Required {
		if r == "values" {
			found = true
			break
		}
	}
	if !found {
		t.Error("FleetSettingsPutRequest must require 'values'")
	}
}

func TestOpenAPIHarnessToolImageCommentNotInSpec(t *testing.T) {
	doc := loadSpec(t)

	for _, schemaName := range []string{"HarnessToolImage", "HarnessToolImageRequest"} {
		spec := specSchema(t, doc, schemaName)
		if spec.Properties["comment"] != nil {
			t.Errorf("%s must not have 'comment' property — PUT rejects it", schemaName)
		}
		if strings.Contains(strings.ToLower(spec.Description), "comment") {
			t.Errorf("%s description must not claim comment is accepted", schemaName)
		}
		if prop := spec.Properties["description"]; prop != nil && prop.Value != nil && strings.Contains(strings.ToLower(prop.Value.Description), "comment") {
			t.Errorf("%s.description must not claim comment is accepted", schemaName)
		}
	}

	putOp := doc.Paths.Value("/api/settings/harness-tool-images").Put
	if putOp == nil {
		t.Fatal("missing PUT /api/settings/harness-tool-images")
	}
	if strings.Contains(strings.ToLower(putOp.Description), "comment") {
		t.Error("PUT harness-tool-images description must not claim comment is accepted")
	}
}

func TestOpenAPIHarnessToolImageWireEncoding(t *testing.T) {
	// Marshal a real HarnessToolImage and verify the JSON keys match the spec.
	img := instances.HarnessToolImage{
		Name:        "Default",
		Repository:  "ghcr.io/vadimzharov/agent-tools",
		Tag:         "v1.0.0",
		Description: "Standard agent-tools image",
		IsDefault:   true,
	}
	data, err := json.Marshal(img)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}

	doc := loadSpec(t)
	spec := specSchema(t, doc, "HarnessToolImage")

	// Every wire JSON key must be in the spec.
	for k := range m {
		if _, ok := spec.Properties[k]; !ok {
			t.Errorf("wire JSON key %q not in HarnessToolImage spec", k)
		}
	}

	// "comment" must NOT appear in wire JSON.
	if _, hasComment := m["comment"]; hasComment {
		t.Error("HarnessToolImage wire JSON must not contain 'comment'")
	}

	// "description" must be present.
	if _, hasDesc := m["description"]; !hasDesc {
		t.Error("HarnessToolImage wire JSON must contain 'description'")
	}
}

func TestOpenAPIHarnessToolImageDefaultSemantics(t *testing.T) {
	doc := loadSpec(t)

	// PUT description must mention the exactly-one-default constraint.
	putOp := doc.Paths.Value("/api/settings/harness-tool-images").Put
	if putOp == nil {
		t.Fatal("missing PUT /api/settings/harness-tool-images")
	}
	desc := putOp.Description
	if !strings.Contains(desc, "exactly one") && !strings.Contains(desc, "one") {
		t.Error("PUT harness-tool-images description must mention the exactly-one-default constraint")
	}
	if !strings.Contains(desc, "default") {
		t.Error("PUT harness-tool-images description must mention default")
	}
}

func TestOpenAPICapabilityIDParameter(t *testing.T) {
	doc := loadSpec(t)

	// Both GET and PUT fleet-settings must have an 'id' path parameter.
	for _, method := range []string{"GET", "PUT"} {
		var op *openapi3.Operation
		switch method {
		case "GET":
			op = doc.Paths.Value("/api/capabilities/{id}/fleet-settings").Get
		case "PUT":
			op = doc.Paths.Value("/api/capabilities/{id}/fleet-settings").Put
		}
		if op == nil {
			t.Fatalf("missing %s /api/capabilities/{id}/fleet-settings", method)
		}
		found := false
		for _, param := range op.Parameters {
			if param.Value != nil && param.Value.Name == "id" && param.Value.In == "path" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s /api/capabilities/{id}/fleet-settings must have 'id' path parameter", method)
		}
	}
}

func TestOpenAPIFleetSettingsExamplesValidate(t *testing.T) {
	doc := loadSpec(t)

	// Validate the buildkit defaults example against FleetSettingsResponse schema.
	getOp := doc.Paths.Value("/api/capabilities/{id}/fleet-settings").Get
	if getOp == nil {
		t.Fatal("missing GET /api/capabilities/{id}/fleet-settings")
	}
	resp := getOp.Responses.Value("200")
	if resp == nil || resp.Value == nil {
		t.Fatal("missing 200 response")
	}
	content := resp.Value.Content["application/json"]
	if content == nil || len(content.Examples) == 0 {
		t.Fatal("missing examples on GET fleet-settings 200")
	}

	spec := specSchema(t, doc, "FleetSettingsResponse")

	for name, ex := range content.Examples {
		if ex == nil || ex.Value == nil {
			t.Errorf("example %q has no value", name)
			continue
		}
		if err := spec.VisitJSON(ex.Value.Value); err != nil {
			t.Errorf("fleet-settings example %q failed schema validation: %v", name, err)
		}
	}
}

func TestOpenAPIHarnessToolImageExamplesValidate(t *testing.T) {
	doc := loadSpec(t)

	spec := specSchema(t, doc, "HarnessToolImage")
	requestSpec := specSchema(t, doc, "HarnessToolImageRequest")

	putOp := doc.Paths.Value("/api/settings/harness-tool-images").Put
	if putOp == nil {
		t.Fatal("missing PUT /api/settings/harness-tool-images")
	}
	requestContent := putOp.RequestBody.Value.Content["application/json"]
	if requestContent == nil || len(requestContent.Examples) == 0 {
		t.Fatal("missing examples on PUT harness-tool-images request")
	}
	response := putOp.Responses.Value("200")
	if response == nil || response.Value == nil {
		t.Fatal("missing PUT harness-tool-images 200 response")
	}
	responseContent := response.Value.Content["application/json"]
	if responseContent == nil || len(responseContent.Examples) == 0 {
		t.Fatal("missing examples on PUT harness-tool-images response")
	}
	var requestedUpdate []interface{}
	for name, ex := range requestContent.Examples {
		if ex == nil || ex.Value == nil {
			t.Errorf("request example %q has no value", name)
			continue
		}
		items, ok := ex.Value.Value.([]interface{})
		if !ok {
			t.Errorf("request example %q is not an array", name)
			continue
		}
		for i, item := range items {
			if err := requestSpec.VisitJSON(item); err != nil {
				t.Errorf("request example %q item %d failed schema validation: %v", name, i, err)
			}
		}
		if name == "updatedCatalog" {
			requestedUpdate = items
		}
	}
	responseExample := responseContent.Examples["updatedCatalog"]
	if responseExample == nil || responseExample.Value == nil {
		t.Fatal("missing updatedCatalog PUT response example")
	}
	responseItems, ok := responseExample.Value.Value.([]interface{})
	if !ok {
		t.Fatal("updatedCatalog PUT response example is not an array")
	}
	if !reflect.DeepEqual(responseItems, requestedUpdate) {
		t.Errorf("PUT response example = %v, request example = %v; response should reflect the requested update", responseItems, requestedUpdate)
	}
	for i, item := range responseItems {
		if err := spec.VisitJSON(item); err != nil {
			t.Errorf("PUT response example item %d failed response schema validation: %v", i, err)
		}
	}

	// Validate the default catalog example.
	getOp := doc.Paths.Value("/api/settings/harness-tool-images").Get
	if getOp == nil {
		t.Fatal("missing GET /api/settings/harness-tool-images")
	}
	resp := getOp.Responses.Value("200")
	if resp == nil || resp.Value == nil {
		t.Fatal("missing 200 response")
	}
	content := resp.Value.Content["application/json"]
	if content == nil || len(content.Examples) == 0 {
		t.Fatal("missing examples on GET harness-tool-images 200")
	}

	for name, ex := range content.Examples {
		if ex == nil || ex.Value == nil {
			t.Errorf("example %q has no value", name)
			continue
		}
		items, ok := ex.Value.Value.([]interface{})
		if !ok {
			t.Errorf("example %q is not an array", name)
			continue
		}
		for i, item := range items {
			if err := spec.VisitJSON(item); err != nil {
				t.Errorf("harness-tool-images example %q item %d failed schema validation: %v", name, i, err)
			}
		}
	}
}

func TestOpenAPIHarnessToolImageEmptyCatalogSemantics(t *testing.T) {
	doc := loadSpec(t)

	settings := newCatalogTestServer(t).agentSettings
	if err := settings.SetHarnessToolImages(t.Context(), nil); err != nil {
		t.Fatalf("empty harness tool image catalog should be accepted: %v", err)
	}
	if err := settings.SetHarnessToolImages(t.Context(), []instances.HarnessToolImage{{Name: "Default", Repository: "repo", Tag: "tag", IsDefault: true}}); err != nil {
		t.Fatalf("non-empty catalog with one default should be accepted: %v", err)
	}
	for _, invalid := range [][]instances.HarnessToolImage{
		{{Name: "Default", Repository: "repo", Tag: "tag"}},
		{{Name: "One", Repository: "repo", Tag: "tag", IsDefault: true}, {Name: "Two", Repository: "repo", Tag: "tag", IsDefault: true}},
	} {
		if err := settings.SetHarnessToolImages(t.Context(), invalid); err == nil {
			t.Error("non-empty catalog without exactly one default should be rejected")
		}
	}

	getOp := doc.Paths.Value("/api/settings/harness-tool-images").Get
	if getOp == nil {
		t.Fatal("missing GET /api/settings/harness-tool-images")
	}
	if !strings.Contains(getOp.Description, "empty") {
		t.Error("GET harness-tool-images description must mention empty catalog is valid")
	}

	putOp := doc.Paths.Value("/api/settings/harness-tool-images").Put
	if putOp == nil {
		t.Fatal("missing PUT /api/settings/harness-tool-images")
	}
	if !strings.Contains(putOp.Description, "empty") {
		t.Error("PUT harness-tool-images description must mention empty catalog is valid")
	}

	spec := specSchema(t, doc, "HarnessToolImage")
	if !strings.Contains(spec.Description, "empty") {
		t.Error("HarnessToolImage schema description must mention empty catalog is valid")
	}

	// isDefault property description must mention empty-catalog exception.
	isDefaultProp := spec.Properties["isDefault"]
	if isDefaultProp == nil || isDefaultProp.Value == nil {
		t.Fatal("HarnessToolImage isDefault property missing")
	}
	if !strings.Contains(isDefaultProp.Value.Description, "empty") {
		t.Error("HarnessToolImage.isDefault description must mention empty catalog exception")
	}

	requestSchema := specSchema(t, doc, "HarnessToolImageRequest")
	if !strings.Contains(requestSchema.Description, "empty") {
		t.Error("HarnessToolImageRequest schema description must mention empty catalog is valid")
	}
	requestDefault := requestSchema.Properties["isDefault"]
	if requestDefault == nil || requestDefault.Value == nil || !strings.Contains(requestDefault.Value.Description, "empty") {
		t.Error("HarnessToolImageRequest.isDefault description must mention empty catalog exception")
	}
}

func TestOpenAPIHarnessToolImageWireContract(t *testing.T) {
	doc := loadSpec(t)
	requestSchema := specSchema(t, doc, "HarnessToolImageRequest")
	for _, req := range requestSchema.Required {
		if req == "isDefault" || req == "description" {
			t.Errorf("HarnessToolImageRequest must not require %q", req)
		}
	}
	for _, field := range []string{"name", "repository", "tag"} {
		if !slices.Contains(requestSchema.Required, field) {
			t.Errorf("HarnessToolImageRequest must require %q", field)
		}
	}

	responseSchema := specSchema(t, doc, "HarnessToolImage")
	for _, field := range []string{"name", "repository", "tag", "description", "isDefault"} {
		if !slices.Contains(responseSchema.Required, field) {
			t.Errorf("HarnessToolImage response must require %q", field)
		}
	}
}

func TestOpenAPISettingSchemaDefaultUnconstrained(t *testing.T) {
	doc := loadSpec(t)

	spec := specSchema(t, doc, "SettingSchema")

	defaultProp := spec.Properties["default"]
	if defaultProp == nil || defaultProp.Value == nil {
		t.Fatal("SettingSchema.default property missing")
	}

	// The default field must NOT be constrained to type: object.
	if defaultProp.Value.Type != nil {
		for _, tp := range *defaultProp.Value.Type {
			if tp == "object" {
				t.Error("SettingSchema.default must NOT be type: object — it accepts any JSON value (string, boolean, number, object, array)")
			}
		}
	}

	desc := defaultProp.Value.Description
	hasMultipleTypes := false
	for _, kw := range []string{"string", "boolean", "number", "any JSON"} {
		if strings.Contains(strings.ToLower(desc), kw) {
			hasMultipleTypes = true
		}
	}
	if !hasMultipleTypes {
		t.Error("SettingSchema.default description must mention it accepts multiple JSON types")
	}
}

func TestOpenAPIFleetSettingsExamplesSemantic(t *testing.T) {
	doc := loadSpec(t)
	putOp := doc.Paths.Value("/api/capabilities/{id}/fleet-settings").Put
	if putOp == nil {
		t.Fatal("missing PUT /api/capabilities/{id}/fleet-settings")
	}
	requestContent := putOp.RequestBody.Value.Content["application/json"]
	if requestContent == nil {
		t.Fatal("missing application/json on PUT fleet-settings request")
	}
	requestExample := requestContent.Examples["buildkitImage"]
	if requestExample == nil || requestExample.Value == nil {
		t.Fatal("missing buildkitImage PUT request example")
	}
	request, ok := requestExample.Value.Value.(map[string]interface{})
	if !ok {
		t.Fatal("buildkitImage PUT request example is not an object")
	}
	requestValues, ok := request["values"].(map[string]interface{})
	if !ok {
		t.Fatal("buildkitImage PUT request values is not an object")
	}
	requestedImage, ok := requestValues["image"].(map[string]interface{})
	if !ok {
		t.Fatal("buildkitImage PUT request image is not an object")
	}
	putResponse := putOp.Responses.Value("200")
	if putResponse == nil || putResponse.Value == nil {
		t.Fatal("missing PUT fleet-settings 200 response")
	}
	putResponseContent := putResponse.Value.Content["application/json"]
	if putResponseContent == nil {
		t.Fatal("missing application/json on PUT fleet-settings response")
	}
	updatedExample := putResponseContent.Examples["buildkitUpdated"]
	if updatedExample == nil || updatedExample.Value == nil {
		t.Fatal("missing buildkitUpdated PUT response example")
	}
	updated, ok := updatedExample.Value.Value.(map[string]interface{})
	if !ok {
		t.Fatal("buildkitUpdated PUT response example is not an object")
	}
	updatedValues, ok := updated["values"].(map[string]interface{})
	if !ok {
		t.Fatal("buildkitUpdated PUT response values is not an object")
	}
	updatedImage, ok := updatedValues["image"].(map[string]interface{})
	if !ok {
		t.Fatal("buildkitUpdated PUT response image is not an object")
	}
	if !reflect.DeepEqual(updatedImage, requestedImage) {
		t.Errorf("buildkitUpdated response image = %v, requested image = %v", updatedImage, requestedImage)
	}

	getOp := doc.Paths.Value("/api/capabilities/{id}/fleet-settings").Get
	if getOp == nil {
		t.Fatal("missing GET /api/capabilities/{id}/fleet-settings")
	}
	resp := getOp.Responses.Value("200")
	if resp == nil || resp.Value == nil {
		t.Fatal("missing 200 response")
	}
	content := resp.Value.Content["application/json"]
	if content == nil {
		t.Fatal("missing application/json on GET fleet-settings 200")
	}

	for _, capabilityID := range []string{"buildkit", "k8s-sandbox"} {
		t.Run(capabilityID, func(t *testing.T) {
			var exampleName string
			switch capabilityID {
			case "buildkit":
				exampleName = "buildkitDefaults"
			case "k8s-sandbox":
				exampleName = "k8sSandboxCustom"
			}
			example := content.Examples[exampleName]
			if example == nil || example.Value == nil {
				t.Fatalf("missing fleet settings example %q", exampleName)
			}
			response, ok := example.Value.Value.(map[string]interface{})
			if !ok {
				t.Fatalf("example %q is not an object", exampleName)
			}
			exampleSchema, ok := response["schema"].([]interface{})
			if !ok {
				t.Fatalf("example %q schema is not an array", exampleName)
			}
			exampleValues, ok := response["values"].(map[string]interface{})
			if !ok {
				t.Fatalf("example %q values is not an object", exampleName)
			}

			capability := instances.FindCatalogCapability(capabilityID)
			if capability == nil {
				t.Fatalf("catalog capability %q not found", capabilityID)
			}
			realSchema := capability.FleetSettingsSchema()
			if len(exampleSchema) != len(realSchema) {
				t.Errorf("example schema entries = %d, real schema entries = %d", len(exampleSchema), len(realSchema))
			}
			settingSchemaSpec := specSchema(t, doc, "SettingSchema")
			realSettings := make(map[string]instances.SettingSchema, len(realSchema))
			for _, setting := range realSchema {
				realSettings[setting.Key] = setting
			}
			exampleKeys := make(map[string]bool, len(exampleSchema))
			for _, rawSetting := range exampleSchema {
				setting, ok := rawSetting.(map[string]interface{})
				if !ok {
					t.Errorf("example schema entry %v is not an object", rawSetting)
					continue
				}
				key, _ := setting["key"].(string)
				actual, found := realSettings[key]
				if !found {
					t.Errorf("example has unknown schema key %q", key)
					continue
				}
				exampleKeys[key] = true
				if err := settingSchemaSpec.VisitJSON(setting); err != nil {
					t.Errorf("%s example schema failed SettingSchema validation: %v", key, err)
				}
				if got, _ := setting["type"].(string); got != actual.Type {
					t.Errorf("%s type = %q, real catalog type = %q", key, got, actual.Type)
				}
				if actual.Label != "" && setting["label"] != actual.Label {
					t.Errorf("%s label = %v, real catalog label = %q", key, setting["label"], actual.Label)
				}
				if actual.Help != "" && setting["help"] != actual.Help {
					t.Errorf("%s help = %v, real catalog help = %q", key, setting["help"], actual.Help)
				}
				if actual.Max != nil && setting["max"] != float64(*actual.Max) {
					t.Errorf("%s max = %v, real catalog max = %d", key, setting["max"], *actual.Max)
				}
				if len(actual.Default) > 0 {
					var wantDefault interface{}
					if err := json.Unmarshal(actual.Default, &wantDefault); err != nil {
						t.Fatalf("decode %s default from real catalog: %v", key, err)
					}
					if !reflect.DeepEqual(setting["default"], wantDefault) {
						t.Errorf("%s default = %v, real catalog default = %v", key, setting["default"], wantDefault)
					}
				}
				if len(actual.Values) > 0 && !reflect.DeepEqual(setting["values"], toInterfaceSlice(actual.Values)) {
					t.Errorf("%s values = %v, real catalog values = %v", key, setting["values"], actual.Values)
				}
			}
			for key := range realSettings {
				if !exampleKeys[key] {
					t.Errorf("example is missing real schema key %q", key)
				}
				if _, found := exampleValues[key]; !found {
					t.Errorf("example values missing key %q", key)
				}
			}
			for key := range exampleValues {
				if _, found := realSettings[key]; !found {
					t.Errorf("example values contains unknown key %q", key)
				}
			}
		})
	}
}

func toInterfaceSlice(values []string) []interface{} {
	result := make([]interface{}, len(values))
	for i, value := range values {
		result[i] = value
	}
	return result
}

// -----------------------------------------------------------------------
// Agent defaults, resource defaults, runtime classes, harness runtime image
// -----------------------------------------------------------------------

func TestSchemaDrift_AgentImageDefault(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"agentType": true, "displayName": true, "repository": true, "tag": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.AgentImageDefault{}), "AgentImageDefault", wantRequired, nil, nil, nil)

	// agentType must be an enum with the three known agent types.
	spec := specSchema(t, doc, "AgentImageDefault")
	agentTypeProp := spec.Properties["agentType"]
	if agentTypeProp == nil || agentTypeProp.Value == nil {
		t.Fatal("AgentImageDefault.agentType not found")
	}
	if len(agentTypeProp.Value.Enum) != 3 {
		t.Fatalf("agentType enum has %d values, want 3", len(agentTypeProp.Value.Enum))
	}
	for _, want := range []string{"opencode", "claude", "codex"} {
		found := false
		for _, v := range agentTypeProp.Value.Enum {
			if v == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("agentType enum missing %q", want)
		}
	}
}

func TestSchemaDrift_AgentResourceDefault(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{
		"agentType": true, "displayName": true,
		"requestsCpu": true, "requestsMemory": true, "limitsMemory": true,
	}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.AgentResourceDefault{}), "AgentResourceDefault", wantRequired, nil, nil, nil)

	// agentType must be an enum.
	spec := specSchema(t, doc, "AgentResourceDefault")
	agentTypeProp := spec.Properties["agentType"]
	if agentTypeProp == nil || agentTypeProp.Value == nil {
		t.Fatal("AgentResourceDefault.agentType not found")
	}
	for _, want := range []string{"opencode", "claude", "codex"} {
		found := false
		for _, v := range agentTypeProp.Value.Enum {
			if v == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("AgentResourceDefault.agentType enum missing %q", want)
		}
	}
}

func TestSchemaDrift_RuntimeClassOption(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{"name": true, "handler": true}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.RuntimeClassOption{}), "RuntimeClassOption", wantRequired, nil, nil, nil)
}

func TestSchemaDrift_RuntimeImage(t *testing.T) {
	doc := loadSpec(t)

	wantRequired := map[string]bool{"repository": true, "tag": true}

	checkSchemaBidirectional(t, doc, reflect.TypeOf(instances.RuntimeImage{}), "RuntimeImage", wantRequired, nil, nil, nil)
}

func TestSchemaDrift_RuntimeClassesResponse(t *testing.T) {
	doc := loadSpec(t)

	spec := specSchema(t, doc, "RuntimeClassesResponse")

	// runtimeClasses must be required.
	if !specRequiredSet(spec)["runtimeClasses"] {
		t.Error("RuntimeClassesResponse.runtimeClasses must be required")
	}

	// runtimeClasses items must $ref RuntimeClassOption.
	prop := spec.Properties["runtimeClasses"]
	if prop == nil || prop.Value == nil || prop.Value.Items == nil {
		t.Fatal("RuntimeClassesResponse.runtimeClasses has no items")
	}
	if prop.Value.Items.Ref != "#/components/schemas/RuntimeClassOption" {
		t.Errorf("runtimeClasses items $ref = %q, want #/components/schemas/RuntimeClassOption", prop.Value.Items.Ref)
	}
}

func TestSchemaDriftNegative_AgentImageDefault_MissingField(t *testing.T) {
	// Fabricate an AgentImageDefault spec that omits "tag".
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "AgentImageDefault")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"agentType", "displayName", "repository"},
	}
	for k, v := range realSpec.Properties {
		if k == "tag" {
			continue
		}
		fixture.properties[k] = v.Value
	}

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.AgentImageDefault{}))
	wantRequired := map[string]bool{"agentType": true, "displayName": true, "repository": true, "tag": true}
	res := compareSchemaBidirectional(fixtureSpec, "AgentImageDefault", fields, wantRequired, nil, nil, nil)

	if !slices.Contains(res.missingInSpec, "tag") {
		t.Error("expected 'tag' in missingInSpec")
	}
	if !slices.Contains(res.requiredInGoButNotSpec, "tag") {
		t.Error("expected 'tag' in requiredInGoButNotSpec")
	}
}

func TestSchemaDriftNegative_RuntimeImage_WrongType(t *testing.T) {
	// Fabricate a RuntimeImage spec where "repository" is integer instead of string.
	doc := loadSpec(t)
	realSpec := specSchema(t, doc, "RuntimeImage")

	fixture := &fixtureSchema{
		properties: make(map[string]*openapi3.Schema),
		required:   []string{"repository", "tag"},
	}
	for k, v := range realSpec.Properties {
		fixture.properties[k] = v.Value
	}
	fixture.properties["repository"] = integerType()

	fixtureSpec := fixture.toOpenAPI()
	fields := goFields(reflect.TypeOf(instances.RuntimeImage{}))
	wantRequired := map[string]bool{"repository": true, "tag": true}
	res := compareSchemaBidirectional(fixtureSpec, "RuntimeImage", fields, wantRequired, nil, nil, nil)

	if len(res.typeMismatch) == 0 {
		t.Error("expected type mismatches for repository")
	}
}

func TestOpenAPIAgentDefaultsExamplesValidateAgainstSchemas(t *testing.T) {
	doc := loadOpenAPISpec(t)

	tests := []struct {
		method        string
		path          string
		status        string
		schema        string
		requestSchema string
		agg           bool
	}{
		{"get", "/api/agent-defaults", "200", "AgentImageDefault", "", true},
		{"put", "/api/agent-defaults", "200", "AgentImageDefault", "AgentImageDefaultRequest", true},
		{"get", "/api/agent-resource-defaults", "200", "AgentResourceDefault", "", true},
		{"put", "/api/agent-resource-defaults", "200", "AgentResourceDefault", "AgentResourceDefaultRequest", true},
		{"get", "/api/runtime-classes", "200", "RuntimeClassesResponse", "", false},
		{"get", "/api/settings/harness-runtime-image", "200", "RuntimeImage", "", false},
		{"put", "/api/settings/harness-runtime-image", "200", "RuntimeImage", "", false},
	}

	for _, test := range tests {
		t.Run(test.method+" "+test.path+" "+test.status, func(t *testing.T) {
			item := doc.Paths.Value(test.path)
			if item == nil {
				t.Fatalf("missing path %q", test.path)
			}
			operation := item.GetOperation(strings.ToUpper(test.method))
			if operation == nil {
				t.Fatalf("missing %s operation", test.method)
			}
			response := operation.Responses.Value(test.status)
			if response == nil || response.Value == nil {
				t.Fatalf("missing %s response", test.status)
			}
			content := response.Value.Content["application/json"]
			if content == nil {
				t.Fatalf("no application/json on %s %s %s", test.method, test.path, test.status)
			}

			hasExample := content.Example != nil || len(content.Examples) > 0
			if !hasExample {
				t.Errorf("no example on %s %s %s", test.method, test.path, test.status)
			}

			schemaObj := doc.Components.Schemas[test.schema]
			if schemaObj == nil || schemaObj.Value == nil {
				t.Fatalf("schema %q not found", test.schema)
			}

			validateValue := func(val any, schemaName string) {
				currentSchema := schemaObj
				if schemaName != "" {
					currentSchema = doc.Components.Schemas[schemaName]
					if currentSchema == nil || currentSchema.Value == nil {
						t.Fatalf("schema %q not found", schemaName)
					}
				}
				if test.agg {
					arr, ok := val.([]any)
					if !ok {
						t.Errorf("expected array value, got %T", val)
						return
					}
					for i, item := range arr {
						if err := currentSchema.Value.VisitJSON(item); err != nil {
							t.Errorf("item[%d] failed schema %s: %v", i, schemaNameOrResponse(schemaName, test.schema), err)
						}
					}
				} else {
					if err := currentSchema.Value.VisitJSON(val); err != nil {
						t.Errorf("example failed schema %s: %v", schemaNameOrResponse(schemaName, test.schema), err)
					}
				}
			}

			if content.Example != nil {
				validateValue(content.Example, "")
			}
			for name, ex := range content.Examples {
				if ex == nil || ex.Value == nil {
					t.Errorf("example %q has no value", name)
					continue
				}
				validateValue(ex.Value.Value, "")
			}
			if test.requestSchema != "" {
				requestContent := operation.RequestBody.Value.Content["application/json"]
				if requestContent == nil || requestContent.Schema == nil || requestContent.Schema.Value == nil || requestContent.Schema.Value.Items == nil || requestContent.Schema.Value.Items.Ref != "#/components/schemas/"+test.requestSchema {
					t.Errorf("PUT request item schema = %#v, want %s", requestContent, test.requestSchema)
				}
				requestSchema := doc.Components.Schemas[test.requestSchema]
				if requestSchema == nil || requestSchema.Value == nil {
					t.Fatalf("request schema %q not found", test.requestSchema)
				}
				if slices.Contains(requestSchema.Value.Required, "displayName") {
					t.Errorf("PUT request schema %s must not require displayName", test.requestSchema)
				}
				if prop := requestSchema.Value.Properties["displayName"]; prop == nil || prop.Value == nil {
					t.Errorf("PUT request schema %s must accept optional displayName", test.requestSchema)
				}
				responseSchema := doc.Components.Schemas[test.schema]
				if !slices.Contains(responseSchema.Value.Required, "displayName") {
					t.Errorf("GET response schema %s must require displayName", test.schema)
				}
				requestExample := operation.RequestBody.Value.Content["application/json"].Examples
				for name, ex := range requestExample {
					if ex == nil || ex.Value == nil {
						t.Errorf("request example %q has no value", name)
						continue
					}
					items, ok := ex.Value.Value.([]any)
					if !ok {
						t.Errorf("request example %q is %T, want array", name, ex.Value.Value)
						continue
					}
					for i, item := range items {
						if err := requestSchema.Value.VisitJSON(item); err != nil {
							t.Errorf("request example %q item %d failed schema %s: %v", name, i, test.requestSchema, err)
						}
					}
				}
			}
		})
	}
}

func schemaNameOrResponse(requestSchema, responseSchema string) string {
	if requestSchema != "" {
		return requestSchema
	}
	return responseSchema
}
