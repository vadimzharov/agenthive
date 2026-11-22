package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// TestPodSecurityFor is a table test for the podSecurityFor function.
func TestPodSecurityFor(t *testing.T) {
	tests := []struct {
		name              string
		spec              StoredSpec
		buildkitIsolation string
		wantLevel         string
		wantReasons       []string
	}{
		{
			name:        "plain instance is restricted",
			spec:        StoredSpec{Name: "dev", ID: "aaaa", Namespace: "hive-aaaa"},
			wantLevel:   "restricted",
			wantReasons: nil,
		},
		{
			name: "browser enabled is baseline",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				BrowserEnabled: true,
			},
			wantLevel:   "baseline",
			wantReasons: []string{"browser: runs as root with added capabilities"},
		},
		{
			name: "buildkit privileged isolation is privileged",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				BuildkitEnabled: true,
			},
			buildkitIsolation: "privileged",
			wantLevel:         "privileged",
			wantReasons:       []string{"buildkit: buildkitd runs privileged"},
		},
		{
			name: "buildkit rootless isolation is not privileged",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				BuildkitEnabled: true,
			},
			buildkitIsolation: "rootless",
			wantLevel:         "restricted",
			wantReasons:       nil,
		},
		{
			name: "buildkit kata isolation is not privileged",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				BuildkitEnabled: true,
			},
			buildkitIsolation: "kata",
			wantLevel:         "restricted",
			wantReasons:       nil,
		},
		{
			name: "buildkit privileged takes precedence over browser",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				BuildkitEnabled: true,
				BrowserEnabled:  true,
			},
			buildkitIsolation: "privileged",
			wantLevel:         "privileged",
			wantReasons:       []string{"buildkit: buildkitd runs privileged"},
		},
		{
			name: "buildkit rootless + browser → baseline",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				BuildkitEnabled: true,
				BrowserEnabled:  true,
			},
			buildkitIsolation: "rootless",
			wantLevel:         "baseline",
			wantReasons:       []string{"browser: runs as root with added capabilities"},
		},
		{
			name: "code-server only is restricted",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				CodeServerEnabled: true,
			},
			wantLevel:   "restricted",
			wantReasons: nil,
		},
		{
			name: "registry only is restricted",
			spec: StoredSpec{
				Name: "dev", ID: "aaaa", Namespace: "hive-aaaa",
				RegistryEnabled: true,
			},
			wantLevel:   "restricted",
			wantReasons: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotLevel, gotReasons := podSecurityFor(tt.spec, tt.buildkitIsolation)
			if gotLevel != tt.wantLevel {
				t.Errorf("level = %q, want %q", gotLevel, tt.wantLevel)
			}
			if len(gotReasons) != len(tt.wantReasons) {
				t.Errorf("reasons = %v, want %v", gotReasons, tt.wantReasons)
				return
			}
			for i := range gotReasons {
				if gotReasons[i] != tt.wantReasons[i] {
					t.Errorf("reasons[%d] = %q, want %q", i, gotReasons[i], tt.wantReasons[i])
				}
			}
		})
	}
}

