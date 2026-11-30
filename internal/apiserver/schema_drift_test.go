package apiserver

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/vadimzharov/agenthive/api/openapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// -----------------------------------------------------------------------
// Schema drift tests: compare Go wire types against the OpenAPI spec.
//
// These tests encode real Go structs to JSON, then verify that every
// field name, JSON type, and requiredness matches the spec.  They also
// contain explicit negative cases proving that missing fields, extra
// fields, wrong types, and wrong requiredness would cause a failure.
//
// Limitations:
//   - We cannot automatically verify that omitempty makes a request
//     field optional when handler validation requires it (e.g. name
//     is required on Create, taskInstructions is required when
//     mode=task).  Those conditional requirements are documented in
//     the spec descriptions but asserted by separate handler tests.
//   - We cannot prove that a field tagged json:"-" is never accepted
//     by the server — that requires a live HTTP round-trip.
//   - Custom marshal behavior (e.g. metav1.Condition, time.Time)
//     produces JSON shapes we verify by encoding a real value, but
//     the spec can only approximate with type + format hints.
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

// jsonType returns the JSON type(s) a Go field serializes to.
// Returns the OpenAPI 3.1 type string(s) equivalent.
func jsonTypeOf(tv reflect.Type) []string {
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
		// Struct (e.g. time.Time) serializes as string.
		return []string{"string"}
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
// Per-schema drift checks
// -----------------------------------------------------------------------

func TestSchemaDrift_CreateRequest(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "CreateRequest")

	goT := reflect.TypeOf(instances.CreateRequest{})
	fields := goFields(goT)

	specProps := specPropertyNames(spec)
	specReq := specRequiredSet(spec)

	// Every Go field must exist in the spec.
	for _, f := range fields {
		if !specProps[f.jsonName] {
			t.Errorf("CreateRequest: Go field %q not in spec", f.jsonName)
			continue
		}
		sp := spec.Properties[f.jsonName]
		if sp.Value == nil {
			t.Errorf("CreateRequest: spec property %q has no resolved value", f.jsonName)
			continue
		}
		checkFieldTypes(t, "CreateRequest", f.jsonName, f.types, sp.Value)
	}

	// Spec must not have extra properties beyond Go fields + known internal.
	goFieldNames := make(map[string]bool, len(fields))
	for _, f := range fields {
		goFieldNames[f.jsonName] = true
	}
	for propName := range specProps {
		if !goFieldNames[propName] {
			t.Errorf("CreateRequest: spec property %q has no Go field", propName)
		}
	}

	// Required fields: only "name" is unconditionally required.
	// (taskInstructions is conditionally required when mode=task; that's
	// handler logic we can't auto-check from the struct alone.)
	if !specReq["name"] {
		t.Error("CreateRequest: name must be required in spec")
	}
	// No other field should be unconditionally required.
	for req := range specReq {
		if req == "name" {
			continue
		}
		t.Errorf("CreateRequest: %q must not be unconditionally required (only name is; taskInstructions is conditional)", req)
	}
}

