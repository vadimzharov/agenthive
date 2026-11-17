package instances

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// missingCreds fails every lookup, like a credential deleted from the
// library: applyCredentials is the first step after the sandbox is enabled.
type missingCreds struct{}

var errCredGone = errors.New("credential not found")

func (missingCreds) SSHMaterial(context.Context, string) (map[string]string, error) {
	return nil, errCredGone
}
func (missingCreds) EnvMaterial(context.Context, []string) (map[string]string, error) {
	return nil, errCredGone
}
func (missingCreds) MergedDockerConfigJSON(context.Context, []string) (string, error) {
	return "", errCredGone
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
	store := NewStore(client, testHiveNS)
	if err := store.Reserve(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	settings := NewAgentSettingsStore(client, testHiveNS)
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	p := &Provisioner{
		k8s:           client,
		store:         store,
		agentSettings: settings,
		creds:         missingCreds{},
		cfg: ProvisionerConfig{
			DefaultResourceRequestsCPU:    "100m",
			DefaultResourceRequestsMemory: "128Mi",
			DefaultResourceLimitsMemory:   "1Gi",
		},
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

	_, err := p.Update(context.Background(), testInstanceName, UpdateRequest{K8sSandboxEnabled: boolPtr(true)})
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

// A failure after the sandbox was created (here: a missing credential)
// deletes the sandbox namespace this update created.
func TestUpdateFailingAfterSandboxEnableRollsBackNewNamespace(t *testing.T) {
	p, client := newSandboxUpdateProvisioner(t, baseSandboxSpec())

	_, err := p.Update(context.Background(), testInstanceName, UpdateRequest{
		K8sSandboxEnabled:  boolPtr(true),
		EnvCredentialNames: []string{"gone"},
	})
	if !errors.Is(err, errCredGone) {
		t.Fatalf("Update err = %v; want the credential error", err)
	}
	if ns := sandboxNamespace(t, client); ns != nil {
		t.Fatalf("sandbox namespace %q still exists after rollback", ns.Name)
	}
	assertNotSaved(t, p)
}

// A sandbox namespace this instance kept from an earlier disable
// (auto-delete off) may hold the agent's workloads: rollback only revokes
// the RoleBinding again and keeps the namespace.
func TestUpdateFailingAfterSandboxEnableKeepsKeptNamespace(t *testing.T) {
	kept := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   testSandboxNS,
		Labels: map[string]string{managedByLabel: managedByValue, instanceIDLabel: testInstanceID},
	}}
	p, client := newSandboxUpdateProvisioner(t, baseSandboxSpec(), kept)

	_, err := p.Update(context.Background(), testInstanceName, UpdateRequest{
		K8sSandboxEnabled:  boolPtr(true),
		EnvCredentialNames: []string{"gone"},
	})
	if !errors.Is(err, errCredGone) {
		t.Fatalf("Update err = %v; want the credential error", err)
	}
	if sandboxNamespace(t, client) == nil {
		t.Fatal("kept sandbox namespace was deleted by the rollback")
	}
	if sandboxRoleBindingExists(t, client) {
		t.Fatal("admin RoleBinding still exists after rollback")
	}
	assertNotSaved(t, p)
}

// A namespace with the sandbox's name that belongs to someone else is
// refused, and the rollback leaves it alone.
func TestUpdateSandboxEnableNeverTouchesForeignNamespace(t *testing.T) {
	foreign := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   testSandboxNS,
		Labels: map[string]string{"owner": "someone-else"},
	}}
	p, client := newSandboxUpdateProvisioner(t, baseSandboxSpec(), foreign)

	_, err := p.Update(context.Background(), testInstanceName, UpdateRequest{K8sSandboxEnabled: boolPtr(true)})
	if !errors.Is(err, ErrSandboxNamespaceExists) {
		t.Fatalf("Update err = %v; want ErrSandboxNamespaceExists", err)
	}
	ns := sandboxNamespace(t, client)
	if ns == nil {
		t.Fatal("foreign namespace was deleted")
	}
	if ns.Labels["owner"] != "someone-else" || ns.Labels[instanceIDLabel] != "" {
		t.Fatalf("foreign namespace labels changed: %v", ns.Labels)
	}
	if sandboxRoleBindingExists(t, client) {
		t.Fatal("admin RoleBinding created in a foreign namespace")
	}
	assertNotSaved(t, p)
}
