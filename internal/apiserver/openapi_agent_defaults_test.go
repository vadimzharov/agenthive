package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/vadimzharov/agenthive/internal/instances"
	"sigs.k8s.io/yaml"
)

func TestOpenAPIAgentDefaultsExamplesMatchHandlersAndSources(t *testing.T) {
	doc := loadOpenAPISpec(t)
	server := newCatalogTestServer(t)
	ctx := context.Background()

	for _, agentType := range instances.AllAgentTypes() {
		if err := server.agentSettings.Set(ctx, agentType, "", ""); err != nil {
			t.Fatalf("clear %s image override: %v", agentType, err)
		}
	}

	imageDefaults := exampleValue[[]instances.AgentImageDefault](t, doc, "AgentImageDefaults")
	imageRec := doCatalogRequest(server, http.MethodGet, "/api/agent-defaults", nil)
	var gotImages []instances.AgentImageDefault
	decodeCatalogResponse(t, imageRec, &gotImages)
	if !reflect.DeepEqual(gotImages, imageDefaults) {
		t.Errorf("GET agent defaults = %#v, want profile defaults %#v", gotImages, imageDefaults)
	}

	resourceDefaults := exampleValue[[]instances.AgentResourceDefault](t, doc, "AgentResourceDefaults")
	resourceRec := doCatalogRequest(server, http.MethodGet, "/api/agent-resource-defaults", nil)
	var gotResources []instances.AgentResourceDefault
	decodeCatalogResponse(t, resourceRec, &gotResources)
	if !reflect.DeepEqual(gotResources, resourceDefaults) {
		t.Errorf("GET resource defaults = %#v, want fallback defaults %#v", gotResources, resourceDefaults)
	}

	imageRequest := exampleValue[[]instances.AgentImageDefault](t, doc, "AgentImageDefaultsUpdate")
	for _, agentType := range instances.AllAgentTypes() {
		if err := server.agentSettings.Set(ctx, agentType, "temporary-override", "temporary-tag"); err != nil {
			t.Fatalf("set temporary %s image override: %v", agentType, err)
		}
	}
	imageRequestWire := omitField(t, imageRequest, "displayName")
	imageRequestJSON, err := json.Marshal(imageRequestWire)
	if err != nil {
		t.Fatal(err)
	}
	imagePut := doCatalogRequest(server, http.MethodPut, "/api/agent-defaults", json.RawMessage(imageRequestJSON))
	var imageUpdated []instances.AgentImageDefault
	decodeCatalogResponse(t, imagePut, &imageUpdated)
	wantImageUpdated := exampleValue[[]instances.AgentImageDefault](t, doc, "AgentImageDefaultsUpdated")
	if !reflect.DeepEqual(imageUpdated, wantImageUpdated) {
		t.Errorf("PUT agent defaults response = %#v, want %#v", imageUpdated, wantImageUpdated)
	}

	resourceRequest := exampleValue[[]instances.AgentResourceDefaultRequest](t, doc, "AgentResourceDefaultsUpdate")
	resourceRequestWire := omitField(t, resourceRequest, "displayName")
	resourceRequestJSON, err := json.Marshal(resourceRequestWire)
	if err != nil {
		t.Fatal(err)
	}
	resourcePut := doCatalogRequest(server, http.MethodPut, "/api/agent-resource-defaults", json.RawMessage(resourceRequestJSON))
	var resourceUpdated []instances.AgentResourceDefault
	decodeCatalogResponse(t, resourcePut, &resourceUpdated)
	wantResourceUpdated := exampleValue[[]instances.AgentResourceDefault](t, doc, "AgentResourceDefaultsUpdated")
	if !reflect.DeepEqual(resourceUpdated, wantResourceUpdated) {
		t.Errorf("PUT resource defaults response = %#v, want %#v", resourceUpdated, wantResourceUpdated)
	}

	for _, test := range []struct {
		name          string
		schemaName    string
		request       any
		response      any
		optionalField string
	}{
		{"agent images", "AgentImageDefaultRequest", imageRequest, imageUpdated, "displayName"},
		{"agent resources", "AgentResourceDefaultRequest", resourceRequest, resourceUpdated, "displayName"},
	} {
		t.Run(test.name, func(t *testing.T) {
			requestSchema := specSchema(t, doc, test.schemaName)
			for _, required := range requestSchema.Required {
				if required == test.optionalField {
					t.Fatalf("PUT schema %s requires ignored %s", test.schemaName, test.optionalField)
				}
			}
			requestData, err := json.Marshal(omitField(t, test.request, test.optionalField))
			if err != nil {
				t.Fatal(err)
			}
			var requestValue any
			if err := json.Unmarshal(requestData, &requestValue); err != nil {
				t.Fatal(err)
			}
			requestItems, ok := requestValue.([]any)
			if !ok {
				t.Fatalf("request example is %T, want array", requestValue)
			}
			for i, requestItem := range requestItems {
				if err := requestSchema.VisitJSON(requestItem); err != nil {
					t.Errorf("request item %d without %s does not validate: %v", i, test.optionalField, err)
				}
			}
			responseData, err := json.Marshal(test.response)
			if err != nil {
				t.Fatal(err)
			}
			var responseValues []map[string]any
			if err := json.Unmarshal(responseData, &responseValues); err != nil {
				t.Fatal(err)
			}
			for i, responseValue := range responseValues {
				responseSchema := specSchema(t, doc, map[bool]string{true: "AgentImageDefault", false: "AgentResourceDefault"}[test.name == "agent images"])
				if err := responseSchema.VisitJSON(responseValue); err != nil {
					t.Errorf("GET/PUT response item %d does not validate: %v", i, err)
				}
				if _, ok := responseValue[test.optionalField]; !ok {
					t.Errorf("response item %d omitted required GET field %s", i, test.optionalField)
				}
			}
		})
	}

	var chartValues struct {
		InstanceDefaults struct {
			RuntimeImage instances.RuntimeImage `json:"runtimeImage"`
		} `json:"instanceDefaults"`
	}
	chartData, err := os.ReadFile(filepath.Join("..", "..", "charts", "agenthive", "values.yaml"))
	if err != nil {
		t.Fatalf("read AgentHive chart values: %v", err)
	}
	if err := yaml.Unmarshal(chartData, &chartValues); err != nil {
		t.Fatalf("parse AgentHive chart values: %v", err)
	}
	server.agentSettings.SetDefaultRuntimeImage(chartValues.InstanceDefaults.RuntimeImage.Repository, chartValues.InstanceDefaults.RuntimeImage.Tag)
	wantRuntime := exampleValue[instances.RuntimeImage](t, doc, "RuntimeImageDefault")
	if chartValues.InstanceDefaults.RuntimeImage != wantRuntime {
		t.Errorf("chart runtime image = %#v, want documented default %#v", chartValues.InstanceDefaults.RuntimeImage, wantRuntime)
	}
	runtimeRec := doCatalogRequest(server, http.MethodGet, "/api/settings/harness-runtime-image", nil)
	var gotRuntime instances.RuntimeImage
	decodeCatalogResponse(t, runtimeRec, &gotRuntime)
	if gotRuntime != wantRuntime {
		t.Errorf("GET runtime image = %#v, want %#v", gotRuntime, wantRuntime)
	}
	runtimeRequest := exampleValue[instances.RuntimeImage](t, doc, "RuntimeImageResetToChartDefault")
	runtimeRequestJSON, err := json.Marshal(runtimeRequest)
	if err != nil {
		t.Fatal(err)
	}
	runtimePut := doCatalogRequest(server, http.MethodPut, "/api/settings/harness-runtime-image", json.RawMessage(runtimeRequestJSON))
	var runtimeUpdated instances.RuntimeImage
	decodeCatalogResponse(t, runtimePut, &runtimeUpdated)
	wantRuntimeUpdated := exampleValue[instances.RuntimeImage](t, doc, "RuntimeImageDefault")
	if runtimeUpdated != wantRuntimeUpdated {
		t.Errorf("PUT runtime image response = %#v, want chart fallback %#v", runtimeUpdated, wantRuntimeUpdated)
	}
}