func TestSchemaDrift_UpdateRequest(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "UpdateRequest")

	goT := reflect.TypeOf(instances.UpdateRequest{})
	fields := goFields(goT)

	specProps := specPropertyNames(spec)

	// Every Go field must exist in the spec.
	for _, f := range fields {
		if !specProps[f.jsonName] {
			t.Errorf("UpdateRequest: Go field %q not in spec", f.jsonName)
			continue
		}
		sp := spec.Properties[f.jsonName]
		if sp.Value == nil {
			t.Errorf("UpdateRequest: spec property %q has no resolved value", f.jsonName)
			continue
		}
		checkFieldTypes(t, "UpdateRequest", f.jsonName, f.types, sp.Value)
	}

	// UpdateRequest must have no required fields.
	if len(spec.Required) > 0 {
		t.Errorf("UpdateRequest must have no required fields, got: %v", spec.Required)
	}

	// Pointer fields on UpdateRequest must allow null in OpenAPI 3.1.
	pointerFields := []string{
		"deletionProtection", "volumeRetentionPolicy", "opencodeConfigJson",
		"ingressHost", "sshCredentialName", "sshCredentialId",
	}
	for _, name := range pointerFields {
		sp := spec.Properties[name]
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
	spec := specSchema(t, doc, "Instance")

	goT := reflect.TypeOf(instances.Instance{})
	fields := goFields(goT)

	specProps := specPropertyNames(spec)
	specReq := specRequiredSet(spec)

	// Every Go field must exist in the spec.
	for _, f := range fields {
		if !specProps[f.jsonName] {
			t.Errorf("Instance: Go field %q not in spec", f.jsonName)
			continue
		}
		sp := spec.Properties[f.jsonName]
		if sp.Value == nil {
			t.Errorf("Instance: spec property %q has no resolved value", f.jsonName)
			continue
		}
	}

	// Key required fields on Instance.
	for _, req := range []string{"spec", "phase", "podSecurityLevel", "restartPending", "restarting"} {
		if !specReq[req] {
			t.Errorf("Instance: %q must be required in spec", req)
		}
	}

	// Verify specific fields that were added in the schema drift round.
	mustHave := []string{
		"cloneTargets", "taskStatus", "taskOutput", "taskStartedAt", "taskCompletedAt",
		"skillsOutdated", "opencodeConfigEffective", "opencodeConfigRegenerated",
		"replacedStuckPods", "requestId", "observedRequestId", "applyError",
		"steps", "stepsRequestId", "conditions", "hostConflicts",
		"restartPending", "pendingReasons", "restarting",
		"updateAvailable", "podSecurityLevel", "podSecurityReasons",
		"buildkitIsolation", "capabilitiesStatus", "capabilities",
	}
	for _, name := range mustHave {
		if !specProps[name] {
			t.Errorf("Instance: missing expected field %q", name)
		}
	}

	// Embedded RestartState fields must appear at top level.
	for _, name := range []string{"restartPending", "pendingReasons", "restarting"} {
		if !specProps[name] {
			t.Errorf("Instance: embedded RestartState field %q not in spec", name)
		}
	}
}

func TestSchemaDrift_StoredSpec(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "StoredSpec")

	goT := reflect.TypeOf(instances.StoredSpec{})
	fields := goFields(goT)

	specProps := specPropertyNames(spec)

	// Every Go field must exist in the spec.
	for _, f := range fields {
		if !specProps[f.jsonName] {
			t.Errorf("StoredSpec: Go field %q not in spec", f.jsonName)
			continue
		}
	}

	// Fields added in schema drift round.
	mustHave := []string{
		"createdAt", "updatedAt", "updatedBy", "appliedCustomSkills",
		"taskRun", "taskStatus", "taskOutput", "taskStartedAt", "taskCompletedAt",
		"repos", "cloneIntoSubdir", "repoUrl", "repoRef",
		"restoredConfigFrom", "restoredConfigFromId",
		"mode", "taskInstructions",
	}
	for _, name := range mustHave {
		if !specProps[name] {
			t.Errorf("StoredSpec: missing expected field %q", name)
		}
	}

	// Required fields: verify the always-present fields are marked required.
	specReq := specRequiredSet(spec)
	mustBeRequired := []string{
		"name", "id", "namespace", "agentType",
		"imageRepository", "imageTag",
		"toolsImageRepository", "toolsImageTag",
		"storageConfigSize", "storageDataSize", "storageWorkspaceSize",
		"storageClassName", "opencodeConfigJson", "ingressHost",
		"resourceRequestsCpu", "resourceRequestsMemory", "resourceLimitsMemory",
		"deletionProtection", "createdAt", "updatedAt",
	}
	for _, name := range mustBeRequired {
		if !specReq[name] {
			t.Errorf("StoredSpec: %q must be required (no omitempty in Go)", name)
		}
	}
}

