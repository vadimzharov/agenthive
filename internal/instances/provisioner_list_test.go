package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vadimzharov/agenthive/internal/role"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

type listMetadataReaderStub struct {
	CredentialReader
	metadata []CredentialMetadata
}

func (listMetadataReaderStub) CredentialByID(context.Context, string) (CredentialMetadata, bool, error) {
	return CredentialMetadata{}, false, nil
}

func (listMetadataReaderStub) CredentialByName(context.Context, string) (CredentialMetadata, bool, error) {
	return CredentialMetadata{}, false, nil
}

func (listMetadataReaderStub) ResolveCredentialName(context.Context, string, []string) (CredentialMetadata, bool, error) {
	return CredentialMetadata{}, false, nil
}

func (listMetadataReaderStub) AccessibleCredentialIDs(context.Context, string) ([]string, error) {
	return nil, nil
}

func (r listMetadataReaderStub) CredentialMetadataList(context.Context) ([]CredentialMetadata, error) {
	return r.metadata, nil
}

func TestImageOverrideCredentialStampIsIncludedInRenderInputs(t *testing.T) {
	updated := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	reader := listMetadataReaderStub{metadata: []CredentialMetadata{{ID: "pull-id", Name: "private-registry", UpdatedAt: updated}}}
	p := &Provisioner{creds: reader}
	settings := map[string]AgentDefinitionSettings{string(AgentClaude): {Image: &AgentDefinitionImage{Reference: "registry.example/claude@sha256:abcdef", CredentialID: "pull-id"}}}
	inputs := p.specRenderInputs(context.Background(), StoredSpec{AgentType: AgentClaude}, renderInputs{agentDefinitionSettings: settings}, map[string]CredentialMetadata{"pull-id": reader.metadata[0]})
	if got, want := inputs.credentialStamps["pull-id.private-registry"], updated.Format(time.RFC3339Nano); got != want {
		t.Fatalf("override credential stamp = %q, want %q", got, want)
	}
}

func TestFormatInstancesPreservesOrderAndLimitsConcurrency(t *testing.T) {
	specs := make([]StoredSpec, 32)
	for i := range specs {
		specs[i].Name = string(rune('a' + i))
	}
	started := make(chan struct{}, len(specs))
	release := make(chan struct{})
	var active, peak atomic.Int32
	done := make(chan []*Instance, 1)
	go func() {
		done <- formatInstances(context.Background(), specs, func(_ context.Context, spec StoredSpec) *Instance {
			current := active.Add(1)
			for old := peak.Load(); current > old && !peak.CompareAndSwap(old, current); old = peak.Load() {
			}
			started <- struct{}{}
			<-release
			active.Add(-1)
			return &Instance{Spec: spec}
		})
	}()

	for i := 0; i < instanceListFormatConcurrency; i++ {
		<-started
	}
	select {
	case <-started:
		t.Fatal("formatter exceeded the concurrency limit")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	got := <-done
	if peak.Load() > instanceListFormatConcurrency {
		t.Fatalf("peak concurrency = %d, want at most %d", peak.Load(), instanceListFormatConcurrency)
	}
	if len(got) != len(specs) {
		t.Fatalf("got %d instances, want %d", len(got), len(specs))
	}
	for i := range specs {
		if got[i].Spec.Name != specs[i].Name {
			t.Fatalf("result[%d] = %q, want %q", i, got[i].Spec.Name, specs[i].Name)
		}
	}
}

func TestFormatInstancesStopsSchedulingOnCancellation(t *testing.T) {
	specs := make([]StoredSpec, instanceListFormatConcurrency+4)
	started := make(chan struct{}, len(specs))
	block := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan []*Instance, 1)
	go func() {
		done <- formatInstances(ctx, specs, func(context.Context, StoredSpec) *Instance {
			started <- struct{}{}
			<-block
			return &Instance{}
		})
	}()
	for i := 0; i < instanceListFormatConcurrency; i++ {
		<-started
	}
	cancel()
	close(block)
	got := <-done
	if len(got) != instanceListFormatConcurrency {
		t.Fatalf("scheduled %d results after cancellation, want %d", len(got), instanceListFormatConcurrency)
	}
}

func TestListFormatterMatchesSerialMixedInstanceResults(t *testing.T) {
	specs := []StoredSpec{
		{Name: "persistent", AgentType: AgentOpenCode, Mode: "persistent", RequestID: "req-1", ObservedRequest: "req-1"},
		{Name: "task", AgentType: AgentClaude, Mode: "task", TaskStatus: "completed"},
		{Name: "stopped", AgentType: AgentCodex, Mode: "persistent", Stopped: true},
		{Name: "provisioning", AgentType: AgentOpenCode, Mode: "persistent", RequestID: "req-4", ObservedRequest: "req-3"},
	}
	p := &Provisioner{creds: listMetadataReaderStub{}, k8s: fake.NewSimpleClientset()}
	library := map[string]string{"skill": "content"}
	inputs := renderInputs{builtinSkills: map[string]HarnessSkill{}, credentialStamps: map[string]string{"shared": "stamp"}}
	credentials := map[string]CredentialMetadata{}
	serial := make([]*Instance, 0, len(specs))
	for _, spec := range specs {
		specInputs := p.specRenderInputs(context.Background(), spec, inputs, credentials)
		serial = append(serial, p.toInstanceWithLibraryAndFingerprint(context.Background(), spec, library, specInputs, nil, "chart"))
	}
	concurrent := formatInstances(context.Background(), specs, func(ctx context.Context, spec StoredSpec) *Instance {
		specInputs := p.specRenderInputs(ctx, spec, inputs, credentials)
		return p.toInstanceWithLibraryAndFingerprint(ctx, spec, library, specInputs, nil, "chart")
	})
	if !reflect.DeepEqual(concurrent, serial) {
		t.Fatal("concurrent formatting differs from serial formatting")
	}
	if !reflect.DeepEqual(inputs.credentialStamps, map[string]string{"shared": "stamp"}) {
		t.Fatal("per-instance formatting modified shared credential stamps")
	}
}