func TestStorageDefaultsHandlersAndValidation(t *testing.T) {
	server := newCatalogTestServer(t)
	get := doCatalogRequest(server, http.MethodGet, "/api/storage-defaults", nil)
	var defaults instances.StorageDefaults
	decodeCatalogResponse(t, get, &defaults)
	want := instances.StorageDefaults{StorageConfigSize: "10Gi", StorageDataSize: "40Gi", StorageWorkspaceSize: "40Gi", TemporaryWorkspaceSize: "10Gi", StorageHomeSize: "10Gi"}
	if defaults != want {
		t.Fatalf("defaults = %#v, want %#v", defaults, want)
	}
	put := doCatalogRequest(server, http.MethodPut, "/api/storage-defaults", json.RawMessage(`{"storageConfigSize":"12Gi","storageDataSize":"80Gi","storageWorkspaceSize":"120Gi","storageHomeSize":"6Gi"}`))
	decodeCatalogResponse(t, put, &defaults)
	if defaults.StorageConfigSize != "12Gi" || defaults.StorageDataSize != "80Gi" || defaults.StorageWorkspaceSize != "120Gi" || defaults.StorageHomeSize != "6Gi" {
		t.Fatalf("saved defaults = %#v", defaults)
	}
	put = doCatalogRequest(server, http.MethodPut, "/api/storage-defaults", json.RawMessage(`{"storageConfigSize":"12Gi","storageDataSize":"80Gi","storageWorkspaceSize":"120Gi","temporaryWorkspaceSize":"10Gi"}`))
	decodeCatalogResponse(t, put, &defaults)
	if defaults.StorageHomeSize != "6Gi" {
		t.Fatalf("omitted home size changed saved value: %#v", defaults)
	}
	bad := doCatalogRequest(server, http.MethodPut, "/api/storage-defaults", json.RawMessage(`{"storageConfigSize":"0Gi","storageDataSize":"40Gi","storageWorkspaceSize":"40Gi"}`))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid default status = %d, want 400", bad.Code)
	}
	if !strings.Contains(bad.Body.String(), "storageConfigSize") {
		t.Fatalf("validation error does not name field: %s", bad.Body.String())
	}
	bad = doCatalogRequest(server, http.MethodPut, "/api/storage-defaults", json.RawMessage(`{"storageConfigSize":"12Gi","storageDataSize":"80Gi","storageWorkspaceSize":"120Gi","temporaryWorkspaceSize":"bad"}`))
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "temporaryWorkspaceSize") {
		t.Fatalf("invalid temporary workspace default = %d, %s", bad.Code, bad.Body.String())
	}
}

