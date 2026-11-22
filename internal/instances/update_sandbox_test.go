package instances

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

// errQuotaRejected is injected on the instance namespace's ResourceQuota,
// the first Update step after the sandbox is enabled (ensureQuota), to
// stand in for any later failure (quota, NetworkPolicy, Helm, save).
var errQuotaRejected = errors.New("injected: quota write rejected")

func failInstanceQuota(client *fake.Clientset) {
	client.PrependReactor("*", "resourcequotas", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() == testInstanceNS && (a.GetVerb() == "create" || a.GetVerb() == "update") {
			return true, nil, errQuotaRejected
		}
		return false, nil, nil
	})
}

const (
	testInstanceID   = "aaaaaaaa"
	testInstanceNS   = "hive-aaaaaaaa"
	testSandboxNS    = "hive-aaaaaaaa-sandbox"
	testHiveNS       = "agenthive"
	testInstanceName = "x"
)

func newSandboxUpdateProvisioner(t *testing.T, spec StoredSpec, objects ...metav1.Object) (*Provisioner, *fake.Clientset) {
	t.Helper()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   testInstanceNS,
		Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: testInstanceID},
	}})
	for _, o := range objects {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: o.GetName(), Labels: o.GetLabels()}}
		if _, err := client.CoreV1().Namespaces().Create(context.Background(), ns, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	store := NewStore(client, newFakeDynamic(), testHiveNS)
	if err := store.Reserve(context.Background(), spec, "r1"); err != nil {
		t.Fatal(err)
	}
	settings := NewAgentSettingsStore(client, testHiveNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: settings,
		cfg:           DefaultConfig(),
	}
	return p, client
}

func baseSandboxSpec() StoredSpec {
	return StoredSpec{
		Name:      testInstanceName,
		ID:        testInstanceID,
		Namespace: testInstanceNS,
		AgentType: AgentClaude,
	}
}

func boolPtr(b bool) *bool { return &b }

