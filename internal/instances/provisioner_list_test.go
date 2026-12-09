package instances

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"
)

type listMetadataReaderStub struct{ CredentialReader }

func (listMetadataReaderStub) CredentialByID(context.Context, string) (CredentialMetadata, bool, error) {
	return CredentialMetadata{}, false, nil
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
