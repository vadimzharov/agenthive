package instances

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestComputeAgentImageChange(t *testing.T) {
	for _, tc := range []struct{ name, from, to, want string }{
		{"v1 to v2", "ghcr.io/anomalyco/opencode:1.19.6", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-v1-to-v2"},
		{"v2 to v2", "ghcr.io/anomalyco/opencode:2.6.6", "ghcr.io/anomalyco/opencode:2.6.7", ""},
		{"v1 to v1", "ghcr.io/anomalyco/opencode:1.19.5", "ghcr.io/anomalyco/opencode:1.19.6", ""},
		{"latest", "ghcr.io/anomalyco/opencode:latest", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-version-unknown"},
		{"digest", "ghcr.io/anomalyco/opencode@sha256:abc", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-version-unknown"},
		{"custom", "example/opencode:custom", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-version-unknown"},
		{"stopped agent", "ghcr.io/anomalyco/opencode:1.19.6", "ghcr.io/anomalyco/opencode:2.6.7", "opencode-v1-to-v2"},
		{"pinned image unchanged", "example/opencode:custom", "example/opencode:custom", ""},
		{"edited definition", "ghcr.io/anomalyco/opencode:1.19.6", "example/opencode:2.6.7", "opencode-v1-to-v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeAgentImageChange(AgentOpenCode, "persistent", tc.from, tc.to)
			if tc.want == "" {
				if got != nil && got.Warning != nil {
					t.Fatalf("change = %#v, want no warning", got)
				}
				return
			}
			if got == nil || got.Warning == nil || got.Warning.Code != tc.want {
				t.Fatalf("change = %#v, want warning %q", got, tc.want)
			}
		})
	}
	if got := ComputeAgentImageChange(AgentClaude, "persistent", "a:1.0.0", "a:2.0.0"); got != nil {
		t.Fatalf("Claude change = %#v", got)
	}
	if got := ComputeAgentImageChange(AgentOpenCode, "task", "a:1.0.0", "a:2.0.0"); got != nil {
		t.Fatalf("task change = %#v", got)
	}
}

func TestAgentImageChangeUsesCallerImageWithoutGuessing(t *testing.T) {
	p := &Provisioner{k8s: fake.NewSimpleClientset()}
	inputs := renderInputs{agentDefinitionSettings: map[string]AgentDefinitionSettings{
		string(AgentOpenCode): {Image: &AgentDefinitionImage{Reference: "ghcr.io/anomalyco/opencode:2.6.7"}},
	}}
	latest := StoredSpec{ID: "latest", Name: "latest", Namespace: "hive-latest", AgentType: AgentOpenCode, Mode: "persistent", ImageRepository: "ghcr.io/anomalyco/opencode", ImageTag: "latest"}
	got := p.toInstanceWithLibraryAndFingerprint(context.Background(), latest, nil, inputs, nil, "chart")
	if got.AgentImageChange == nil || got.AgentImageChange.Warning == nil || got.AgentImageChange.Warning.Code != "opencode-version-unknown" {
		t.Fatalf("latest caller image change = %#v, want unknown-version warning", got.AgentImageChange)
	}
	digest := latest
	digest.ID, digest.Name, digest.Namespace = "digest", "digest", "hive-digest"
	digest.ImageRepository, digest.ImageTag, digest.WorkloadName = "", "", "opencode-01"
	pDigest := &Provisioner{k8s: fake.NewSimpleClientset(&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "opencode-01", Namespace: "hive-digest"}, Spec: appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Image: "ghcr.io/anomalyco/opencode@sha256:abc"}}}}}})}
	got = pDigest.toInstanceWithLibraryAndFingerprint(context.Background(), digest, nil, inputs, nil, "chart")
	if got.AgentImageChange == nil || got.AgentImageChange.Warning == nil || got.AgentImageChange.Warning.Code != "opencode-version-unknown" {
		t.Fatalf("digest caller image change = %#v, want unknown-version warning", got.AgentImageChange)
	}
	unknown := StoredSpec{ID: "unknown", Name: "unknown", Namespace: "hive-unknown", AgentType: AgentOpenCode, Mode: "persistent"}
	got = p.toInstanceWithLibraryAndFingerprint(context.Background(), unknown, nil, inputs, nil, "chart")
	if got.AgentImageChange != nil {
		t.Fatalf("unknown current caller image was guessed: %#v", got.AgentImageChange)
	}
}

func TestCurrentAgentContainerImageUsesPodThenStatefulSet(t *testing.T) {
	spec := StoredSpec{Name: "opencode", AgentType: AgentOpenCode, WorkloadName: "oc-01"}
	sts := []appsv1.StatefulSet{{ObjectMeta: metav1.ObjectMeta{Name: "oc-01"}, Spec: appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Image: "opencode:2.6.7"}}}}}}}
	if got := currentAgentContainerImage(spec, sts, nil); got != "opencode:2.6.7" {
		t.Fatalf("stopped image = %q", got)
	}
	pods := []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "oc-01-0"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Image: "opencode:1.19.6"}}}}}
	if got := currentAgentContainerImage(spec, sts, pods); got != "opencode:1.19.6" {
		t.Fatalf("running pod image = %q", got)
	}
}