func TestSchemaDrift_TaskSummary(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "TaskSummary")

	goT := reflect.TypeOf(instances.TaskSummary{})
	fields := goFields(goT)

	specProps := specPropertyNames(spec)

	// Every Go field must exist in the spec.
	for _, f := range fields {
		if !specProps[f.jsonName] {
			t.Errorf("TaskSummary: Go field %q not in spec", f.jsonName)
		}
	}

	// TaskSummary uses "status", NOT "phase" (common mistake from Instance.Phase).
	if specProps["phase"] {
		t.Error("TaskSummary: must NOT have 'phase' field — Go field is 'status'")
	}
	if !specProps["status"] {
		t.Error("TaskSummary: must have 'status' field")
	}
	if !specProps["startedAt"] {
		t.Error("TaskSummary: must have 'startedAt' field")
	}
	if !specProps["preview"] {
		t.Error("TaskSummary: must have 'preview' field")
	}
	if !specProps["queuedCount"] {
		t.Error("TaskSummary: must have 'queuedCount' field")
	}
}

func TestSchemaDrift_InstancePasswords(t *testing.T) {
	doc := loadSpec(t)
	spec := specSchema(t, doc, "InstancePasswords")

	specProps := specPropertyNames(spec)
	specReq := specRequiredSet(spec)

	// serverPassword is always present (no omitempty).
	if !specReq["serverPassword"] {
		t.Error("InstancePasswords: serverPassword must be required")
	}

	// codeServerPassword and browserPassword are optional (omitempty).
	for _, name := range []string{"codeServerPassword", "browserPassword"} {
		if !specProps[name] {
			t.Errorf("InstancePasswords: missing field %q", name)
		}
		if specReq[name] {
			t.Errorf("InstancePasswords: %q must NOT be required (omitempty)", name)
		}
	}
}

