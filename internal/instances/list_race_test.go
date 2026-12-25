package instances

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"sync"
	"testing"
)

// externalSurfacesWithoutAuth is how URLs created before v0.10.0 are stored.
func externalSurfacesWithoutAuth() map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example.com"}}`),
		"browser":  json.RawMessage(`{"web":{"external":true,"host":"browser.example.com"}}`),
	}
}

func TestDefaultSurfaceAuthModesLeavesSharedMapUnchanged(t *testing.T) {
	shared := externalSurfacesWithoutAuth()
	before := maps.Clone(shared)
	spec := StoredSpec{Capabilities: shared}
	DefaultSurfaceAuthModes(&spec)
	if !reflect.DeepEqual(shared, before) {
		t.Fatalf("shared map changed: %s", shared)
	}
	for id, key := range map[string]string{"terminal": "tty", "browser": "web"} {
		var settings map[string]struct {
			Auth string `json:"auth"`
		}
		if err := json.Unmarshal(spec.Capabilities[id], &settings); err != nil {
			t.Fatal(err)
		}
		if settings[key].Auth != "password" {
			t.Errorf("%s auth = %q, want password", id, settings[key].Auth)
		}
	}
}

func TestListResultsDoNotShareCapabilities(t *testing.T) {
	p := &Provisioner{}
	compute := func(context.Context) ([]*Instance, error) {
		return []*Instance{{Spec: StoredSpec{Capabilities: externalSurfacesWithoutAuth()}}, {}}, nil
	}
	first, err := p.listCached(context.Background(), compute)
	if err != nil {
		t.Fatal(err)
	}
	first[0].Spec.Capabilities["terminal"] = json.RawMessage(`{}`)
	second, err := p.listCached(context.Background(), compute)
	if err != nil {
		t.Fatal(err)
	}
	if want := externalSurfacesWithoutAuth(); !reflect.DeepEqual(second[0].Spec.Capabilities, want) {
		t.Fatalf("cached capabilities = %s, want %s", second[0].Spec.Capabilities, want)
	}
	if second[1].Spec.Capabilities != nil {
		t.Fatal("nil capabilities became an empty map")
	}
}

// The Go runtime aborts on concurrent map writes even without -race, so a
// regression crashes this test (#1273).
func TestConcurrentListsWithSurfaceAuthDefaults(t *testing.T) {
	compute := func(context.Context) ([]*Instance, error) {
		return []*Instance{{Spec: StoredSpec{Capabilities: externalSurfacesWithoutAuth()}}}, nil
	}
	for round := 0; round < 1000; round++ {
		p := &Provisioner{}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				list, err := p.listCached(context.Background(), compute)
				if err != nil {
					t.Error(err)
					return
				}
				DefaultSurfaceAuthModes(&list[0].Spec)
			}()
		}
		close(start)
		wg.Wait()
	}
}