func sandboxRoleBindingExists(t *testing.T, client *fake.Clientset) bool {
	t.Helper()
	_, err := client.RbacV1().RoleBindings(testSandboxNS).Get(context.Background(), k8sSandboxRoleBindingName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return true
}

func sandboxNamespace(t *testing.T, client *fake.Clientset) *corev1.Namespace {
	t.Helper()
	ns, err := client.CoreV1().Namespaces().Get(context.Background(), testSandboxNS, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

// countSandboxCreates counts namespace creates of the sandbox, from the
// fake client's action log.
func countSandboxCreates(client *fake.Clientset) int {
	n := 0
	for _, a := range client.Actions() {
		if c, ok := a.(k8stesting.CreateAction); ok && a.GetResource().Resource == "namespaces" {
			if ns, ok := c.GetObject().(*corev1.Namespace); ok && ns.Name == testSandboxNS {
				n++
			}
		}
	}
	return n
}

// rbCreated reports whether the admin RoleBinding was ever created in the
// sandbox, from the fake client's action log.
func rbCreated(client *fake.Clientset) bool {
	for _, a := range client.Actions() {
		if a.GetVerb() == "create" && a.GetResource().Resource == "rolebindings" && a.GetNamespace() == testSandboxNS {
			return true
		}
	}
	return false
}

func assertNotSaved(t *testing.T, p *Provisioner) {
	t.Helper()
	got, err := p.store.Get(context.Background(), testInstanceName)
	if err != nil {
		t.Fatal(err)
	}
	if got.K8sSandboxEnabled {
		t.Fatal("stored spec has K8sSandboxEnabled after a failed update")
	}
}

// Issue #126's repro: enabling the sandbox on a toolbox-less instance is
// rejected by validation, and must not create the sandbox first.
func TestUpdateRejectedByValidationCreatesNoSandbox(t *testing.T) {
	spec := baseSandboxSpec()
	spec.ToolboxDisabled = true
	p, client := newSandboxUpdateProvisioner(t, spec)

	_, err := p.Update(context.Background(), testInstanceName, UpdateRequest{K8sSandboxEnabled: boolPtr(true)}, false)
	if err == nil {
		t.Fatal("Update succeeded; want the toolbox validation error")
	}
	if ns := sandboxNamespace(t, client); ns != nil {
		t.Fatalf("sandbox namespace %q exists after a rejected update", ns.Name)
	}
	if sandboxRoleBindingExists(t, client) {
		t.Fatal("admin RoleBinding exists after a rejected update")
	}
	assertNotSaved(t, p)
}

// applyForSandbox runs the controller's apply step for the stored
// instance with the sandbox wanted, as after an Update that enabled it.
func applyForSandbox(t *testing.T, p *Provisioner) (*v1alpha1.AgentInstance, error) {
	t.Helper()
	ctx := context.Background()
	cr, err := p.store.GetCR(ctx, testInstanceID)
	if err != nil {
		t.Fatal(err)
	}
	spec := crToSpec(cr)
	spec.K8sSandboxEnabled = true
	_, applyErr := p.applyUpdate(ctx, cr, spec)
	after, err := p.store.GetCR(ctx, testInstanceID)
	if err != nil {
		t.Fatal(err)
	}
	return after, applyErr
}

// A sandbox is recorded in status as soon as it exists (issue #126 under
// the controller, #140): a later step failing leaves it owned by the
// record -- the spec still wants it, and the controller retries -- never
// orphaned.
func TestApplyRecordsSandboxBeforeLaterFailure(t *testing.T) {
	p, client := newSandboxUpdateProvisioner(t, baseSandboxSpec())
	failInstanceQuota(client)

	cr, err := applyForSandbox(t, p)
	if !errors.Is(err, errQuotaRejected) {
		t.Fatalf("apply err = %v; want the injected failure", err)
	}
	if n := countSandboxCreates(client); n != 1 {
		t.Fatalf("sandbox namespace created %d times; want 1", n)
	}
	if !sandboxRoleBindingExists(t, client) {
		t.Fatal("RoleBinding missing; the sandbox step didn't run")
	}
	if cr.Status.SandboxNamespace != testSandboxNS {
		t.Fatalf("status.sandboxNamespace = %q; the sandbox exists but isn't recorded", cr.Status.SandboxNamespace)
	}
}

// A sandbox namespace this instance kept from an earlier disable
// (auto-delete off) is reused and recorded, not refused.
func TestApplyReusesKeptSandboxNamespace(t *testing.T) {
	kept := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   testSandboxNS,
		Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: testInstanceID},
	}}
	p, client := newSandboxUpdateProvisioner(t, baseSandboxSpec(), kept)
	failInstanceQuota(client)

	cr, err := applyForSandbox(t, p)
	if !errors.Is(err, errQuotaRejected) {
		t.Fatalf("apply err = %v; want the injected failure", err)
	}
	if !rbCreated(client) || cr.Status.SandboxNamespace != testSandboxNS {
		t.Fatalf("kept namespace not reused: RoleBinding created=%v, status=%q", rbCreated(client), cr.Status.SandboxNamespace)
	}
}

// A namespace with the sandbox's name that belongs to someone else is
// refused and left alone, and not recorded as this instance's.
func TestApplySandboxNeverTouchesForeignNamespace(t *testing.T) {
	foreign := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   testSandboxNS,
		Labels: map[string]string{"owner": "someone-else"},
	}}
	p, client := newSandboxUpdateProvisioner(t, baseSandboxSpec(), foreign)

	cr, err := applyForSandbox(t, p)
	if !errors.Is(err, ErrSandboxNamespaceExists) {
		t.Fatalf("apply err = %v; want ErrSandboxNamespaceExists", err)
	}
	ns := sandboxNamespace(t, client)
	if ns == nil || ns.Labels["owner"] != "someone-else" || ns.Labels[instanceIDLabel] != "" {
		t.Fatalf("foreign namespace changed: %+v", ns)
	}
	if sandboxRoleBindingExists(t, client) {
		t.Fatal("admin RoleBinding created in a foreign namespace")
	}
	if cr.Status.SandboxNamespace != "" {
		t.Fatalf("foreign namespace recorded as this instance's sandbox: %q", cr.Status.SandboxNamespace)
	}
}

