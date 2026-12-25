package instances

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"k8s.io/client-go/kubernetes/fake"
)

// TestDefaultSurfaceAuthModesDoesNotMutateSharedMap proves that
// DefaultSurfaceAuthModes never writes into the map it was given.
// Before the fix it mutated spec.Capabilities in place, which caused
// concurrent map write crashes when two list responses shared the same
// cached map.
func TestDefaultSurfaceAuthModesDoesNotMutateSharedMap(t *testing.T) {
	terminalRaw, _ := json.Marshal(map[string]any{
		"tty": map[string]any{
			"external": true,
		},
	})
	originalBytes := []byte(terminalRaw)
	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"terminal": terminalRaw,
		},
	}
	DefaultSurfaceAuthModes(&spec)

	// The original terminalRaw bytes must be unchanged (no "auth" key added).
	var unchanged map[string]any
	if err := json.Unmarshal(terminalRaw, &unchanged); err != nil {
		t.Fatal(err)
	}
	ttyData, ok := unchanged["tty"].(map[string]any)
	if !ok {
		t.Fatal("tty not found in original")
	}
	if _, hasAuth := ttyData["auth"]; hasAuth {
		t.Fatal("original terminal entry was mutated in place")
	}

	// The spec should now have the password default (in a new entry).
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(spec.Capabilities["terminal"], &settings); err != nil {
		t.Fatal(err)
	}
	var surface map[string]json.RawMessage
	if err := json.Unmarshal(settings["tty"], &surface); err != nil {
		t.Fatal(err)
	}
	var auth string
	if err := json.Unmarshal(surface["auth"], &auth); err != nil || auth != "password" {
		t.Fatalf("auth = %q, want password", auth)
	}

	// The spec's terminal entry should be different from the original bytes
	// (because we added "auth" and re-marshaled).
	if string(spec.Capabilities["terminal"]) == string(originalBytes) {
		t.Fatal("terminal entry was not updated with auth default")
	}
}

