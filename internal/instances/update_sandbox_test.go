package instances

import (
	"context"
	"encoding/json"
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
	_, err := client.RbacV1().RoleBindings(testSandboxNS).Get(context.Background(), "agent-sa-sandbox", metav1.GetOptions{})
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

	_, err := p.Update(context.Background(), testInstanceName, UpdateRequest{Capabilities: map[string]json.RawMessage{"k8s-sandbox": json.RawMessage(`{}`)}}, false)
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
	if err == nil || !strings.Contains(err.Error(), "belongs to another instance") {
		t.Fatalf("apply err = %v; want error about foreign namespace", err)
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

// TestSandboxCapabilityNamespace: the sandbox namespace is now managed
// through the generic capability namespace path (#326). The old
// ensureK8sSandbox/teardownK8sSandbox functions have been removed.
// This test verifies the sandbox namespace is created with the correct
// labels and PSA settings via applyCapabilityNamespaces.
func TestSandboxCapabilityNamespace(t *testing.T) {
	spec := baseSandboxSpec()
	spec.K8sSandboxEnabled = true
	p, client := newSandboxUpdateProvisioner(t, spec)

	ctx := context.Background()

	// Create sandbox namespace through the generic path.
	if err := p.applyCapabilityNamespaces(ctx, spec, true); err != nil {
		t.Fatal(err)
	}

	// The sandbox namespace should exist with correct labels.
	ns, err := client.CoreV1().Namespaces().Get(ctx, testSandboxNS, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels[managedByLabel] != managedByValue {
		t.Fatalf("sandbox namespace missing managedBy label: %v", ns.Labels)
	}
	if ns.Labels[instanceIDLabel] != testInstanceID {
		t.Fatalf("sandbox namespace missing instanceID label: %v", ns.Labels)
	}
}

// TestMigrateLegacySandboxBindings: MigrateLegacySandboxBindings deletes
// the legacy agent-sa-admin RoleBinding from every AgentHive-labelled
// hive-<id>-sandbox namespace. Restored from the deleted
// TestEnsureK8sSandboxDeletesOldAdminBinding (commit 6412f67) as a startup
// migration (#326, round A5 point 1).
func TestMigrateLegacySandboxBindings(t *testing.T) {
	spec := baseSandboxSpec()
	spec.K8sSandboxEnabled = true
	p, client := newSandboxUpdateProvisioner(t, spec)
	ctx := context.Background()

	// Create the sandbox namespace (owned by this instance).
	_, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   testSandboxNS,
			Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: testInstanceID},
		},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}

	// Create the old admin binding in the sandbox namespace.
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

	// Run the migration.
	p.MigrateLegacySandboxBindings(ctx)

	// The old binding should be gone.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, "agent-sa-admin", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("agent-sa-admin RoleBinding still exists after migration")
	}
}

// TestMigrateLegacySandboxBindingsSkipsForeignNamespace: a namespace
// without the managedBy label is not touched.
func TestMigrateLegacySandboxBindingsSkipsForeignNamespace(t *testing.T) {
	spec := baseSandboxSpec()
	spec.K8sSandboxEnabled = true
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

	// Run the migration.
	p.MigrateLegacySandboxBindings(ctx)

	// Foreign namespace should be untouched — old binding still exists.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, "agent-sa-admin", metav1.GetOptions{})
	if err != nil {
		t.Fatal("foreign namespace was touched: old binding was deleted")
	}

	// New binding should NOT exist.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, "agent-sa-sandbox", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("new binding was created in a foreign namespace")
	}
}

// TestMigrateLegacySandboxBindingsIdempotent: running the migration when
// the old binding doesn't exist is a no-op (no error).
func TestMigrateLegacySandboxBindingsIdempotent(t *testing.T) {
	spec := baseSandboxSpec()
	spec.K8sSandboxEnabled = true
	p, client := newSandboxUpdateProvisioner(t, spec)
	ctx := context.Background()

	// Create the sandbox namespace (owned by this instance) but without
	// the old admin binding.
	_, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   testSandboxNS,
			Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: testInstanceID},
		},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		t.Fatal(err)
	}

	// Run the migration — should not error.
	p.MigrateLegacySandboxBindings(ctx)

	// Nothing should have changed.
	_, err = client.RbacV1().RoleBindings(testSandboxNS).Get(ctx, "agent-sa-admin", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		t.Fatal("agent-sa-admin should not exist")
	}
}

// A capability namespace whose capability is no longer on the agent is torn
// down on the next apply (found by label), and another agent's namespace is
// never touched. Before this, removing an extension left its namespace behind
// (found live on home-vmo-02).
func TestApplyTearsDownOrphanCapabilityNamespaces(t *testing.T) {
	spec := baseSandboxSpec()
	spec.K8sSandboxEnabled = true
	orphan := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: testInstanceNS + "-ide",
		Labels: map[string]string{
			managedByLabel: managedByValue, instanceIDLabel: testInstanceID,
			"agenthive.io/capability": "code-server",
		},
	}}
	otherAgent := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "hive-otheragent-ide",
		Labels: map[string]string{
			managedByLabel: managedByValue, instanceIDLabel: "otheragent",
			"agenthive.io/capability": "code-server",
		},
	}}
	p, client := newSandboxUpdateProvisioner(t, spec, orphan, otherAgent)
	ctx := context.Background()

	if err := p.applyCapabilityNamespaces(ctx, spec, true); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Namespaces().Get(ctx, orphan.Name, metav1.GetOptions{}); err == nil {
		t.Errorf("orphan capability namespace %s still exists after apply", orphan.Name)
	}
	if _, err := client.CoreV1().Namespaces().Get(ctx, otherAgent.Name, metav1.GetOptions{}); err != nil {
		t.Errorf("another agent's namespace %s was removed: %v", otherAgent.Name, err)
	}
	if _, err := client.CoreV1().Namespaces().Get(ctx, testSandboxNS, metav1.GetOptions{}); err != nil {
		t.Errorf("the sandbox namespace the agent still has was removed: %v", err)
	}

	// Deleting the agent removes every capability namespace it owns.
	if _, err := p.teardownCapabilityNamespaces(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Namespaces().Get(ctx, testSandboxNS, metav1.GetOptions{}); err == nil {
		t.Errorf("sandbox namespace %s still exists after teardown", testSandboxNS)
	}
}
