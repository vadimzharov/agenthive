package instances

import (
	"context"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func newTestSkillManager(t *testing.T, client *fake.Clientset) *CustomSkillManager {
	t.Helper()
	return NewCustomSkillManager(client, "agenthive")
}

// TestPFillPendingSkillConfigMapNoRestart verifies that a skill ConfigMap
// content change does NOT set pending, while a non-skill ConfigMap change
// still does.
func TestPFillPendingSkillConfigMapNoRestart(t *testing.T) {
	now := time.Now()
	after := now.Add(1 * time.Minute)

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	// PodSpec with a skill ConfigMap volume and a regular ConfigMap volume.
	podSpec := corev1.PodSpec{
		Volumes: []corev1.Volume{
			{Name: "skill-my-skill", VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "hive-bcdfghjklmnp-skill-my-skill"}},
			}},
			{Name: "settings-cm", VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "dev-01-settings"}},
			}},
		},
		Containers: []corev1.Container{
			{Name: "agent", VolumeMounts: []corev1.VolumeMount{
				{Name: "skill-my-skill", MountPath: "/skills"},
				{Name: "settings-cm", MountPath: "/settings"},
			}},
		},
	}

	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "dev-01-0",
			Namespace: "hive-bcdfghjklmnp",
			Labels:    map[string]string{"app": "dev"},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now)}}},
			},
		},
	}

	// lastChanged: skill ConfigMap changed after pod started.
	lastChanged := func(ref objectRef) (time.Time, bool) {
		if ref.name == "hive-bcdfghjklmnp-skill-my-skill" {
			return after, true
		}
		if ref.name == "dev-01-settings" {
			return after, true
		}
		return time.Time{}, false
	}

	w := workloadRestartState{}
	pFillPending(&w, spec, selector, podSpec, []corev1.Pod{pod}, lastChanged)

	// Should be pending because of the non-skill ConfigMap change.
	if !w.pending {
		t.Error("expected pending = true (non-skill ConfigMap changed)")
	}

	// The skill ConfigMap change should NOT appear in reasons.
	for _, reason := range w.reasons {
		if strings.Contains(reason, "skill-my-skill") {
			t.Errorf("skill ConfigMap should not appear in reasons, got: %s", reason)
		}
	}
}

// TestPFillPendingSkillConfigMapOnlyNoRestart verifies that when ONLY a skill
// ConfigMap changes, pending remains false.
func TestPFillPendingSkillConfigMapOnlyNoRestart(t *testing.T) {
	now := time.Now()
	after := now.Add(1 * time.Minute)

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	podSpec := corev1.PodSpec{
		Volumes: []corev1.Volume{
			{Name: "skill-my-skill", VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "hive-bcdfghjklmnp-skill-my-skill"}},
			}},
		},
		Containers: []corev1.Container{
			{Name: "agent", VolumeMounts: []corev1.VolumeMount{
				{Name: "skill-my-skill", MountPath: "/skills"},
			}},
		},
	}

	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "dev-01-0",
			Namespace: "hive-bcdfghjklmnp",
			Labels:    map[string]string{"app": "dev"},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now)}}},
			},
		},
	}

	lastChanged := func(ref objectRef) (time.Time, bool) {
		if ref.name == "hive-bcdfghjklmnp-skill-my-skill" {
			return after, true
		}
		return time.Time{}, false
	}

	w := workloadRestartState{}
	pFillPending(&w, spec, selector, podSpec, []corev1.Pod{pod}, lastChanged)

	if w.pending {
		t.Error("expected pending = false when only skill ConfigMap changes")
	}
	if len(w.reasons) > 0 {
		t.Errorf("expected no reasons, got: %v", w.reasons)
	}
}

