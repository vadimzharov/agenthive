package instances

import (
	"context"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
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

func TestAgentImageChangeUsesLastRunImageWhileStopped(t *testing.T) {
	inputs := renderInputs{agentDefinitionSettings: map[string]AgentDefinitionSettings{
		string(AgentOpenCode): {Image: &AgentDefinitionImage{Reference: "ghcr.io/anomalyco/opencode:2.6.7"}},
	}}
	statefulSet := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: "opencode-01", Namespace: "hive-agent"},
		Spec:       appsv1.StatefulSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Image: "ghcr.io/anomalyco/opencode:2.6.7"}}}}},
	}
	provisioner := &Provisioner{k8s: fake.NewSimpleClientset(statefulSet)}
	base := StoredSpec{ID: "agent", Name: "agent", Namespace: "hive-agent", WorkloadName: "opencode-01", AgentType: AgentOpenCode, Mode: "persistent"}

	for _, action := range []string{"start after stop", "edit while stopped", "update while stopped"} {
		t.Run(action, func(t *testing.T) {
			spec := base
			spec.LastRunAgentImageCR = "ghcr.io/anomalyco/opencode:1.19.6"
			got := provisioner.toInstanceWithLibraryAndFingerprint(context.Background(), spec, nil, inputs, nil, "chart")
			if got.AgentImageChange == nil || got.AgentImageChange.Warning == nil || got.AgentImageChange.Warning.Code != "opencode-v1-to-v2" {
				t.Fatalf("stopped agent change = %#v, want v1-to-v2 warning", got.AgentImageChange)
			}
		})
	}

	legacy := provisioner.toInstanceWithLibraryAndFingerprint(context.Background(), base, nil, inputs, nil, "chart")
	if legacy.AgentImageChange != nil && legacy.AgentImageChange.Warning != nil {
		t.Fatalf("agent without last-run status = %#v, want current fallback without warning", legacy.AgentImageChange)
	}

	base.LastRunAgentImageCR = "ghcr.io/anomalyco/opencode:2.6.7"
	started := provisioner.toInstanceWithLibraryAndFingerprint(context.Background(), base, nil, inputs, nil, "chart")
	if started.AgentImageChange != nil && started.AgentImageChange.Warning != nil {
		t.Fatalf("after v2 starts, change = %#v, want no warning", started.AgentImageChange)
	}
}

func TestStartedAgentContainerImageRequiresAStartedContainer(t *testing.T) {
	started := metav1.Now()
	for _, tc := range []struct {
		name  string
		state corev1.ContainerState
		last  corev1.ContainerState
		want  string
	}{
		{name: "waiting", state: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}},
		{name: "running", state: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}}, want: "opencode:1.19.6"},
		{name: "terminated after run", state: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{StartedAt: started}}, want: "opencode:1.19.6"},
		{name: "previous run", last: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{StartedAt: started}}, want: "opencode:1.19.6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Image: "opencode:1.19.6"}}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: tc.state, LastTerminationState: tc.last}}}}
			if got := startedAgentContainerImage(pod); got != tc.want {
				t.Fatalf("started image = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRecordLastRunAgentImageKeepsTheLastStartedPodImage(t *testing.T) {
	ctx := context.Background()
	const ns = "hive-agent"
	kube := fake.NewSimpleClientset()
	dyn := newFakeDynamic()
	crObject, err := toUnstructured(&v1alpha1.AgentInstance{
		TypeMeta:   metav1.TypeMeta{APIVersion: v1alpha1.GroupVersion.String(), Kind: "AgentInstance"},
		ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "agenthive"},
		Spec:       v1alpha1.AgentInstanceSpec{Name: "agent", ID: "agent", Namespace: ns, AgentType: string(AgentOpenCode), WorkloadName: "opencode-01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(agentInstanceGVR).Namespace("agenthive").Create(ctx, crObject, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	store := NewStore(kube, dyn, "agenthive")
	provisioner := &Provisioner{k8s: kube, store: store}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "opencode-01-0", Namespace: ns},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Image: "opencode:1.19.6"}}},
		Status:     corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}}}},
	}
	if _, err := kube.CoreV1().Pods(ns).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	cr, err := store.GetCR(ctx, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err := provisioner.recordLastRunAgentImage(ctx, cr); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetCR(ctx, "agent")
	if got.Status.LastRunAgentImage != "" {
		t.Fatalf("image before agent started = %q, want empty", got.Status.LastRunAgentImage)
	}

	started := metav1.Now()
	pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}}
	if _, err := kube.CoreV1().Pods(ns).Update(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := provisioner.recordLastRunAgentImage(ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetCR(ctx, "agent")
	if got.Status.LastRunAgentImage != "opencode:1.19.6" {
		t.Fatalf("recorded image = %q, want opencode:1.19.6", got.Status.LastRunAgentImage)
	}

	pod.Spec.Containers[0].Image = "opencode:2.6.7"
	pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}
	if _, err := kube.CoreV1().Pods(ns).Update(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := provisioner.recordLastRunAgentImage(ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetCR(ctx, "agent")
	if got.Status.LastRunAgentImage != "opencode:1.19.6" {
		t.Fatalf("image during v2 startup = %q, want previous v1 image", got.Status.LastRunAgentImage)
	}

	pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Now()}}
	if _, err := kube.CoreV1().Pods(ns).Update(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := provisioner.recordLastRunAgentImage(ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetCR(ctx, "agent")
	if got.Status.LastRunAgentImage != "opencode:2.6.7" {
		t.Fatalf("image after v2 started = %q, want opencode:2.6.7", got.Status.LastRunAgentImage)
	}
}
