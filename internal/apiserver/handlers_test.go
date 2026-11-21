package apiserver

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/actor"
	"github.com/vadimzharov/agenthive/internal/credentials"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDetachedContextSurvivesCancellation(t *testing.T) {
	// Build a request whose context is already cancelled.
	parentCtx, cancel := context.WithCancel(context.Background())
	cancel()

	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(parentCtx)

	timeout := 10 * time.Second
	ctx, cancelFn := detachedContext(r, timeout)
	defer cancelFn()

	// Parent is cancelled but detached context must still be alive.
	if ctx.Err() != nil {
		t.Fatalf("detachedContext should not be cancelled, but got: %v", ctx.Err())
	}

	// Deadline should be set roughly to now + timeout.
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("detachedContext should have a deadline")
	}

	elapsed := time.Until(deadline)
	if elapsed < timeout*9/10 || elapsed > timeout {
		t.Fatalf("deadline should be ~%v from now, got %v", timeout, elapsed)
	}
}

func TestResolveCredentialRequestNamesBlocksForeignCredentials(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")

	// Create alice's personal credential
	aliceCtx := actor.WithRole(actor.With(context.Background(), "local:alice"), "admin")
	aliceCred, err := manager.Create(aliceCtx, credentials.CreateRequest{
		Name:      "alice-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatalf("create alice cred: %v", err)
	}

	// Create admin's credential
	adminCreateCtx := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	_, err = manager.Create(adminCreateCtx, credentials.CreateRequest{
		Name:      "admin-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatalf("create admin cred: %v", err)
	}

	// Admin tries to attach alice's credential by ID
	w := httptest.NewRecorder()
	adminIdentity := Identity{Subject: "local:admin"}
	adminCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), adminIdentity, "admin")
	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(adminCtx)
	sshID := ""
	sshName := ""
	envIDs := []string{aliceCred.ID}
	envNames := []string{}
	regIDs := []string{}
	regNames := []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames)
	if err == nil {
		t.Fatal("admin attaching alice's credential should fail")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("error should use #214 template: %v", err)
	}

	// Admin name lookup should not list alice's credential
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(adminCtx)
	sshID = ""
	sshName = "alice-env"
	envIDs = []string{}
	envNames = []string{}
	regIDs = []string{}
	regNames = []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames)
	if err == nil {
		t.Fatal("admin resolving alice's credential by name should fail")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("error should use #214 template: %v", err)
	}
}

func TestResolveCredentialRequestNamesAmbiguousForAdmin(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")

	// Admin creates "env1"
	adminCreateCtx := actor.WithRole(actor.With(context.Background(), "local:admin"), "admin")
	_, err := manager.Create(adminCreateCtx, credentials.CreateRequest{
		Name:      "env1",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// none: creates "env1"
	noneCtx := actor.WithRole(context.Background(), "admin")
	_, err = manager.Create(noneCtx, credentials.CreateRequest{
		Name:      "env1",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Admin resolves "env1" — should be ambiguous (both are accessible)
	w := httptest.NewRecorder()
	adminIdentity := Identity{Subject: "local:admin"}
	adminCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), adminIdentity, "admin")
	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(adminCtx)
	sshID := ""
	sshName := "env1"
	envIDs := []string{}
	envNames := []string{}
	regIDs := []string{}
	regNames := []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames)
	if err == nil {
		t.Fatal("admin resolving ambiguous name should fail")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("error should mention ambiguity: %v", err)
	}
}

func TestResolveCredentialRequestNamesWithRealManager(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")

	// Create alice's credential
	aliceCreateCtx := actor.With(context.Background(), "local:alice")
	cred, err := manager.Create(aliceCreateCtx, credentials.CreateRequest{
		Name:      "alice-env",
		Kind:      credentials.KindEnv,
		EnvValues: map[string]string{"K": "V"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Alice resolves her own credential by ID — should succeed
	w := httptest.NewRecorder()
	aliceIdentity := Identity{Subject: "local:alice"}
	aliceCtx := withIdentity(actor.With(context.Background(), "local:alice"), aliceIdentity, "")
	r := httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(aliceCtx)
	sshID := ""
	sshName := ""
	envIDs := []string{cred.ID}
	envNames := []string{}
	regIDs := []string{}
	regNames := []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames)
	if err != nil {
		t.Fatalf("alice resolving own credential by ID: %v", err)
	}

	// Alice resolves by name — should succeed
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/instances", nil)
	r = r.WithContext(aliceCtx)
	sshID = ""
	sshName = ""
	envIDs = []string{}
	envNames = []string{"alice-env"}
	regIDs = []string{}
	regNames = []string{}
	err = resolveCredentialRequestNames(w, r, manager, nil, &sshID, &sshName, &envIDs, &envNames, &regIDs, &regNames)
	if err != nil {
		t.Fatalf("alice resolving own credential by name: %v", err)
	}
	if len(envIDs) != 1 || envIDs[0] != cred.ID {
		t.Fatalf("resolved IDs = %v, want [%s]", envIDs, cred.ID)
	}
	if w.Header().Get("Deprecation") == "" {
		t.Fatal("expected Deprecation header when resolving by name")
	}
}

// On update, a credential already attached to the instance stays usable
// even when the caller couldn't attach it anew (plan v2 section 4): an
// admin editing alice's instance sends her attached key back unchanged.
// Adding another of alice's credentials is still refused.
func TestResolveCredentialRequestNamesAcceptsAttachedOnUpdate(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	manager := credentials.NewManager(clientset, "agenthive")
	aliceCtx := actor.WithRole(actor.With(context.Background(), "local:alice"), "user")
	attachedCred, err := manager.Create(aliceCtx, credentials.CreateRequest{Name: "alice-attached", Kind: credentials.KindEnv, EnvValues: map[string]string{"K": "dummy"}})
	if err != nil {
		t.Fatalf("create attached cred: %v", err)
	}
	otherCred, err := manager.Create(aliceCtx, credentials.CreateRequest{Name: "alice-other", Kind: credentials.KindEnv, EnvValues: map[string]string{"K": "dummy"}})
	if err != nil {
		t.Fatalf("create other cred: %v", err)
	}
	adminCtx := withIdentity(actor.WithRole(actor.With(context.Background(), "local:admin"), "admin"), Identity{Subject: "local:admin"}, "admin")
	attached := map[string]bool{attachedCred.ID: true}
	run := func(ids []string) error {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/api/instances/x", nil).WithContext(adminCtx)
		sshID, sshName := "", ""
		envNames, regIDs, regNames := []string{}, []string{}, []string{}
		return resolveCredentialRequestNames(w, r, manager, attached, &sshID, &sshName, &ids, &envNames, &regIDs, &regNames)
	}
	if err := run([]string{attachedCred.ID}); err != nil {
		t.Fatalf("admin re-sending alice's attached credential: %v", err)
	}
	err = run([]string{attachedCred.ID, otherCred.ID})
	if err == nil {
		t.Fatal("admin adding another of alice's credentials should fail")
	}
	want := `env credential "` + otherCred.ID + `" does not exist -- detach it or recreate it`
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}