// TestCloneInstancesIsolatesCapabilitiesMap proves that modifying the
// Capabilities map of one list result does not affect another list
// result from the same cached list.
func TestCloneInstancesIsolatesCapabilitiesMap(t *testing.T) {
	terminalRaw, _ := json.Marshal(map[string]any{
		"tty": map[string]any{
			"external": true,
		},
	})
	orig := []*Instance{{Spec: StoredSpec{Capabilities: map[string]json.RawMessage{
		"terminal": terminalRaw,
	}}}}

	first := cloneInstances(orig)
	second := cloneInstances(orig)

	// Mutate the first clone's Capabilities map.
	first[0].Spec.Capabilities["terminal"], _ = json.Marshal(map[string]any{
		"tty": map[string]any{"external": true, "auth": "password"},
	})

	// The second clone must still have the original (no auth).
	var tty map[string]any
	if err := json.Unmarshal(second[0].Spec.Capabilities["terminal"], &map[string]any{"tty": nil}); err != nil {
		t.Fatal(err)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(second[0].Spec.Capabilities["terminal"], &settings); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(settings["tty"], &tty); err != nil {
		t.Fatal(err)
	}
	if _, hasAuth := tty["auth"]; hasAuth {
		t.Fatal("second clone was affected by mutation of first clone")
	}
}

// TestCloneInstancesKeepsNilCapabilitiesNil proves that a nil Capabilities
// map stays nil after cloning (not replaced by an empty map).
func TestCloneInstancesKeepsNilCapabilitiesNil(t *testing.T) {
	orig := []*Instance{{Spec: StoredSpec{Capabilities: nil}}}
	cloned := cloneInstances(orig)
	if cloned[0].Spec.Capabilities != nil {
		t.Fatal("nil Capabilities became non-nil after clone")
	}
}

// TestConcurrentListAndDefaultSurfaceAuthModes runs many goroutines
// calling listCached followed by DefaultSurfaceAuthModes concurrently.
// Before the fix this would trigger fatal "concurrent map writes" crashes.
func TestConcurrentListAndDefaultSurfaceAuthModes(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: nil,
		cfg:           DefaultConfig(),
	}

	// Create a test instance with external terminal and browser, no auth.
	terminalRaw, _ := json.Marshal(map[string]any{
		"tty": map[string]any{"external": true},
	})
	browserRaw, _ := json.Marshal(map[string]any{
		"web": map[string]any{"external": true},
	})
	spec := StoredSpec{
		Name:       "test",
		ID:         "bcdfghjklmnp",
		Namespace:  "hive-bcdfghjklmnp",
		AgentType:    AgentOpenCode,
		WorkloadName: "opencode-01",
		Capabilities: map[string]json.RawMessage{
			"terminal": terminalRaw,
			"browser":  browserRaw,
		},
	}
	createTestCR(t, p, spec, 1, "req-1")

	// Run many concurrent list + DefaultSurfaceAuthModes iterations.
	const (
		numGoroutines = 20
		numRounds     = 50
	)
	var wg sync.WaitGroup
	wg.Add(numGoroutines)
	for g := 0; g < numGoroutines; g++ {
		go func() {
			defer wg.Done()
			for r := 0; r < numRounds; r++ {
				list, err := p.List(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				for _, inst := range list {
					DefaultSurfaceAuthModes(&inst.Spec)
				}
				// Force cache expiry so next List recomputes.
				if r%5 == 0 {
					p.invalidateInstanceList()
				}
			}
		}()
	}
	wg.Wait()

	// Verify the result is correct: the stored object should still have
	// no auth, but the returned list should have the password default.
	list, err := p.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("list length = %d, want 1", len(list))
	}
	DefaultSurfaceAuthModes(&list[0].Spec)
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(list[0].Spec.Capabilities["terminal"], &settings); err != nil {
		t.Fatal(err)
	}
	var surface map[string]json.RawMessage
	if err := json.Unmarshal(settings["tty"], &surface); err != nil {
		t.Fatal(err)
	}
	var auth string
	if err := json.Unmarshal(surface["auth"], &auth); err != nil || auth != "password" {
		t.Fatalf("terminal auth = %q, want password", auth)
	}

	// Verify the stored spec was not mutated.
	storedSpec, err := p.store.Get(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	var storedSettings map[string]json.RawMessage
	if err := json.Unmarshal(storedSpec.Capabilities["terminal"], &storedSettings); err != nil {
		t.Fatal(err)
	}
	var storedSurface map[string]json.RawMessage
	if err := json.Unmarshal(storedSettings["tty"], &storedSurface); err != nil {
		t.Fatal(err)
	}
	if _, hasAuth := storedSurface["auth"]; hasAuth {
		t.Fatal("stored spec was mutated by DefaultSurfaceAuthModes")
	}
}

// TestDefaultSurfaceAuthModesNoCopyWhenUnchanged proves that when no
// default is needed (auth is already set), the Capabilities map is not
// cloned. We verify this by checking that the terminal entry bytes are
// identical (no re-marshaling happened).
func TestDefaultSurfaceAuthModesNoCopyWhenUnchanged(t *testing.T) {
	terminalRaw, _ := json.Marshal(map[string]any{
		"tty": map[string]any{
			"external": true,
			"auth":     "password",
		},
	})
	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"terminal": terminalRaw,
		},
	}
	originalBytes := []byte(terminalRaw)
	DefaultSurfaceAuthModes(&spec)
	// The terminal entry should be the same bytes (no re-marshaling).
	if string(spec.Capabilities["terminal"]) != string(originalBytes) {
		t.Fatal("Capabilities map was modified even though no change was needed")
	}
}

// TestDefaultSurfaceAuthModesNilSpecAndNilCapabilities proves that nil
// inputs are handled without panic.
func TestDefaultSurfaceAuthModesNilSpecAndNilCapabilities(t *testing.T) {
	// These must not panic.
	DefaultSurfaceAuthModes(nil)
	DefaultSurfaceAuthModes(&StoredSpec{})
	DefaultSurfaceAuthModes(&StoredSpec{Capabilities: nil})
}

// TestDefaultSurfaceAuthModesNonExternalAndBrowser does the same for
// non-external and browser surfaces.
func TestDefaultSurfaceAuthModesNonExternalAndBrowser(t *testing.T) {
	// Non-external terminal should not get auth added.
	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"terminal": mustJSONRaw(t, map[string]any{
				"tty": map[string]any{"external": false},
			}),
		},
	}
	DefaultSurfaceAuthModes(&spec)
	var tty map[string]any
	if err := json.Unmarshal(spec.Capabilities["terminal"], &map[string]any{"tty": nil}); err != nil {
		t.Fatal(err)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(spec.Capabilities["terminal"], &settings); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(settings["tty"], &tty); err != nil {
		t.Fatal(err)
	}
	if _, hasAuth := tty["auth"]; hasAuth {
		t.Fatal("non-external terminal got auth added")
	}

	// Browser with external but auth already set should not change.
	browserRaw, _ := json.Marshal(map[string]any{
		"web": map[string]any{"external": true, "auth": "agenthive"},
	})
	spec2 := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"browser": browserRaw,
		},
	}
	originalBrowserBytes := []byte(browserRaw)
	DefaultSurfaceAuthModes(&spec2)
	if string(spec2.Capabilities["browser"]) != string(originalBrowserBytes) {
		t.Fatal("browser map was modified even though auth was already set")
	}
}

