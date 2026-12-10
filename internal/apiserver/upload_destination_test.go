package apiserver

import (
	"context"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/agentseeds"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestResolveUploadDestination(t *testing.T) {
	for _, agent := range instances.AllAgentTypes() {
		for _, tc := range []struct{ dest, want string }{{"uploads", "/uploads"}, {"workspace", "/workspace"}, {"tmp", "/tmp"}, {"config", instances.ConfigHomePathFor(agent)}} {
			subpath := "repo/testdata"
			if tc.dest == "uploads" {
				subpath = ""
			}
			root, sub, err := resolveUploadDestination(instances.ConfigHomePathFor(agent), tc.dest, subpath)
			if err != nil || root != tc.want || sub != subpath {
				t.Errorf("agent=%s dest=%s: got %q %q %v", agent, tc.dest, root, sub, err)
			}
		}
	}
	for _, sub := range []string{"../x", "/etc", "a/../../b", ".git/hooks", "nested/.gitconfig/secret", strings.Repeat("x", 201), strings.Repeat("x/", 10) + "last"} {
		if _, _, err := resolveUploadDestination(instances.ConfigHomePathFor(instances.AgentClaude), "workspace", sub); err == nil {
			t.Errorf("subpath %q accepted", sub)
		}
	}
	if _, _, err := resolveUploadDestination(instances.ConfigHomePathFor(instances.AgentClaude), "uploads", "nested"); err == nil {
		t.Fatal("uploads subpath accepted")
	}
	if _, _, err := resolveUploadDestination(instances.ConfigHomePathFor(instances.AgentClaude), "unknown", ""); err == nil {
		t.Fatal("unknown destination accepted")
	}
}

func TestParseMaxUploadBytes(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
		fail bool
	}{{"", 50 << 20, false}, {"5Mi", 5 << 20, false}, {"0", 0, true}, {"nonsense", 0, true}} {
		got, err := ParseMaxUploadBytes(tc.raw)
		if (err != nil) != tc.fail || (!tc.fail && got != tc.want) {
			t.Errorf("ParseMaxUploadBytes(%q) = %d, %v", tc.raw, got, err)
		}
	}
}

func TestResolvePiConfigUploadDestination(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1alpha1.AgentDefinition{}).Build()
	if err := agentseeds.SeedDefinitions(context.Background(), c, "agenthive"); err != nil {
		t.Fatal(err)
	}
	var definition v1alpha1.AgentDefinition
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "agenthive", Name: "pi"}, &definition); err != nil {
		t.Fatal(err)
	}
	definition.Status.Conditions = []metav1.Condition{{Type: "Valid", Status: metav1.ConditionTrue, Reason: "Valid"}}
	if err := c.Status().Update(context.Background(), &definition); err != nil {
		t.Fatal(err)
	}
	p := &instances.Provisioner{}
	p.SetDefinitionClient(c, "agenthive")
	root, sub, err := resolveUploadDestination(p.ConfigHomePath(context.Background(), instances.AgentType("pi")), "config", "")
	if err != nil || root != "/home/pi/.pi/agent" || sub != "" {
		t.Fatalf("pi config destination = %q %q %v", root, sub, err)
	}
}
