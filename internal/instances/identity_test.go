package instances

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/fake"
)

func TestNewInstanceID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id, err := newInstanceID()
		if err != nil {
			t.Fatal(err)
		}
		if len(id) != instanceIDLength {
			t.Fatalf("id %q: want length %d", id, instanceIDLength)
		}
		for _, c := range id {
			if !strings.ContainsRune(instanceIDAlphabet, c) {
				t.Fatalf("id %q: character %q outside alphabet", id, c)
			}
		}
		spec := StoredSpec{ID: id, Namespace: instanceNamespace(id)}
		for _, ns := range []string{spec.Namespace, spec.sandboxNamespace()} {
			if errs := validation.IsDNS1123Label(ns); len(errs) > 0 {
				t.Fatalf("namespace %q invalid: %v", ns, errs)
			}
		}
		// Longest generated hostname label must stay a valid DNS label.
		if errs := validation.IsDNS1123Label(spec.Namespace + "-" + hostSuffixBrowser); len(errs) > 0 {
			t.Fatalf("host label invalid: %v", errs)
		}
		seen[id] = true
	}
	if len(seen) < 999 {
		t.Fatalf("only %d distinct IDs out of 1000", len(seen))
	}
}

func TestIdentityDerivedNames(t *testing.T) {
	spec := StoredSpec{Name: "dev", ID: "k7x2mq9d", Namespace: instanceNamespace("k7x2mq9d")}
	if spec.Namespace != "hive-k7x2mq9d" {
		t.Fatalf("namespace = %q", spec.Namespace)
	}
	if spec.releaseName() != "hive-k7x2mq9d" {
		t.Fatalf("release = %q", spec.releaseName())
	}
	if spec.sandboxNamespace() != "hive-k7x2mq9d-sandbox" {
		t.Fatalf("sandbox = %q", spec.sandboxNamespace())
	}
	for _, n := range []string{spec.Namespace, spec.releaseName(), spec.sandboxNamespace()} {
		if strings.Contains(n, spec.Name) {
			t.Fatalf("%q contains the instance name", n)
		}
	}
}

func strp(s string) *string { return &s }

func TestApplyCreateHosts(t *testing.T) {
	base := func(agent AgentType) StoredSpec {
		return StoredSpec{ID: "k7x2mq9d", Namespace: "hive-k7x2mq9d", AgentType: agent, Mode: "persistent"}
	}
	tests := []struct {
		name    string
		spec    StoredSpec
		req     CreateRequest
		domain  string
		ingress string
		browser string
		code    string
		tty     string
	}{
		{name: "opencode defaults", spec: base(AgentOpenCode), domain: "example.com", ingress: "hive-k7x2mq9d-ui.example.com"},
		{name: "claude main host is tty", spec: base(AgentClaude), domain: "example.com", ingress: "hive-k7x2mq9d-tty.example.com"},
		{name: "no domain no defaults", spec: base(AgentClaude), domain: ""},
		{name: "explicit empty means none", spec: base(AgentClaude), domain: "example.com", req: CreateRequest{IngressHost: strp("")}},
		{name: "override wins", spec: base(AgentClaude), domain: "example.com", req: CreateRequest{IngressHost: strp("mine.example.org")}, ingress: "mine.example.org"},
		{
			name: "capabilities only when enabled",
			spec: func() StoredSpec {
				s := base(AgentOpenCode)
				s.BrowserEnabled, s.CodeServerEnabled, s.OpencodeTerminalEnabled = true, true, true
				return s
			}(),
			domain:  "example.com",
			ingress: "hive-k7x2mq9d-ui.example.com",
			browser: "hive-k7x2mq9d-browser.example.com",
			code:    "hive-k7x2mq9d-code.example.com",
			tty:     "hive-k7x2mq9d-tty.example.com",
		},
		{name: "disabled capability gets no default", spec: base(AgentOpenCode), domain: "example.com", ingress: "hive-k7x2mq9d-ui.example.com"},
		{name: "task mode no defaults", spec: func() StoredSpec { s := base(AgentClaude); s.Mode = "task"; return s }(), domain: "example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := tt.spec
			applyCreateHosts(&spec, tt.req, tt.domain)
			if spec.IngressHost != tt.ingress || spec.BrowserHost != tt.browser || spec.CodeServerHost != tt.code || spec.OpencodeTerminalHost != tt.tty {
				t.Fatalf("got ingress=%q browser=%q code=%q tty=%q", spec.IngressHost, spec.BrowserHost, spec.CodeServerHost, spec.OpencodeTerminalHost)
			}
		})
	}
}

func newTestStore() *Store {
	return NewStore(fake.NewSimpleClientset(), newFakeDynamic(), "agenthive")
}

func TestStoreReserveIsExclusive(t *testing.T) {
	store := newTestStore()
	ctx := context.Background()

	// Two concurrent Creates for the same name with different IDs: exactly
	// one reservation wins.
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, id := range []string{"aaaaaaaa", "bbbbbbbb"} {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			results[i] = store.Reserve(ctx, StoredSpec{Name: "dev", ID: id, Namespace: instanceNamespace(id)}, "r1")
		}(i, id)
	}
	wg.Wait()
	wins, conflicts := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrAlreadyExists):
			conflicts++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("wins=%d conflicts=%d", wins, conflicts)
	}
}

