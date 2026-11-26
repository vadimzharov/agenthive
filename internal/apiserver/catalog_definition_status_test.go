package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"github.com/vadimzharov/agenthive/internal/instances"
)

// newSeededCatalogServer returns a catalog test server whose capability
// client holds every real seeded definition.
func newSeededCatalogServer(t *testing.T) *catalogTestServer {
	t.Helper()
	s := newCatalogTestServer(t)
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	c := fakeclient.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentCapability{}).Build()
	ctx := context.Background()
	if err := capabilityseeds.SeedCapabilities(ctx, c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	// The catalog lists only valid definitions; set the Valid condition the
	// way the validating controller would (none runs in this test).
	var all v1alpha1.AgentCapabilityList
	if err := c.List(ctx, &all); err != nil {
		t.Fatal(err)
	}
	for i := range all.Items {
		cap := &all.Items[i]
		apimeta.SetStatusCondition(&cap.Status.Conditions, capabilityseeds.ValidateCapability(cap, all.Items))
		if err := c.Status().Update(ctx, cap); err != nil {
			t.Fatal(err)
		}
	}
	s.SetCapabilityClient(c)
	return s
}

func listCatalog(t *testing.T, s *catalogTestServer) map[string]instances.CapabilityInfo {
	t.Helper()
	rec := doCatalogRequest(s, "GET", "/api/capabilities", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/capabilities = %d: %s", rec.Code, rec.Body.String())
	}
	var entries []instances.CapabilityInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	byID := map[string]instances.CapabilityInfo{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	return byID
}

// Every seeded extension gets definitionStatus for admins, including one
// that is still also in the hard-coded catalog (k8s-sandbox), whose list
// entry comes from the hard-coded side of the dedup.
func TestCatalogListDefinitionStatusOnEverySeededExtension(t *testing.T) {
	byID := listCatalog(t, newSeededCatalogServer(t))
	for _, seed := range capabilityseeds.Seeds() {
		e, ok := byID[seed.ID]
		if !ok {
			t.Errorf("%s: missing from the catalog list", seed.ID)
			continue
		}
		if e.DefinitionStatus == nil {
			t.Errorf("%s: definitionStatus not set for an admin", seed.ID)
		}
	}
	for id, e := range byID {
		if e.Tier == "core" && e.DefinitionStatus != nil {
			t.Errorf("%s: core capability has definitionStatus", id)
		}
	}
}

func TestCatalogListDefinitionStatusHiddenFromNonAdmins(t *testing.T) {
	s := newSeededCatalogServer(t)
	s.authenticator = &fakeAuthenticator{id: Identity{Subject: "local:alice", Via: "local"}}
	s.authMode = AuthModeLocal
	for id, e := range listCatalog(t, s) {
		if e.DefinitionStatus != nil {
			t.Errorf("%s: definitionStatus visible to a non-admin", id)
		}
	}
}