// TestNamespaceLabelPSA verifies that applyNamespace sets the correct
// PSA enforce label based on the instance's capabilities, and that
// toggling browser on an existing namespace re-labels it.
func TestNamespaceLabelPSA(t *testing.T) {
	ctx := context.Background()

	// --- Create with browser → baseline ---
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client}
	specBrowser := StoredSpec{
		Name: "dev", ID: "bbbb", Namespace: "hive-bbbb",
		BrowserEnabled: true,
	}
	if err := p.createNamespace(ctx, specBrowser); err != nil {
		t.Fatalf("createNamespace with browser: %v", err)
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-bbbb", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Errorf("browser namespace enforce = %q, want baseline", ns.Labels["pod-security.kubernetes.io/enforce"])
	}

	// --- Create plain → restricted ---
	specPlain := StoredSpec{Name: "plain", ID: "cccc", Namespace: "hive-cccc"}
	if err := p.createNamespace(ctx, specPlain); err != nil {
		t.Fatalf("createNamespace plain: %v", err)
	}
	ns, err = client.CoreV1().Namespaces().Get(ctx, "hive-cccc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Errorf("plain namespace enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}

	// --- Create with buildkit (rootless default) → restricted ---
	specBuildkit := StoredSpec{
		Name: "bk", ID: "dddd", Namespace: "hive-dddd",
		BuildkitEnabled: true,
	}
	if err := p.createNamespace(ctx, specBuildkit); err != nil {
		t.Fatalf("createNamespace with buildkit: %v", err)
	}
	ns, err = client.CoreV1().Namespaces().Get(ctx, "hive-dddd", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// With default rootless isolation, agent namespace stays restricted.
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Errorf("buildkit (rootless) namespace enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}

	// --- Update: toggle browser off → re-labels to restricted ---
	specNoBrowser := StoredSpec{
		Name: "dev", ID: "bbbb", Namespace: "hive-bbbb",
		BrowserEnabled: false,
	}
	if err := p.ensureNamespace(ctx, specNoBrowser); err != nil {
		t.Fatalf("ensureNamespace toggling browser off: %v", err)
	}
	ns, err = client.CoreV1().Namespaces().Get(ctx, "hive-bbbb", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Errorf("after disabling browser enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}

	// --- Update: toggle browser back on → re-labels to baseline ---
	specBrowser2 := StoredSpec{
		Name: "dev", ID: "bbbb", Namespace: "hive-bbbb",
		BrowserEnabled: true,
	}
	if err := p.ensureNamespace(ctx, specBrowser2); err != nil {
		t.Fatalf("ensureNamespace toggling browser on: %v", err)
	}
	ns, err = client.CoreV1().Namespaces().Get(ctx, "hive-bbbb", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Errorf("after re-enabling browser enforce = %q, want baseline", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}

// TestPodNotRunning verifies that the shell error for non-running pod is ErrPodNotRunning.
func TestPodNotRunning(t *testing.T) {
	if ErrPodNotRunning == nil {
		t.Error("ErrPodNotRunning is nil")
	}
	if got := ErrPodNotRunning.Error(); got == "" {
		t.Error("ErrPodNotRunning.Error() is empty")
	}
}

// TestNamespaceEnsureIDConflict checks ensureNamespace won't adopt
// a namespace that has a different instance ID.
func TestNamespaceEnsureIDConflict(t *testing.T) {
	ctx := context.Background()
	existing := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "hive-aaaa",
			Labels: map[string]string{
				instanceIDLabel: "other-id",
			},
		},
	}
	client := fake.NewSimpleClientset(existing)
	p := &Provisioner{k8s: client}
	spec := StoredSpec{Name: "dev", ID: "aaaa", Namespace: "hive-aaaa"}
	err := p.ensureNamespace(ctx, spec)
	if err == nil {
		t.Fatal("ensureNamespace should reject namespace with different instance ID")
	}
	if got := err.Error(); got == "" {
		t.Error("error message is empty")
	}
}

// TestBuildNamespacePSA verifies buildNamespacePSA always returns
// "privileged" (plan v2: rootless needs seccomp/AppArmor Unconfined).
func TestBuildNamespacePSA(t *testing.T) {
	for _, isolation := range []string{"rootless", "kata", "privileged"} {
		got := buildNamespacePSA(isolation)
		if got != "privileged" {
			t.Errorf("buildNamespacePSA(%q) = %q, want privileged", isolation, got)
		}
	}
}

// TestEnsureBuildNamespace verifies the build namespace is created with
// the correct PSA labels and ResourceQuota.
func TestEnsureBuildNamespace(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	p := &Provisioner{
		k8s: client,
		cfg: ProvisionerConfig{
			DefaultResourceRequestsCPU:    "100m",
			DefaultResourceRequestsMemory: "128Mi",
			DefaultResourceLimitsMemory:   "256Mi",
		},
	}
	spec := StoredSpec{Name: "dev", ID: "bbbb", Namespace: "hive-bbbb"}

	if err := p.ensureBuildNamespace(ctx, spec, "rootless"); err != nil {
		t.Fatalf("ensureBuildNamespace: %v", err)
	}

	ns, err := client.CoreV1().Namespaces().Get(ctx, "hive-bbbb-build", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get build namespace: %v", err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "privileged" {
		t.Errorf("build namespace enforce = %q, want privileged", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
	if ns.Labels[instanceIDLabel] != "bbbb" {
		t.Errorf("build namespace instanceID = %q, want bbbb", ns.Labels[instanceIDLabel])
	}

	// Check ResourceQuota exists.
	rq, err := client.CoreV1().ResourceQuotas("hive-bbbb-build").Get(ctx, "buildkit-quota", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get ResourceQuota: %v", err)
	}
	pods := rq.Spec.Hard[corev1.ResourcePods]
	if pods.Cmp(*resource.NewQuantity(10, resource.DecimalSI)) != 0 {
		t.Errorf("quota maxPods = %v, want 10", pods)
	}
}

// TestTeardownBuildNamespace verifies the build namespace is deleted.
func TestTeardownBuildNamespace(t *testing.T) {
	ctx := context.Background()
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-cccc-build"},
	}
	client := fake.NewSimpleClientset(ns)
	p := &Provisioner{k8s: client}

	if err := p.teardownBuildNamespace(ctx, "hive-cccc-build"); err != nil {
		t.Fatalf("teardownBuildNamespace: %v", err)
	}

	_, err := client.CoreV1().Namespaces().Get(ctx, "hive-cccc-build", metav1.GetOptions{})
	if err == nil {
		t.Fatal("build namespace should be deleted")
	}
}

// TestTeardownBuildNamespaceNotFound verifies that deleting a non-existent
// build namespace is not an error (best-effort).
func TestTeardownBuildNamespaceNotFound(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client}

	err := p.teardownBuildNamespace(ctx, "hive-dddd-build")
	if err != nil {
		t.Fatalf("teardownBuildNamespace on non-existent namespace should not error: %v", err)
	}
}

// TestBuildNamespaceIdentity verifies buildNamespace() returns the
// correct name.
func TestBuildNamespaceIdentity(t *testing.T) {
	spec := StoredSpec{Name: "dev", ID: "xxxx", Namespace: "hive-xxxx"}
	got := spec.buildNamespace()
	if got != "hive-xxxx-build" {
		t.Errorf("buildNamespace() = %q, want hive-xxxx-build", got)
	}
}