// TestPFillPendingNonSkillConfigMapDoesRestart verifies that a regular
// (non-skill) ConfigMap change still sets pending.
func TestPFillPendingNonSkillConfigMapDoesRestart(t *testing.T) {
	now := time.Now()
	after := now.Add(1 * time.Minute)

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
	}

	podSpec := corev1.PodSpec{
		Volumes: []corev1.Volume{
			{Name: "settings-cm", VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "dev-01-settings"}},
			}},
		},
		Containers: []corev1.Container{
			{Name: "agent", VolumeMounts: []corev1.VolumeMount{
				{Name: "settings-cm", MountPath: "/settings"},
			}},
		},
	}

	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "dev-01-0",
			Namespace: "hive-bcdfghjklmnp",
			Labels:    map[string]string{"app": "dev"},
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now)}}},
			},
		},
	}

	lastChanged := func(ref objectRef) (time.Time, bool) {
		if ref.name == "dev-01-settings" {
			return after, true
		}
		return time.Time{}, false
	}

	w := workloadRestartState{}
	pFillPending(&w, spec, selector, podSpec, []corev1.Pod{pod}, lastChanged)

	if !w.pending {
		t.Error("expected pending = true for non-skill ConfigMap change")
	}
}

// TestStatefulSetOnDeleteSkillAttachRestartPending verifies that a newly
// attached skill (which changes the pod template / updateRevision) yields
// restartPending through statefulSetOnDeleteState.
func TestStatefulSetOnDeleteSkillAttachRestartPending(t *testing.T) {
	now := time.Now()

	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "dev-01",
			Namespace:  "hive-bcdfghjklmnp",
			Generation: 2,
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       func() *int32 { r := int32(1); return &r }(),
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType},
			Selector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "dev"}},
		},
		Status: appsv1.StatefulSetStatus{
			Replicas:           1,
			UpdatedReplicas:    1,
			ReadyReplicas:      1,
			ObservedGeneration: 2,
			UpdateRevision:     "new-revision",
		},
	}

	// Pod has old revision hash (different from updateRevision).
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "dev-01-0",
			Namespace: "hive-bcdfghjklmnp",
			Labels: map[string]string{
				"app":                      "dev",
				"controller-revision-hash": "old-revision",
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{
				{Name: "agent", Ready: true},
			},
		},
	}

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CreatedAt: now, UpdatedAt: now,
		CustomSkills:        []string{"my-skill"},
		AppliedCustomSkills: map[string]string{"my-skill": "hash1"},
	}

	pending, _, restarting := statefulSetOnDeleteState(sts, []corev1.Pod{pod}, spec)

	if !pending {
		t.Error("expected pending = true (pod revision != updateRevision)")
	}
	if restarting {
		t.Error("expected restarting = false (pod not being deleted)")
	}
}

// TestGetSkillsOutdated covers the main cases: outdated skill with both
// contents, missing instance ConfigMap (appliedContent null), skill removed
// from library (libraryContent null), and nothing outdated.
func TestGetSkillsOutdated(t *testing.T) {
	ctx := context.Background()

	// Create fake clientset with the instance namespace ConfigMap and
	// the custom skill ConfigMap in the agenthive namespace.
	k8s := fake.NewSimpleClientset(
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "hive-bcdfghjklmnp-skill-my-skill",
				Namespace: "hive-bcdfghjklmnp",
			},
			Data: map[string]string{
				"SKILL.md": "---\nname: my-skill\ndescription: \"old\"\n---\n\nold body",
			},
		},
		// Custom skill ConfigMap in agenthive namespace.
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "agenthive-skill-my-skill",
				Namespace: "agenthive",
				Labels:    map[string]string{"agenthive.io/custom-skill": "true"},
			},
			Data: map[string]string{
				"skill.json": `{"name":"my-skill","description":"new desc","body":"new body","contentHash":"abc123"}`,
			},
		},
	)

	skills := newTestSkillManager(t, k8s)
	p := &Provisioner{
		k8s:          k8s,
		customSkills: skills,
	}

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CustomSkills:        []string{"my-skill"},
		AppliedCustomSkills: map[string]string{"my-skill": "old-hash"},
	}

	entries := p.GetSkillsOutdated(ctx, spec)

	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}

	entry := entries[0]
	if entry.Name != "my-skill" {
		t.Errorf("name = %q, want %q", entry.Name, "my-skill")
	}
	if entry.AppliedContent == nil {
		t.Error("appliedContent should not be nil")
	} else if !strings.Contains(*entry.AppliedContent, "old body") {
		t.Errorf("appliedContent = %q, should contain 'old body'", *entry.AppliedContent)
	}
	if entry.LibraryContent == nil {
		t.Error("libraryContent should not be nil")
	} else if !strings.Contains(*entry.LibraryContent, "new body") {
		t.Errorf("libraryContent = %q, should contain 'new body'", *entry.LibraryContent)
	}
}