// TestEnsureK8sSandboxDeletesOldAdminBinding: ensureK8sSandbox deletes the
// legacy agent-sa-admin RoleBinding (left by a previous version that bound
// to the `admin` ClusterRole) and creates agent-sa-sandbox → ClusterRole/agenthive-sandbox.
func TestEnsureK8sSandboxDeletesOldAdminBinding(t *testing.T) {
	spec := baseSandboxSpec()
	p, client := newSandboxUpdateProvisioner(t, spec)

	// Pre-create the old admin binding in the sandbox namespace.
	// First create the sandbox namespace.
	ctx := context.Background()
	_, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   testSandboxNS,
			Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: testInstanceID},
		},
	}, metav1.CreateOptions{})
	if err == nil {
		// Namespace already exists from newSandboxUpdateProvisioner's sandbox creation path
		// Ignore - it's fine either way
	}

	oldRB := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-sa-admin",
			Namespace: testSandboxNS,
		},
		RoleRef: rbacv1.RoleRef{
			Kind:     "ClusterRole",
			Name:     "admin",
			APIGroup: "rbac.authorization.k8s.io",
		},
	}
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Create(ctx, oldRB, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Run ensureK8sSandbox.
	quota := defaultK8sSandboxSettings
	err = p.ensureK8sSandbox(ctx, spec, quota, false)
	if err != nil {
		t.Fatal(err)
	}

	// Old admin binding should be gone.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, "agent-sa-admin", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("agent-sa-admin RoleBinding still exists after ensureK8sSandbox")
	}

	// New sandbox binding should exist and reference agenthive-sandbox.
	newRB, err := client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, k8sSandboxRoleBindingName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if newRB.RoleRef.Name != "agenthive-sandbox" {
		t.Fatalf("RoleBinding references %q, want agenthive-sandbox", newRB.RoleRef.Name)
	}
}

