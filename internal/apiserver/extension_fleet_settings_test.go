package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/yaml"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// newExtensionFleetServer is the catalog test server with the real seeded
// code-server AgentCapability in its capability client.
func newExtensionFleetServer(t *testing.T) *catalogTestServer {
	t.Helper()
	s := newCatalogTestServer(t)
	var cap v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "code-server" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &cap); err != nil {
				t.Fatal(err)
			}
		}
	}
	if cap.Name == "" {
		t.Fatal("code-server seed not found")
	}
	cap.Namespace = "agenthive"
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	s.SetCapabilityClient(fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(&cap).Build())
	return s
}

// Extensions' fleet settings are served from their definition: code-server
// left the hard-coded catalog in #325 and must not 404 (found live).
func TestExtensionFleetSettingsGetAndPut(t *testing.T) {
	s := newExtensionFleetServer(t)
	s.creds = credentials.NewManager(s.k8s, testNS)
	cred, err := s.creds.Create(context.Background(), credentials.CreateRequest{Name: "code-server-pull", Kind: credentials.KindRegistry, RegistryServer: "registry.example", RegistryUsername: "user", RegistryPassword: "value"})
	if err != nil {
		t.Fatal(err)
	}

	rec := doCatalogRequest(s, "GET", "/api/capabilities/code-server/fleet-settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
	}
	var got instances.FleetSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, setting := range got.Schema {
		keys[setting.Key] = true
	}
	for _, k := range []string{"image", "resources", "inheritedResources", "label"} {
		if !keys[k] {
			t.Errorf("schema missing %q: %+v", k, got.Schema)
		}
	}
	image, ok := got.Values["image"].(map[string]interface{})
	if !ok || image["repository"] != "ghcr.io/vadimzharov/agenthive-code-server" {
		t.Errorf("default image = %#v, want an object with the seed's repository", got.Values["image"])
	}

	body := map[string]interface{}{"values": map[string]interface{}{"image": map[string]interface{}{"repository": "example/code-server", "tag": "9.9.9", "pullCredential": cred.ID}}}
	rec = doCatalogRequest(s, "PUT", "/api/capabilities/code-server/fleet-settings", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	image, _ = got.Values["image"].(map[string]interface{})
	if image["repository"] != "example/code-server" || image["tag"] != "9.9.9" || image["pullCredential"] != cred.ID {
		t.Errorf("image after PUT = %#v", got.Values["image"])
	}
	stored, err := s.agentSettings.GetExtensionFleetSettings(context.Background(), "code-server")
	if err != nil {
		t.Fatal(err)
	}
	if stored["image.tag"] != "9.9.9" {
		t.Errorf("capability.code-server.image.tag = %q, want 9.9.9", stored["image.tag"])
	}
	if stored["image.pullCredential"] != cred.ID {
		t.Errorf("capability.code-server.image.pullCredential = %q, want stored credential ID", stored["image.pullCredential"])
	}
	// Dual-write to the pre-#325 keys, so a rollback sees the change.
	images, err := s.agentSettings.GetHarnessCapabilityImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if images.CodeServerRepository != "example/code-server" || images.CodeServerTag != "9.9.9" {
		t.Errorf("legacy code-server image = %s:%s, want example/code-server:9.9.9", images.CodeServerRepository, images.CodeServerTag)
	}
	if images.CodeServerPullCredential != cred.ID {
		t.Errorf("code-server pull credential = %q, want stored credential ID", images.CodeServerPullCredential)
	}

	rec = doCatalogRequest(s, "PUT", "/api/capabilities/code-server/fleet-settings", map[string]interface{}{"values": map[string]interface{}{"nope": "x"}})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("PUT unknown key = %d, want 400", rec.Code)
	}

	rec = doCatalogRequest(s, "GET", "/api/capabilities/no-such-capability/fleet-settings", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET unknown capability = %d, want 404", rec.Code)
	}
}

func TestExtensionFleetSettingsResetImageGroup(t *testing.T) {
	s := newExtensionFleetServer(t)
	set := doCatalogRequest(s, "PUT", "/api/capabilities/code-server/fleet-settings", map[string]interface{}{"values": map[string]interface{}{"image": map[string]interface{}{"repository": "custom/repo", "tag": "custom"}}})
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body.String())
	}
	subkey := doCatalogRequest(s, "PUT", "/api/capabilities/code-server/fleet-settings", map[string]interface{}{"values": map[string]interface{}{"image": map[string]interface{}{"tag": nil}}})
	if subkey.Code != http.StatusOK || !strings.Contains(subkey.Body.String(), "image.repository") {
		t.Fatalf("reset sub-key: %d %s", subkey.Code, subkey.Body.String())
	}
	rec := doCatalogRequest(s, "PUT", "/api/capabilities/code-server/fleet-settings", map[string]interface{}{"values": map[string]interface{}{"image": nil}})
	if rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	var got instances.FleetSettingsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range got.Overridden {
		if strings.HasPrefix(key, "image.") {
			t.Fatalf("image still overridden: %v", got.Overridden)
		}
	}
}
