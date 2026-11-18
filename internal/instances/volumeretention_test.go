package instances

import (
	"context"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestPvcRole(t *testing.T) {
	cases := []struct {
		name string
		pvc  string
		want string
	}{
		// volumeClaimTemplate shape: <role>-<sts>-<ordinal>
		{name: "config vct", pvc: "config-opencode-01-0", want: "config"},
		{name: "data vct", pvc: "data-claude-01-0", want: "data"},
		{name: "workspace vct", pvc: "workspace-codex-01-0", want: "workspace"},
		{name: "code-server-data vct", pvc: "code-server-data-opencode-01-0", want: "code-server-data"},

		// Standalone PVC shape: <release>-<role>
		{name: "workspace standalone", pvc: "release-workspace", want: "workspace"},
		{name: "code-server-data standalone", pvc: "release-code-server-data", want: "code-server-data"},
		{name: "config standalone", pvc: "myinstance-config", want: "config"},

		// Not retained
		{name: "buildkitd-cache", pvc: "release-buildkitd-cache", want: ""},
		{name: "registry-data", pvc: "release-registry-data", want: ""},
		{name: "unknown", pvc: "release-something-else", want: ""},
		{name: "empty", pvc: "", want: ""},

		// Edge cases
		{name: "config prefix but no suffix", pvc: "config-only", want: ""},
		{name: "data prefix but no suffix", pvc: "data-xyz", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pvcRole(tc.pvc)
			if got != tc.want {
				t.Errorf("pvcRole(%q) = %q, want %q", tc.pvc, got, tc.want)
			}
		})
	}
}

func TestNormalizeRetention(t *testing.T) {
	if got := normalizeRetention(""); got != "delete" {
		t.Errorf("normalizeRetention(\"\") = %q, want \"delete\"", got)
	}
	if got := normalizeRetention("delete"); got != "delete" {
		t.Errorf("normalizeRetention(\"delete\") = %q, want \"delete\"", got)
	}
	if got := normalizeRetention("retain"); got != "retain" {
		t.Errorf("normalizeRetention(\"retain\") = %q, want \"retain\"", got)
	}
}

func TestValidateVolumeRetentionPolicy(t *testing.T) {
	cases := []struct {
		policy string
		want   bool
	}{
		{"", true},
		{"delete", true},
		{"retain", true},
		{"RETAIN", false},
		{"keep", false},
		{"foo", false},
	}
	for _, tc := range cases {
		t.Run(tc.policy, func(t *testing.T) {
			err := ValidateVolumeRetentionPolicy(tc.policy)
			if tc.want && err != nil {
				t.Errorf("ValidateVolumeRetentionPolicy(%q) = %v, want nil", tc.policy, err)
			}
			if !tc.want && err == nil {
				t.Errorf("ValidateVolumeRetentionPolicy(%q) = nil, want error", tc.policy)
			}
		})
	}
}

func TestRetainPersistentVolumes(t *testing.T) {
	ns := "hive-testid01"
	spec := StoredSpec{
		Name:      "test",
		ID:        "testid01",
		Namespace: ns,
		AgentType: AgentOpenCode,
	}

	bound := corev1.ClaimBound
	pvcConfig := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "config-opencode-01-0", Namespace: ns},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: bound},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-config", AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce"}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{}}},
	}
	pvcData := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data-opencode-01-0", Namespace: ns},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: bound},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-data", AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce"}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{}}},
	}
	// Skipped: buildkitd-cache (not a retained role)
	pvcBuildkitd := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "release-buildkitd-cache", Namespace: ns},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: bound},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-buildkitd", AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce"}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{}}},
	}
	// Skipped: not Bound
	pvcWorkspace := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "workspace-opencode-01-0", Namespace: ns},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-workspace", AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce"}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{}}},
	}

	pvConfig := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "pv-config"},
		Spec:       corev1.PersistentVolumeSpec{PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimDelete},
	}
	pvData := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "pv-data"},
		Spec:       corev1.PersistentVolumeSpec{PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimDelete},
	}
	pvBuildkitd := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "pv-buildkitd"},
		Spec:       corev1.PersistentVolumeSpec{PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimDelete},
	}

	client := fake.NewSimpleClientset(
		pvcConfig, pvcData, pvcBuildkitd, pvcWorkspace,
		pvConfig, pvData, pvBuildkitd,
	)
	p := &Provisioner{k8s: client}

	if err := p.retainPersistentVolumes(context.Background(), spec); err != nil {
		t.Fatalf("retainPersistentVolumes: %v", err)
	}

	// The fake client doesn't apply JSON patches in-memory, so verify via
	// recorded actions: two patch calls (config + data), none for buildkitd.
	var patchCount int
	var patchedPVs []string
	for _, a := range client.Actions() {
		pa, ok := a.(ktesting.PatchAction)
		if !ok {
			continue
		}
		if pa.GetResource().Resource == "persistentvolumes" {
			patchCount++
			patchedPVs = append(patchedPVs, pa.GetName())
		}
	}
	if patchCount != 2 {
		t.Errorf("want 2 PV patches, got %d: %v", patchCount, patchedPVs)
	}

	// Verify the patch payloads contain the expected fields.
	for _, a := range client.Actions() {
		pa, ok := a.(ktesting.PatchAction)
		if !ok || pa.GetResource().Resource != "persistentvolumes" {
			continue
		}
		payload := string(pa.GetPatch())
		if !strings.Contains(payload, "Retain") {
			t.Errorf("patch for %s missing Retain policy: %s", pa.GetName(), payload)
		}
		if !strings.Contains(payload, "agenthive.io/instance-id") {
			t.Errorf("patch for %s missing instance-id label: %s", pa.GetName(), payload)
		}
		if !strings.Contains(payload, "agenthive.io/volume-role") {
			t.Errorf("patch for %s missing volume-role label: %s", pa.GetName(), payload)
		}
	}
}