func TestAgentDefaultHandlersPersistSequentialEntriesOnLaterError(t *testing.T) {
	server := newCatalogTestServer(t)

	imageRequest := []instances.AgentImageDefault{
		{AgentType: instances.AgentOpenCode, Repository: "first-repo", Tag: "first-tag"},
		{AgentType: "unknown-agent", Repository: "invalid-repo", Tag: "invalid-tag"},
		{AgentType: instances.AgentClaude, Repository: "later-repo", Tag: "later-tag"},
	}
	imagePut := doCatalogRequest(server, http.MethodPut, "/api/agent-defaults", imageRequest)
	if imagePut.Code != http.StatusBadRequest {
		t.Fatalf("image PUT status = %d, want 400: %s", imagePut.Code, imagePut.Body.String())
	}
	imageGet := doCatalogRequest(server, http.MethodGet, "/api/agent-defaults", nil)
	var images []instances.AgentImageDefault
	decodeCatalogResponse(t, imageGet, &images)
	if images[0].Repository != "first-repo" || images[0].Tag != "first-tag" {
		t.Errorf("first image entry = %#v, want persisted first update", images[0])
	}
	if images[1].Repository != "default-repo" || images[1].Tag != "default-tag" {
		t.Errorf("later image entry = %#v, want unchanged after error", images[1])
	}

	resourceRequest := []instances.AgentResourceDefault{
		{AgentType: instances.AgentOpenCode, RequestsCPU: "400m", RequestsMemory: "768Mi", LimitsMemory: "3Gi"},
		{AgentType: "unknown-agent", RequestsCPU: "1", RequestsMemory: "1Gi", LimitsMemory: "4Gi"},
		{AgentType: instances.AgentClaude, RequestsCPU: "800m", RequestsMemory: "1536Mi", LimitsMemory: "6Gi"},
	}
	resourcePut := doCatalogRequest(server, http.MethodPut, "/api/agent-resource-defaults", resourceRequest)
	if resourcePut.Code != http.StatusBadRequest {
		t.Fatalf("resource PUT status = %d, want 400: %s", resourcePut.Code, resourcePut.Body.String())
	}
	resourceGet := doCatalogRequest(server, http.MethodGet, "/api/agent-resource-defaults", nil)
	var resources []instances.AgentResourceDefault
	decodeCatalogResponse(t, resourceGet, &resources)
	if resources[0].RequestsCPU != "400m" || resources[0].RequestsMemory != "768Mi" || resources[0].LimitsMemory != "3Gi" {
		t.Errorf("first resource entry = %#v, want persisted first update", resources[0])
	}
	if resources[1].RequestsCPU != "250m" || resources[1].RequestsMemory != "512Mi" || resources[1].LimitsMemory != "2Gi" {
		t.Errorf("later resource entry = %#v, want unchanged after error", resources[1])
	}
}

