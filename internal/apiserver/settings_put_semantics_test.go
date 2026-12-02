package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// These tests pin the PUT semantics documented in api/openapi/openapi.yaml
// for the settings routes that replace the whole stored object: an omitted
// field is not "kept", it is overwritten (#432).

func settingsRequest(t *testing.T, s *gatingTestServer, method, path, body string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s: status = %d, want 200; body: %s", method, path, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: decode: %v", method, path, err)
	}
	return out
}

func TestUserFieldGatingPutReplacesOmittedFields(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{
		AllowBuildkit:         true,
		AllowK8sSandbox:       true,
		AllowedRuntimeClasses: []string{"gvisor"},
		DefaultRuntimeClass:   "gvisor",
	})

	got := settingsRequest(t, s, "PUT", "/api/settings/user-field-gating", `{"allowHostnameOverrides": true}`)
	if got["allowHostnameOverrides"] != true {
		t.Errorf("allowHostnameOverrides = %v, want true", got["allowHostnameOverrides"])
	}
	// The omitted fields were granted before the PUT; a partial body revokes them.
	if got["allowBuildkit"] != false || got["allowK8sSandbox"] != false {
		t.Errorf("omitted booleans must be saved false, got allowBuildkit=%v allowK8sSandbox=%v", got["allowBuildkit"], got["allowK8sSandbox"])
	}
	if rc, _ := got["allowedRuntimeClasses"].([]any); len(rc) != 0 {
		t.Errorf("omitted allowedRuntimeClasses must be saved empty, got %v", got["allowedRuntimeClasses"])
	}
	if got["defaultRuntimeClass"] != "" {
		t.Errorf("omitted defaultRuntimeClass must be saved empty, got %v", got["defaultRuntimeClass"])
	}
	// GET returns all five fields.
	read := settingsRequest(t, s, "GET", "/api/settings/user-field-gating", "")
	for _, k := range []string{"allowHostnameOverrides", "allowBuildkit", "allowK8sSandbox", "allowedRuntimeClasses", "defaultRuntimeClass"} {
		if _, ok := read[k]; !ok {
			t.Errorf("GET response is missing %q", k)
		}
	}
}

func TestCapabilityNamespaceDefaultsPutResetsOmittedFieldsToBuiltInDefaults(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})

	full := `{"quotaMaxPods":"20","quotaCpuRequests":"8","quotaMemoryRequests":"16Gi","quotaMemoryLimits":"32Gi",
		"quotaStorageRequests":"100Gi","quotaMaxPvcs":"20","defaultRequestCpu":"500m","defaultRequestMemory":"1Gi","defaultLimitMemory":"4Gi"}`
	if got := settingsRequest(t, s, "PUT", "/api/settings/capability-namespace-defaults", full); got["quotaMaxPods"] != "20" {
		t.Fatalf("full PUT: quotaMaxPods = %v, want 20", got["quotaMaxPods"])
	}

	got := settingsRequest(t, s, "PUT", "/api/settings/capability-namespace-defaults", `{"quotaCpuRequests":"6"}`)
	if got["quotaCpuRequests"] != "6" {
		t.Errorf("quotaCpuRequests = %v, want 6", got["quotaCpuRequests"])
	}
	// Omitted fields fall back to the built-in defaults, not the values saved above.
	want := map[string]string{"quotaMaxPods": "10", "quotaMemoryRequests": "8Gi", "defaultRequestCpu": "250m", "defaultLimitMemory": "2Gi"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("omitted %s = %v, want built-in default %q", k, got[k], v)
		}
	}
}

func TestLLMEndpointsPutAcceptsOmittedModels(t *testing.T) {
	s := newGatingTestServer(t, instances.UserFieldGatingSettings{})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("PUT", "/api/settings/llm-endpoints", strings.NewReader(`[{"name":"gw","baseUrl":"https://llm.example.com"}]`))
	req.Header.Set("Content-Type", "application/json")
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got) != 1 || got[0]["name"] != "gw" {
		t.Fatalf("saved endpoints = %v", got)
	}
	if m, present := got[0]["models"]; !present || m != nil {
		t.Errorf("omitted models must be returned as null, got present=%v value=%v", present, m)
	}
}