func TestRetainPersistentVolumesIdempotent(t *testing.T) {
	ns := "hive-testid01"
	spec := StoredSpec{
		Name:      "test",
		ID:        "testid01",
		Namespace: ns,
		AgentType: AgentOpenCode,
	}

	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "config-opencode-01-0", Namespace: ns},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-config", AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce"}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{}}},
	}
	pv := &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "pv-config"},
		Spec:       corev1.PersistentVolumeSpec{PersistentVolumeReclaimPolicy: corev1.PersistentVolumeReclaimRetain}, // already retained
	}

	client := fake.NewSimpleClientset(pvc, pv)
	p := &Provisioner{k8s: client}

	// Should succeed — even though already Retain, the PV still gets labeled.
	if err := p.retainPersistentVolumes(context.Background(), spec); err != nil {
		t.Fatalf("retainPersistentVolumes: %v", err)
	}

	// Verify a patch was sent with the labels (idempotent merge patch).
	var patchCount int
	for _, a := range client.Actions() {
		if pa, ok := a.(ktesting.PatchAction); ok && pa.GetResource().Resource == "persistentvolumes" {
			patchCount++
			payload := string(pa.GetPatch())
			if !strings.Contains(payload, "agenthive.io/instance-id") {
				t.Errorf("patch missing instance-id label: %s", payload)
			}
			if !strings.Contains(payload, "agenthive.io/volume-role") {
				t.Errorf("patch missing volume-role label: %s", payload)
			}
			// The reclaimPolicy patch should still be present (idempotent on API server).
			if !strings.Contains(payload, "Retain") {
				t.Errorf("patch missing Retain policy: %s", payload)
			}
		}
	}
	if patchCount != 1 {
		t.Errorf("want 1 patch for already-retained PV, got %d", patchCount)
	}
}

func TestRetainPersistentVolumesEmptyNamespace(t *testing.T) {
	ns := "hive-empty"
	spec := StoredSpec{
		Name:      "test",
		ID:        "testid01",
		Namespace: ns,
		AgentType: AgentOpenCode,
	}

	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client}

	// Should succeed with no PVCs to process.
	if err := p.retainPersistentVolumes(context.Background(), spec); err != nil {
		t.Fatalf("retainPersistentVolumes: %v", err)
	}
}

func TestRetainPersistentVolumesGetError(t *testing.T) {
	ns := "hive-testid01"
	spec := StoredSpec{
		Name:      "test",
		ID:        "testid01",
		Namespace: ns,
		AgentType: AgentOpenCode,
	}

	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "config-opencode-01-0", Namespace: ns},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
		Spec:       corev1.PersistentVolumeClaimSpec{VolumeName: "pv-config", AccessModes: []corev1.PersistentVolumeAccessMode{"ReadWriteOnce"}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{}}},
	}

	client := fake.NewSimpleClientset(pvc)
	// Reactor: make PV.Get always fail with an internal error (simulating RBAC
	// not applied, timeout, etc.).
	client.PrependReactor("get", "persistentvolumes", func(a ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("simulated get error")
	})
	p := &Provisioner{k8s: client}

	err := p.retainPersistentVolumes(context.Background(), spec)
	if err == nil {
		t.Fatal("retainPersistentVolumes should return error when PV Get fails, got nil")
	}
	if !strings.Contains(err.Error(), "getting PV") {
		t.Errorf("unexpected error message: %v", err)
	}
}