// TestGetSkillsOutdatedMissingConfigMap verifies that when the instance
// ConfigMap is missing, appliedContent is nil.
func TestGetSkillsOutdatedMissingConfigMap(t *testing.T) {
	ctx := context.Background()

	k8s := fake.NewSimpleClientset(
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "agenthive-skill-my-skill",
				Namespace: "agenthive",
				Labels:    map[string]string{"agenthive.io/custom-skill": "true"},
			},
			Data: map[string]string{
				"skill.json": `{"name":"my-skill","description":"desc","body":"body","contentHash":"abc123"}`,
			},
		},
	)

	skills := newTestSkillManager(t, k8s)
	p := &Provisioner{
		k8s:          k8s,
		customSkills: skills,
	}

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CustomSkills:        []string{"my-skill"},
		AppliedCustomSkills: map[string]string{"my-skill": "old-hash"},
	}

	entries := p.GetSkillsOutdated(ctx, spec)

	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}

	if entries[0].AppliedContent != nil {
		t.Error("appliedContent should be nil when ConfigMap is missing")
	}
}

// TestGetSkillsOutdatedSkillRemovedFromLibrary verifies that when a skill
// is removed from the library, libraryContent is nil.
func TestGetSkillsOutdatedSkillRemovedFromLibrary(t *testing.T) {
	ctx := context.Background()

	k8s := fake.NewSimpleClientset(
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "hive-bcdfghjklmnp-skill-my-skill",
				Namespace: "hive-bcdfghjklmnp",
			},
			Data: map[string]string{
				"SKILL.md": "---\nname: my-skill\ndescription: \"old\"\n---\n\nold body",
			},
		},
		// No custom skill ConfigMap in agenthive namespace — skill was deleted.
	)

	skills := newTestSkillManager(t, k8s)
	p := &Provisioner{
		k8s:          k8s,
		customSkills: skills,
	}

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CustomSkills:        []string{"my-skill"},
		AppliedCustomSkills: map[string]string{"my-skill": "old-hash"},
	}

	entries := p.GetSkillsOutdated(ctx, spec)

	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}

	if entries[0].LibraryContent != nil {
		t.Error("libraryContent should be nil when skill is removed from library")
	}
}

// TestGetSkillsOutdatedNothingOutdated verifies that when nothing is
// outdated, the result is an empty array (not nil).
func TestGetSkillsOutdatedNothingOutdated(t *testing.T) {
	ctx := context.Background()

	k8s := fake.NewSimpleClientset(
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "agenthive-skill-my-skill",
				Namespace: "agenthive",
				Labels:    map[string]string{"agenthive.io/custom-skill": "true"},
			},
			Data: map[string]string{
				"skill.json": `{"name":"my-skill","description":"desc","body":"body","contentHash":"same-hash"}`,
			},
		},
	)

	skills := newTestSkillManager(t, k8s)
	p := &Provisioner{
		k8s:          k8s,
		customSkills: skills,
	}

	spec := StoredSpec{
		Name: "dev", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp",
		AgentType: AgentOpenCode, WorkloadName: "dev-01",
		CustomSkills:        []string{"my-skill"},
		AppliedCustomSkills: map[string]string{"my-skill": "same-hash"},
	}

	entries := p.GetSkillsOutdated(ctx, spec)

	if len(entries) != 0 {
		t.Errorf("expected 0 entries, got %d", len(entries))
	}
	if entries == nil {
		t.Error("expected non-nil empty slice, got nil")
	}
}
