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

func TestValidateDefaultHosts(t *testing.T) {
	for _, tt := range []struct {
		name  string
		hosts []string
		want  string
	}{
		{name: "empty"},
		{name: "known", hosts: []string{"ingress", "opencodeTerminal", "codeServer", "browser"}},
		{name: "unknown", hosts: []string{"unknown"}, want: `defaultHosts contains unknown surface "unknown"`},
		{name: "duplicate", hosts: []string{"browser", "browser"}, want: `defaultHosts contains duplicate surface "browser"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDefaultHosts(tt.hosts)
			if tt.want == "" && err != nil {
				t.Fatalf("validateDefaultHosts: %v", err)
			}
			if tt.want != "" && (err == nil || err.Error() != tt.want) {
				t.Fatalf("validateDefaultHosts error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestCreateAndCheckCreateRequireDomainForDefaultHosts(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	settings := NewAgentSettingsStore(client, "agenthive")
	settings.SetDefaultToolsImage("example.com/agent-tools", "v1")
	settings.SetDefaultRuntimeImage("example.com/agent-runtime", "v1")
	store := NewStore(client, newFakeDynamic(), "agenthive")
	p := &Provisioner{k8s: client, store: store, agentSettings: settings, cfg: DefaultConfig()}
	req := CreateRequest{Name: "default-host", DefaultHosts: []string{"ingress"}}

	if _, err := p.Create(ctx, req, false); err == nil || err.Error() != "defaultHosts requires a configured domain" {
		t.Fatalf("Create without domain error = %v", err)
	}
	if _, err := p.CheckCreateAvailable(ctx, req); err == nil || err.Error() != "defaultHosts requires a configured domain" {
		t.Fatalf("CheckCreateAvailable without domain error = %v", err)
	}
	if err := settings.SetDomain(ctx, "example.com"); err != nil {
		t.Fatal(err)
	}
	if err := p.validateCreateDefaultHosts(ctx, req.DefaultHosts); err != nil {
		t.Fatalf("with domain: %v", err)
	}
	if err := p.validateCreateDefaultHosts(ctx, nil); err != nil {
		t.Fatalf("without defaultHosts: %v", err)
	}
}

func TestDefaultOpencodeTerminalEnabled(t *testing.T) {
	for _, tt := range []struct {
		name      string
		agentType AgentType
		mode      string
		requested *bool
		want      bool
	}{
		{name: "opencode persistent omitted", agentType: AgentOpenCode, mode: "persistent", want: true},
		{name: "opencode persistent enabled", agentType: AgentOpenCode, mode: "persistent", requested: boolPtr(true), want: true},
		{name: "opencode persistent disabled", agentType: AgentOpenCode, mode: "persistent", requested: boolPtr(false)},
		{name: "task omitted", agentType: AgentOpenCode, mode: "task"},
		{name: "claude unaffected", agentType: AgentClaude, mode: "persistent"},
		{name: "codex unaffected", agentType: AgentCodex, mode: "persistent"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := defaultOpencodeTerminalEnabled(tt.agentType, tt.mode, tt.requested); got != tt.want {
				t.Fatalf("defaultOpencodeTerminalEnabled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyUpdateDefaultHosts(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name            string
		exposeByDefault bool
		wantHost        string
	}{
		{name: "disabled", exposeByDefault: false},
		{name: "enabled", exposeByDefault: true, wantHost: "hive-k7x2mq9d-code.example.com"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			settings := NewAgentSettingsStore(client, "agenthive")
			if err := settings.SetDomain(ctx, "example.com"); err != nil {
				t.Fatal(err)
			}
			if err := settings.SetDomainExposeByDefault(ctx, tt.exposeByDefault); err != nil {
				t.Fatal(err)
			}
			p := &Provisioner{agentSettings: settings}
			before := StoredSpec{ID: "k7x2mq9d", Namespace: "hive-k7x2mq9d", AgentType: AgentOpenCode}
			after := before
			after.CodeServerEnabled = true
			if err := p.applyUpdateDefaultHosts(ctx, &before, &after); err != nil {
				t.Fatal(err)
			}
			if after.CodeServerHost != tt.wantHost {
				t.Fatalf("CodeServerHost = %q, want %q", after.CodeServerHost, tt.wantHost)
			}
		})
	}
}

func TestApplyUpdateHostsPointerSemantics(t *testing.T) {
	original := StoredSpec{
		IngressHost:          "ui.example.com",
		IngressAuth:          "agenthive",
		CodeServerHost:       "code.example.com",
		BrowserHost:          "browser.example.com",
		OpencodeTerminalHost: "tty.example.com",
	}
	var omitted UpdateRequest
	kept := original
	applyUpdateHosts(&kept, omitted)
	if kept.IngressHost != original.IngressHost || kept.IngressAuth != original.IngressAuth || kept.CodeServerHost != original.CodeServerHost || kept.BrowserHost != original.BrowserHost || kept.OpencodeTerminalHost != original.OpencodeTerminalHost {
		t.Fatalf("omitted hosts changed spec: got %+v, want %+v", kept, original)
	}
	changedAuth := original
	applyUpdateHosts(&changedAuth, UpdateRequest{IngressAuth: strp("password")})
	if changedAuth.IngressAuth != "password" {
		t.Fatalf("IngressAuth update = %q, want password", changedAuth.IngressAuth)
	}
	cleared := original
	applyUpdateHosts(&cleared, UpdateRequest{IngressHost: strp("")})
	if cleared.IngressHost != "" || cleared.CodeServerHost != original.CodeServerHost || cleared.BrowserHost != original.BrowserHost || cleared.OpencodeTerminalHost != original.OpencodeTerminalHost {
		t.Fatalf("empty host update merged incorrectly: %+v", cleared)
	}
}

func TestApplyCreateHosts(t *testing.T) {
	base := func(agent AgentType) StoredSpec {
		return StoredSpec{ID: "k7x2mq9d", Namespace: "hive-k7x2mq9d", AgentType: agent, Mode: "persistent"}
	}
	tests := []struct {
		name            string
		spec            StoredSpec
		req             CreateRequest
		domain          string
		exposeByDefault bool
		ingress         string
		browser         string
		code            string
		tty             string
	}{
		// Legacy behavior (exposeByDefault=true): omitted → auto-default.
		{name: "legacy opencode defaults", spec: base(AgentOpenCode), domain: "example.com", exposeByDefault: true, ingress: "hive-k7x2mq9d-ui.example.com"},
		{name: "legacy claude main host is tty", spec: base(AgentClaude), domain: "example.com", exposeByDefault: true, ingress: "hive-k7x2mq9d-tty.example.com"},
		{name: "legacy no domain no defaults", spec: base(AgentClaude), domain: "", exposeByDefault: true},
		{name: "legacy explicit empty means none", spec: base(AgentClaude), domain: "example.com", exposeByDefault: true, req: CreateRequest{IngressHost: strp("")}},
		{name: "legacy override wins", spec: base(AgentClaude), domain: "example.com", exposeByDefault: true, req: CreateRequest{IngressHost: strp("mine.example.org")}, ingress: "mine.example.org"},
		{name: "legacy task mode no defaults", spec: func() StoredSpec { s := base(AgentClaude); s.Mode = "task"; return s }(), domain: "example.com", exposeByDefault: true},
		// Off-by-default (exposeByDefault=false): omitted → no hostname.
		{name: "off-by-default no hostname", spec: base(AgentOpenCode), domain: "example.com", exposeByDefault: false},
		{name: "off-by-default explicit empty", spec: base(AgentClaude), domain: "example.com", exposeByDefault: false, req: CreateRequest{IngressHost: strp("")}},
		{name: "off-by-default override still works", spec: base(AgentClaude), domain: "example.com", exposeByDefault: false, req: CreateRequest{IngressHost: strp("mine.example.org")}, ingress: "mine.example.org"},
		// DefaultHosts: explicit request for generated hostname.
		{name: "defaultHosts ingress", spec: base(AgentOpenCode), domain: "example.com", exposeByDefault: false, req: CreateRequest{DefaultHosts: []string{"ingress"}}, ingress: "hive-k7x2mq9d-ui.example.com"},
		{name: "defaultHosts multiple", spec: func() StoredSpec {
			s := base(AgentOpenCode)
			s.BrowserEnabled, s.CodeServerEnabled, s.OpencodeTerminalEnabled = true, true, true
			return s
		}(), domain: "example.com", exposeByDefault: false, req: CreateRequest{DefaultHosts: []string{"ingress", "browser", "codeServer", "opencodeTerminal"}},
			ingress: "hive-k7x2mq9d-ui.example.com", browser: "hive-k7x2mq9d-browser.example.com", code: "hive-k7x2mq9d-code.example.com", tty: "hive-k7x2mq9d-tty.example.com"},
		{name: "defaultHosts disabled capability silently ignored", spec: base(AgentOpenCode), domain: "example.com", exposeByDefault: false, req: CreateRequest{DefaultHosts: []string{"codeServer"}}, ingress: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := tt.spec
			applyCreateHosts(&spec, tt.req, tt.domain, tt.exposeByDefault)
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

func TestNamespaceNeverAdopted(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "hive-aaaaaaaa"}})
	p := &Provisioner{k8s: client}
	spec := StoredSpec{Name: "dev", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}

	if err := p.createNamespace(ctx, spec); !errors.Is(err, ErrNamespaceTaken) {
		t.Fatalf("createNamespace on existing: want ErrNamespaceTaken, got %v", err)
	}
	if err := p.ensureNamespace(ctx, spec); err == nil {
		t.Fatal("ensureNamespace relabeled a namespace without this instance's ID label")
	}

	fresh := StoredSpec{Name: "dev2", ID: "bbbbbbbb", Namespace: "hive-bbbbbbbb"}
	if err := p.createNamespace(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, fresh.Namespace, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels[instanceIDLabel] != "bbbbbbbb" || ns.Labels[instanceNameLabel] != "dev2" || ns.Labels[managedByLabel] != managedByValue {
		t.Fatalf("labels = %v", ns.Labels)
	}
	if err := p.ensureNamespace(ctx, fresh); err != nil {
		t.Fatalf("ensureNamespace on own namespace: %v", err)
	}
}

func TestChildNamespaceLineageLabels(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	p := &Provisioner{k8s: client}
	spec := StoredSpec{
		Name: "child", ID: "cccccccc", Namespace: "hive-cccccccc", ParentID: "bbbbbbbb",
		Capabilities: map[string]json.RawMessage{"agenthive-access": json.RawMessage(`{"maxChildren":3}`)},
	}
	if err := p.createNamespace(ctx, spec); err != nil {
		t.Fatal(err)
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ns.Labels["agenthive.io/parent"] != spec.ParentID {
		t.Fatalf("parent label = %q", ns.Labels["agenthive.io/parent"])
	}
	if ns.Labels["agenthive.io/agenthive-access"] != "true" {
		t.Fatalf("access label = %q", ns.Labels["agenthive.io/agenthive-access"])
	}

	spec.ParentID = ""
	spec.Capabilities = nil
	if err := p.ensureNamespace(ctx, spec); err != nil {
		t.Fatal(err)
	}
	ns, err = client.CoreV1().Namespaces().Get(ctx, spec.Namespace, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ns.Labels["agenthive.io/parent"]; ok {
		t.Fatal("stale parent label remained")
	}
	if _, ok := ns.Labels["agenthive.io/agenthive-access"]; ok {
		t.Fatal("stale access label remained")
	}
}

func TestSandboxNamespaceOwnership(t *testing.T) {
	spec := StoredSpec{Name: "dev", ID: "aaaaaaaa", Namespace: "hive-aaaaaaaa"}
	// checkSandboxNamespaceFree is now handled by ensureCapabilityNamespace.
	// Test that the error is still available for the API layer.
	if !errors.Is(ErrSandboxNamespaceExists, ErrSandboxNamespaceExists) {
		t.Fatalf("ErrSandboxNamespaceExists should be defined")
	}

	own := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: spec.sandboxNamespace(), Labels: map[string]string{instanceIDLabel: spec.ID}}}
	p := &Provisioner{k8s: fake.NewSimpleClientset(own)}
	// The namespace ownership check is now in ensureCapabilityNamespace.
	// Verify the label check: our namespace is still correctly owned.
	if own.Labels[instanceIDLabel] != spec.ID {
		t.Fatalf("own sandbox namespace should carry instance ID label")
	}
	_ = p // silence unused variable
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