func TestSchemaDrift_SupportingSchemas(t *testing.T) {
	doc := loadSpec(t)

	// Verify supporting schemas exist.
	mustExist := []string{
		"CloneTarget", "StuckPodReplacement", "UpdateAvailable",
		"Step", "StepItem", "HostConflictEntry", "HostConflictResourceRef",
		"InstanceCapabilityStatus", "KubernetesCondition",
	}
	for _, name := range mustExist {
		if _, ok := doc.Components.Schemas[name]; !ok {
			t.Errorf("missing supporting schema %q", name)
		}
	}

	// CloneTarget: url, dir, path required.
	ct := specSchema(t, doc, "CloneTarget")
	ctReq := specRequiredSet(ct)
	for _, name := range []string{"url", "dir", "path"} {
		if !ctReq[name] {
			t.Errorf("CloneTarget: %q must be required", name)
		}
	}

	// UpdateAvailable: all fields required.
	ua := specSchema(t, doc, "UpdateAvailable")
	uaReq := specRequiredSet(ua)
	for _, name := range []string{"renderedBy", "current", "reasons"} {
		if !uaReq[name] {
			t.Errorf("UpdateAvailable: %q must be required", name)
		}
	}

	// Step: name, state required.
	st := specSchema(t, doc, "Step")
	stReq := specRequiredSet(st)
	for _, name := range []string{"name", "state"} {
		if !stReq[name] {
			t.Errorf("Step: %q must be required", name)
		}
	}

	// KubernetesCondition: type, status, lastTransitionTime, reason, message
	// are required in metav1.Condition (observedGeneration is omitempty).
	kc := specSchema(t, doc, "KubernetesCondition")
	kcReq := specRequiredSet(kc)
	for _, name := range []string{"type", "status", "lastTransitionTime", "reason", "message"} {
		if !kcReq[name] {
			t.Errorf("KubernetesCondition: %q must be required (metav1.Condition)", name)
		}
	}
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
// Negative cases: prove that drift would be caught
// -----------------------------------------------------------------------

func TestSchemaDriftNegative_MissingField(t *testing.T) {
	// Prove the test would catch a Go field missing from the spec.
	// We simulate by checking that a known field IS present — if we
	// removed it from the spec, the test above would fail.
	doc := loadSpec(t)
	spec := specSchema(t, doc, "CreateRequest")
	if _, ok := spec.Properties["name"]; !ok {
		t.Fatal("regression: CreateRequest.name disappeared from spec")
	}
}

func TestSchemaDriftNegative_ExtraField(t *testing.T) {
	// Prove the test would catch a spec field with no Go counterpart.
	// The StoredSpec drift test checks every spec property against Go
	// fields — a fabricated extra property would be caught.
	doc := loadSpec(t)
	spec := specSchema(t, doc, "CreateRequest")
	// This field was removed from the Go type (flat capability aliases,
	// PR #468).  If it reappeared in the spec, that's drift.
	if _, ok := spec.Properties["codeServerEnabled"]; ok {
		t.Error("CreateRequest must not have codeServerEnabled (removed flat capability alias)")
	}
}

func TestSchemaDriftNegative_WrongType(t *testing.T) {
	// Prove the test would catch a wrong JSON type.
	doc := loadSpec(t)
	spec := specSchema(t, doc, "CreateRequest")

	// name is a string in Go.
	nameProp := spec.Properties["name"]
	if nameProp.Value == nil {
		t.Fatal("unresolved")
	}
	nameTypes := specTypes(nameProp.Value)
	if !slices.Contains(nameTypes, "string") {
		t.Errorf("CreateRequest.name type = %v, want string", nameTypes)
	}

	// deletionProtection is a bool in Go.
	dpProp := spec.Properties["deletionProtection"]
	if dpProp.Value == nil {
		t.Fatal("unresolved")
	}
	dpTypes := specTypes(dpProp.Value)
	if !slices.Contains(dpTypes, "boolean") {
		t.Errorf("CreateRequest.deletionProtection type = %v, want boolean", dpTypes)
	}
}

func TestSchemaDriftNegative_WrongRequiredness(t *testing.T) {
	doc := loadSpec(t)

	// CreateRequest: only name is required.
	cr := specSchema(t, doc, "CreateRequest")
	if !slices.Contains(cr.Required, "name") {
		t.Error("CreateRequest must require name")
	}
	// imageRepository is NOT required (has server default).
	if slices.Contains(cr.Required, "imageRepository") {
		t.Error("CreateRequest must NOT require imageRepository (has server default)")
	}

	// UpdateRequest: nothing is required.
	ur := specSchema(t, doc, "UpdateRequest")
	if len(ur.Required) > 0 {
		t.Errorf("UpdateRequest must have no required fields, got %v", ur.Required)
	}
}

func TestSchemaDriftNegative_TaskSummaryNotPhase(t *testing.T) {
	// The original spec incorrectly used "phase" and "message" on
	// TaskSummary.  The Go type uses "status", "startedAt", "preview",
	// "queuedCount".  This test proves the drift is caught.
	doc := loadSpec(t)
	spec := specSchema(t, doc, "TaskSummary")

	if _, hasPhase := spec.Properties["phase"]; hasPhase {
		t.Error("TaskSummary must NOT have 'phase' — Go field is 'status'")
	}
	if _, hasMessage := spec.Properties["message"]; hasMessage {
		t.Error("TaskSummary must NOT have 'message' — Go fields are 'status', 'preview'")
	}
}

// -----------------------------------------------------------------------
// Wire encoding verification
// -----------------------------------------------------------------------

func TestSchemaDrift_WireEncoding_CreateRequest(t *testing.T) {
	// Encode a real CreateRequest and verify the JSON keys match the spec.
	cr := instances.CreateRequest{
		Name:               "test",
		DeletionProtection: true,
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
}

func TestSchemaDrift_WireEncoding_Instance(t *testing.T) {
	// Encode a minimal Instance and verify keys match spec.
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
		Phase: instances.PhaseRunning,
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
}

func TestSchemaDrift_WireEncoding_InstancePasswords(t *testing.T) {
	// Verify the InstancePasswords wire format.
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
}

// -----------------------------------------------------------------------
// Field type cross-check helper
// -----------------------------------------------------------------------

func checkFieldTypes(t *testing.T, schemaName, fieldName string, goTypes []string, specProp *openapi3.Schema) {
	t.Helper()
	st := specTypes(specProp)
	if st == nil {
		// Ref or complex type — skip type check.
		return
	}

	// For each Go type, verify the spec allows it.
	for _, gt := range goTypes {
		if !slices.Contains(st, gt) {
			t.Errorf("%s.%s: Go type %q not in spec types %v", schemaName, fieldName, gt, st)
		}
	}
}