func TestListCacheCoalescesAndInvalidates(t *testing.T) {
	p := &Provisioner{}
	var computes atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	compute := func(context.Context) ([]*Instance, error) {
		computes.Add(1)
		close(started)
		<-release
		return []*Instance{{Spec: StoredSpec{Name: "shared"}}}, nil
	}
	var wg sync.WaitGroup
	ready := make(chan struct{}, 8)
	cancelledDone := make(chan error, 1)
	var cancel context.CancelFunc
	var cancelled context.Context
	cancelled, cancel = context.WithCancel(role.With(context.Background(), "user"))
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx := role.With(context.Background(), "user")
			if i == 0 {
				ctx = cancelled
			}
			ready <- struct{}{}
			got, err := p.listCached(ctx, compute)
			if i == 0 {
				cancelledDone <- err
				return
			}
			if err != nil || len(got) != 1 || got[0].Spec.Name != "shared" {
				t.Errorf("list result = %#v, err %v", got, err)
			}
		}(i)
	}
	<-started
	for i := 0; i < 8; i++ {
		<-ready
	}
	cancel()
	if err := <-cancelledDone; err != context.Canceled {
		t.Fatalf("cancelled request error = %v, want context.Canceled", err)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if got := computes.Load(); got != 1 {
		t.Fatalf("concurrent list computations = %d, want 1", got)
	}

	_, err := p.listCached(role.With(context.Background(), "user"), func(context.Context) ([]*Instance, error) {
		computes.Add(1)
		return []*Instance{{Spec: StoredSpec{Name: "cached"}}}, nil
	})
	if err != nil || computes.Load() != 1 {
		t.Fatalf("cached read recomputed: count=%d err=%v", computes.Load(), err)
	}
	p.invalidateInstanceList()
	_, err = p.listCached(context.Background(), func(context.Context) ([]*Instance, error) {
		computes.Add(1)
		return []*Instance{{Spec: StoredSpec{Name: "fresh"}}}, nil
	})
	if err != nil || computes.Load() != 2 {
		t.Fatalf("invalidated list count=%d err=%v, want 2", computes.Load(), err)
	}
}

func TestListCacheSeparatesAdminSystemTags(t *testing.T) {
	p := &Provisioner{}
	compute := func(ctx context.Context) ([]*Instance, error) {
		return []*Instance{{SystemTags: systemTags(StoredSpec{Owner: "local:alice"}, ctx)}}, nil
	}
	admin, err := p.listCached(role.With(context.Background(), "admin"), compute)
	if err != nil || len(admin[0].SystemTags) != 3 {
		t.Fatalf("admin list tags = %#v, err %v", admin, err)
	}
	user, err := p.listCached(role.With(context.Background(), "user"), compute)
	if err != nil || len(user[0].SystemTags) != 2 {
		t.Fatalf("user list tags = %#v, err %v", user, err)
	}
}

func TestInstanceListKubernetesCallCounts(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec StoredSpec
	}{
		{name: "persistent", spec: StoredSpec{Name: "plain", ID: "plain", Namespace: "hive-plain", AgentType: AgentOpenCode, Mode: "persistent"}},
		{name: "browser-and-buildkit", spec: StoredSpec{Name: "full", ID: "full", Namespace: "hive-full", AgentType: AgentOpenCode, Mode: "persistent", BrowserEnabled: true, BuildkitEnabled: true, Capabilities: map[string]json.RawMessage{"browser": json.RawMessage(`{}`), "buildkit": json.RawMessage(`{}`)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			calls := map[string]int{}
			client.PrependReactor("*", "*", func(action ktesting.Action) (bool, runtime.Object, error) {
				calls[fmt.Sprintf("%s/%s", action.GetVerb(), action.GetResource().Resource)]++
				return false, nil, nil
			})
			p := &Provisioner{k8s: client}
			if tc.spec.BuildkitEnabled {
				p.agentSettings = NewAgentSettingsStore(client, "agenthive")
			}
			p.toInstanceWithLibraryAndFingerprint(context.Background(), tc.spec, nil, renderInputs{}, nil, "chart")
			total := 0
			for _, count := range calls {
				total += count
			}
			if total == 0 {
				t.Fatal("instance formatting made no Kubernetes API calls")
			}
			t.Logf("calls per agent: total=%d breakdown=%s", total, formatCallCounts(calls))
		})
	}
}

func formatCallCounts(calls map[string]int) string {
	keys := make([]string, 0, len(calls))
	for key := range calls {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", key, calls[key]))
	}
	return strings.Join(parts, ", ")
}