// TestRelabelSandboxNamespaces: only touches labeled -sandbox namespaces.
func TestRelabelSandboxNamespaces(t *testing.T) {
	spec := baseSandboxSpec()
	p, client := newSandboxUpdateProvisioner(t, spec)
	ctx := context.Background()

	// Create a sandbox namespace with restricted PSA.
	sandboxNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: testSandboxNS,
			Labels: map[string]string{
				managedByLabel:                       managedByValue,
				"pod-security.kubernetes.io/enforce": "restricted",
			},
		},
	}
	_, err := client.CoreV1().Namespaces().Create(ctx, sandboxNS, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Create an unlabeled namespace (should NOT be touched).
	unlabeledNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "some-other-ns",
			Labels: map[string]string{},
		},
	}
	_, err = client.CoreV1().Namespaces().Create(ctx, unlabeledNS, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Re-label to baseline.
	err = p.RelabelSandboxNamespaces(ctx, "baseline")
	if err != nil {
		t.Fatal(err)
	}

	// Sandbox namespace should be updated.
	ns, err := client.CoreV1().Namespaces().Get(ctx, testSandboxNS, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "baseline" {
		t.Fatalf("sandbox namespace PSA = %q, want baseline", ns.Labels["pod-security.kubernetes.io/enforce"])
	}

	// Unlabeled namespace should NOT be touched.
	ns3, err := client.CoreV1().Namespaces().Get(ctx, "some-other-ns", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, hasLabel := ns3.Labels["pod-security.kubernetes.io/enforce"]; hasLabel {
		t.Fatal("unlabeled namespace was incorrectly touched by RelabelSandboxNamespaces")
	}

	// testInstanceNS (does NOT end in -sandbox) should NOT be touched even though
	// it has the managedBy label.
	ns2, err := client.CoreV1().Namespaces().Get(ctx, testInstanceNS, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns2.Labels["pod-security.kubernetes.io/enforce"] == "baseline" {
		// testInstanceNS was created by newSandboxUpdateProvisioner without a PSA label,
		// so it shouldn't have one now.
		t.Fatal("non-sandbox namespace was incorrectly touched by RelabelSandboxNamespaces")
	}
}

// TestRelabelSandboxNamespacesReturnsError: when a namespace update fails,
// the error lists the failed namespaces.
func TestRelabelSandboxNamespacesReturnsError(t *testing.T) {
	spec := baseSandboxSpec()
	p, client := newSandboxUpdateProvisioner(t, spec)
	ctx := context.Background()

	// Create a sandbox namespace.
	sandboxNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: testSandboxNS,
			Labels: map[string]string{
				managedByLabel:                       managedByValue,
				"pod-security.kubernetes.io/enforce": "restricted",
			},
		},
	}
	_, err := client.CoreV1().Namespaces().Create(ctx, sandboxNS, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Inject a failure on namespace update.
	client.PrependReactor("update", "namespaces", func(a k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(corev1.Resource("namespaces"), testSandboxNS, errors.New("forbidden"))
	})

	err = p.RelabelSandboxNamespaces(ctx, "baseline")
	if err == nil {
		t.Fatal("expected error from RelabelSandboxNamespaces")
	}
	if !strings.Contains(err.Error(), testSandboxNS) {
		t.Fatalf("error does not mention failed namespace: %v", err)
	}
}

// TestReconcileSandboxes: ReconcileSandboxes migrates an existing sandbox
// from the old agent-sa-admin binding to agent-sa-sandbox → ClusterRole/agenthive-sandbox,
// and sets the PSA enforce label.
func TestReconcileSandboxes(t *testing.T) {
	spec := baseSandboxSpec()
	spec.K8sSandboxEnabled = true
	spec.K8sSandboxNamespace = testSandboxNS
	p, client := newSandboxUpdateProvisioner(t, spec)
	ctx := context.Background()

	// Create the sandbox namespace with the old admin binding (as if from v0.5.3).
	sandboxNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: testSandboxNS,
			Labels: map[string]string{
				managedByLabel:                       managedByValue,
				"pod-security.kubernetes.io/enforce": "baseline",
			},
		},
	}
	_, err := client.CoreV1().Namespaces().Create(ctx, sandboxNS, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	oldRB := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-sa-admin",
			Namespace: testSandboxNS,
		},
		RoleRef: rbacv1.RoleRef{
			Kind:     "ClusterRole",
			Name:     "admin",
			APIGroup: "rbac.authorization.k8s.io",
		},
	}
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Create(ctx, oldRB, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Run ReconcileSandboxes.
	p.ReconcileSandboxes(ctx)

	// Old admin binding should be gone.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, "agent-sa-admin", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("agent-sa-admin RoleBinding still exists after ReconcileSandboxes")
	}

	// New sandbox binding should exist and reference agenthive-sandbox.
	newRB, err := client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, k8sSandboxRoleBindingName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if newRB.RoleRef.Name != "agenthive-sandbox" {
		t.Fatalf("RoleBinding references %q, want agenthive-sandbox", newRB.RoleRef.Name)
	}

	// PSA enforce label should be "restricted" (default).
	ns, err := client.CoreV1().Namespaces().Get(ctx, testSandboxNS, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["pod-security.kubernetes.io/enforce"] != "restricted" {
		t.Fatalf("PSA enforce = %q, want restricted", ns.Labels["pod-security.kubernetes.io/enforce"])
	}
}

// TestReconcileSandboxesSkipsNonSandboxNamespace: a namespace without the
// managedBy label or without -sandbox suffix is not touched.
func TestReconcileSandboxesSkipsNonSandboxNamespace(t *testing.T) {
	spec := baseSandboxSpec()
	spec.K8sSandboxEnabled = true
	spec.K8sSandboxNamespace = testSandboxNS
	p, client := newSandboxUpdateProvisioner(t, spec)
	ctx := context.Background()

	// Create a namespace that looks like a sandbox but isn't labeled as ours.
	foreignNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: testSandboxNS,
			Labels: map[string]string{
				"owner": "someone-else",
			},
		},
	}
	_, err := client.CoreV1().Namespaces().Create(ctx, foreignNS, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Create the old admin binding in it.
	oldRB := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agent-sa-admin",
			Namespace: testSandboxNS,
		},
		RoleRef: rbacv1.RoleRef{
			Kind:     "ClusterRole",
			Name:     "admin",
			APIGroup: "rbac.authorization.k8s.io",
		},
	}
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Create(ctx, oldRB, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Run ReconcileSandboxes.
	p.ReconcileSandboxes(ctx)

	// Foreign namespace should be untouched — old binding still exists.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, "agent-sa-admin", metav1.GetOptions{})
	if err != nil {
		t.Fatal("foreign namespace was touched: old binding was deleted")
	}

	// New binding should NOT exist.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, k8sSandboxRoleBindingName, metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("new binding was created in a foreign namespace")
	}
}