func omitField(t *testing.T, value any, field string) []map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal value: %v", err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("decode value: %v", err)
	}
	for _, entry := range entries {
		delete(entry, field)
	}
	return entries
}

func exampleValue[T any](t *testing.T, doc *openapi3.T, name string) T {
	t.Helper()
	var value T
	example := doc.Components.Examples[name]
	if example == nil || example.Value == nil {
		t.Fatalf("missing OpenAPI example %q", name)
	}
	data, err := json.Marshal(example.Value.Value)
	if err != nil {
		t.Fatalf("marshal OpenAPI example %s: %v", name, err)
	}
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("decode OpenAPI example %s: %v", name, err)
	}
	return value
}

func decodeCatalogResponse(t *testing.T, response *httptest.ResponseRecorder, value any) {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("response status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), value); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

func TestAgentResourcePUTPartialFieldsPreserveOmittedValuesAndClearExplicitly(t *testing.T) {
	server := newCatalogTestServer(t)
	ctx := context.Background()

	if err := server.agentSettings.Set(ctx, instances.AgentOpenCode, "my-repo", "my-tag"); err != nil {
		t.Fatalf("set override: %v", err)
	}

	imagePut := doCatalogRequest(server, http.MethodPut, "/api/agent-defaults", json.RawMessage(`[{"agentType":"opencode","repository":"new-repo"}]`))
	var updatedImages []instances.AgentImageDefault
	decodeCatalogResponse(t, imagePut, &updatedImages)
	if updatedImages[0].Repository != "new-repo" || updatedImages[0].Tag != "2.6.7" {
		t.Errorf("partial image update = %#v, want new-repo/latest with omitted tag reset", updatedImages[0])
	}

	imagePut = doCatalogRequest(server, http.MethodPut, "/api/agent-defaults", json.RawMessage(`[{"agentType":"opencode","tag":"v2.0.0"}]`))
	decodeCatalogResponse(t, imagePut, &updatedImages)
	if updatedImages[0].Repository != "ghcr.io/anomalyco/opencode" || updatedImages[0].Tag != "v2.0.0" {
		t.Errorf("partial image update = %#v, want profile repository and v2.0.0 with omitted repository reset", updatedImages[0])
	}

	if err := server.agentSettings.SetResourceDefaults(ctx, instances.AgentOpenCode, "1", "4Gi", "8Gi"); err != nil {
		t.Fatalf("set resource override: %v", err)
	}

	resourcePut := doCatalogRequest(server, http.MethodPut, "/api/agent-resource-defaults", json.RawMessage(`[{"agentType":"opencode","requestsCpu":"2"}]`))
	var updatedResources []instances.AgentResourceDefault
	decodeCatalogResponse(t, resourcePut, &updatedResources)
	if updatedResources[0].RequestsCPU != "2" || updatedResources[0].RequestsMemory != "4Gi" || updatedResources[0].LimitsMemory != "8Gi" {
		t.Errorf("partial resource update = %#v, want 2/4Gi/8Gi with omitted fields preserved", updatedResources[0])
	}
	resourcePut = doCatalogRequest(server, http.MethodPut, "/api/agent-resource-defaults", json.RawMessage(`[{"agentType":"opencode","requestsMemory":""}]`))
	decodeCatalogResponse(t, resourcePut, &updatedResources)
	if updatedResources[0].RequestsCPU != "2" || updatedResources[0].RequestsMemory != "512Mi" || updatedResources[0].LimitsMemory != "8Gi" {
		t.Errorf("explicitly cleared resource field = %#v, want definition fallback and other overrides preserved", updatedResources[0])
	}
}