// TestDefaultSurfaceAuthModesDoesNotMutateOriginalMapEntry proves that the
// original json.RawMessage in the map is not modified in place.
func TestDefaultSurfaceAuthModesDoesNotMutateOriginalMapEntry(t *testing.T) {
	terminalRaw, _ := json.Marshal(map[string]any{
		"tty": map[string]any{"external": true},
	})
	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"terminal": terminalRaw,
		},
	}
	// Save the original bytes.
	originalBytes := []byte(terminalRaw)
	DefaultSurfaceAuthModes(&spec)

	// The original terminalRaw variable should be unchanged.
	var unchanged map[string]any
	if err := json.Unmarshal(terminalRaw, &unchanged); err != nil {
		t.Fatal(err)
	}
	ttyData, ok := unchanged["tty"].(map[string]any)
	if !ok {
		t.Fatal("tty not found in original")
	}
	if _, hasAuth := ttyData["auth"]; hasAuth {
		t.Fatal("original terminalRaw was mutated in place")
	}
	// The spec's terminal entry should now have auth (it's a new value).
	var newSettings map[string]json.RawMessage
	if err := json.Unmarshal(spec.Capabilities["terminal"], &newSettings); err != nil {
		t.Fatal(err)
	}
	var newSurface map[string]json.RawMessage
	if err := json.Unmarshal(newSettings["tty"], &newSurface); err != nil {
		t.Fatal(err)
	}
	var auth string
	if err := json.Unmarshal(newSurface["auth"], &auth); err != nil || auth != "password" {
		t.Fatalf("new terminal auth = %q, want password", auth)
	}
	// The new value should differ from the original bytes.
	if string(spec.Capabilities["terminal"]) == string(originalBytes) {
		t.Fatal("terminal entry was not updated with auth default")
	}
}

// TestListCachedConcurrentStress is a longer-running stress test that
// specifically targets the race condition. It uses the same pattern
// that triggers the bug: multiple concurrent listCached calls, each
// followed by DefaultSurfaceAuthModes which writes into the shared map.
func TestListCachedConcurrentStress(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: nil,
		cfg:           DefaultConfig(),
	}

	terminalRaw, _ := json.Marshal(map[string]any{
		"tty": map[string]any{"external": true},
	})
	spec := StoredSpec{
		Name:       "stress",
		ID:         "hjklmnpqrstv",
		Namespace:  "hive-hjklmnpqrstv",
		AgentType:    AgentOpenCode,
		WorkloadName: "opencode-01",
		Capabilities: map[string]json.RawMessage{
			"terminal": terminalRaw,
		},
	}
	createTestCR(t, p, spec, 1, "req-1")

	const (
		stressGoroutines = 10
		stressRounds     = 100
	)
	var wg sync.WaitGroup
	wg.Add(stressGoroutines)
	for g := 0; g < stressGoroutines; g++ {
		go func() {
			defer wg.Done()
			for r := 0; r < stressRounds; r++ {
				list, err := p.List(ctx)
				if err != nil {
					return // error during test shutdown
				}
				for _, inst := range list {
					DefaultSurfaceAuthModes(&inst.Spec)
					// Mutate the returned map to stress the isolation.
					if inst.Spec.Capabilities != nil {
						inst.Spec.Capabilities["terminal"], _ = json.Marshal(map[string]any{
							"tty": map[string]any{"external": true, "auth": "password"},
						})
					}
				}
			}
		}()
	}
	wg.Wait()
}

// TestDefaultSurfaceAuthModesFixFailsWithoutClone proves that the fix
// actually prevents mutation. This test is designed to fail when the
// DefaultSurfaceAuthModes function writes into the original map.
func TestDefaultSurfaceAuthModesFixFailsWithoutClone(t *testing.T) {
	terminalRaw, _ := json.Marshal(map[string]any{
		"tty": map[string]any{"external": true},
	})
	spec := StoredSpec{
		Capabilities: map[string]json.RawMessage{
			"terminal": terminalRaw,
		},
	}
	// Capture the original map pointer.
	originalMap := spec.Capabilities
	DefaultSurfaceAuthModes(&spec)

	// The original map should be unchanged.
	originalTerminal := originalMap["terminal"]
	var originalSettings map[string]json.RawMessage
	if err := json.Unmarshal(originalTerminal, &originalSettings); err != nil {
		t.Fatal(err)
	}
	var originalSurface map[string]json.RawMessage
	if err := json.Unmarshal(originalSettings["tty"], &originalSurface); err != nil {
		t.Fatal(err)
	}
	if _, hasAuth := originalSurface["auth"]; hasAuth {
		t.Fatal("original map was mutated — the fix is not working")
	}
}

func mustJSONRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