func TestStoreSaveNeverResurrects(t *testing.T) {
	store := newTestStore()
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}

	if err := store.SaveSpec(ctx, spec, "r2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Save on missing record: want ErrNotFound, got %v", err)
	}
	if err := store.Reserve(ctx, spec, "r1"); err != nil {
		t.Fatal(err)
	}
	spec.Provisioning = false
	if err := store.SaveSpec(ctx, spec, "r2"); err != nil {
		t.Fatalf("Save on own record: %v", err)
	}
	// Same name, now owned by a different ID (deleted and re-created
	// meanwhile): a late Save from the old Create must not overwrite it.
	other := spec
	other.ID = "bbbbbbbb"
	if err := store.SaveSpec(ctx, other, "r2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Save with foreign ID: want ErrNotFound, got %v", err)
	}
	got, err := store.Get(ctx, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "aaaaaaaa" {
		t.Fatalf("record ID = %q", got.ID)
	}
}

func TestStoreLegacyRecords(t *testing.T) {
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), "agenthive")
	ctx := context.Background()

	legacy, _ := json.Marshal(StoredSpec{Name: "old"}) // no ID/Namespace: pre-#110
	if _, err := client.CoreV1().ConfigMaps("agenthive").Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      configMapName("old"),
			Namespace: "agenthive",
			Labels:    map[string]string{managedByLabel: managedByValue, instanceNameLabel: "old"},
		},
		Data: map[string]string{storeConfigMapKind: string(legacy)},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := store.Reserve(ctx, StoredSpec{Name: "new", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}, "r1"); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Get(ctx, "old"); !errors.Is(err, ErrLegacyInstance) {
		t.Fatalf("Get legacy: want ErrLegacyInstance, got %v", err)
	}
	specs, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 1 || specs[0].Name != "new" {
		t.Fatalf("List = %+v, want only the new-style record", specs)
	}
	// The legacy name stays taken until the record is migrated/removed.
	p := &Provisioner{k8s: client, store: store}
	if err := p.checkNameAvailable(ctx, "old"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("checkNameAvailable legacy: want ErrAlreadyExists, got %v", err)
	}
	if err := store.Reserve(ctx, StoredSpec{Name: "old", ID: "bbbbbbbb", Namespace: "hive-bbbbbbbb"}, "r1"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("Reserve over legacy: want ErrAlreadyExists, got %v", err)
	}
}

func TestNamespaceNeverAdopted(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa"}})
	p := &Provisioner{k8s: client}
	spec := StoredSpec{Name: "dev", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}

	if err := p.createNamespace(ctx, spec, false); !errors.Is(err, ErrNamespaceTaken) {
		t.Fatalf("createNamespace on existing: want ErrNamespaceTaken, got %v", err)
	}
	if err := p.ensureNamespace(ctx, spec, false); err == nil {
		t.Fatal("ensureNamespace relabeled a namespace without this instance's ID label")
	}

	fresh := StoredSpec{Name: "dev2", ID: "bbbbbbbb", Namespace: "hive-bbbbbbbb"}
	if err := p.createNamespace(ctx, fresh, false); err != nil {
		t.Fatal(err)
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, fresh.Namespace, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels[instanceIDLabel] != "bbbbbbbb" || ns.Labels[instanceNameLabel] != "dev2" || ns.Labels[managedByLabel] != managedByValue {
		t.Fatalf("labels = %v", ns.Labels)
	}
	if err := p.ensureNamespace(ctx, fresh, true); err != nil {
		t.Fatalf("ensureNamespace on own namespace: %v", err)
	}
}

func TestSandboxNamespaceOwnership(t *testing.T) {
	ctx := context.Background()
	spec := StoredSpec{Name: "dev", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}
	foreign := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.sandboxNamespace()}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(foreign)}
	if err := p.checkSandboxNamespaceFree(ctx, spec); !errors.Is(err, ErrSandboxNamespaceExists) {
		t.Fatalf("foreign sandbox namespace: want ErrSandboxNamespaceExists, got %v", err)
	}

	own := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.sandboxNamespace(), Labels: map[string]string{instanceIDLabel: spec.ID}}}
	p = &Provisioner{k8s: fake.NewSimpleClientset(own)}
	if err := p.checkSandboxNamespaceFree(ctx, spec); err != nil {
		t.Fatalf("own leftover sandbox namespace should be reusable: %v", err)
	}
}

func TestWaitForNamespaceNotTerminating(t *testing.T) {
	ctx := context.Background()
	terminating := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa-sandbox"},
		Status:     corev1.NamespaceStatus{Phase: corev1.NamespaceTerminating},
	}
	p := &Provisioner{k8s: fake.NewSimpleClientset(terminating)}
	if err := p.waitForNamespaceNotTerminating(ctx, terminating.Name, 0); !errors.Is(err, ErrSandboxNamespaceTerminating) {
		t.Fatalf("still terminating: want ErrSandboxNamespaceTerminating, got %v", err)
	}
	if err := p.waitForNamespaceNotTerminating(ctx, "absent", 0); err != nil {
		t.Fatalf("absent namespace: %v", err)
	}
}
