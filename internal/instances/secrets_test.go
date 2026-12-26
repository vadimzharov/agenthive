package instances

import (
	"context"
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
)

func TestGetPasswordsReturnsOnlyPasswordsForExposedHosts(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name        string
		spec        StoredSpec
		wantServer  string
		wantCode    string
		wantBrowser string
	}{
		{
			name:       "server host exposes server password",
			spec:       StoredSpec{IngressHost: "ui.example.com"},
			wantServer: "server-secret",
		},
		{
			name:       "opencode web UI and terminal both use Password",
			spec:       StoredSpec{AgentType: AgentOpenCode, IngressHost: "ui.example.com", IngressAuth: "password", OpencodeTerminalEnabled: true, OpencodeTerminalHost: "tty.example.com"},
			wantServer: "server-secret",
		},
		{
			name:       "protected opencode web UI leaves password for terminal",
			spec:       StoredSpec{AgentType: AgentOpenCode, IngressHost: "ui.example.com", IngressAuth: "agenthive", OpencodeTerminalEnabled: true, OpencodeTerminalHost: "tty.example.com"},
			wantServer: "server-secret",
		},
		{
			name: "protected opencode terminal leaves password for web UI",
			spec: StoredSpec{AgentType: AgentOpenCode, IngressHost: "ui.example.com", IngressAuth: "password", OpencodeTerminalEnabled: true, OpencodeTerminalHost: "tty.example.com", Capabilities: map[string]json.RawMessage{
				"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example.com","auth":"agenthive"}}`),
			}},
			wantServer: "server-secret",
		},
		{
			name: "protected opencode web UI and terminal hide password",
			spec: StoredSpec{AgentType: AgentOpenCode, IngressHost: "ui.example.com", IngressAuth: "agenthive", OpencodeTerminalEnabled: true, OpencodeTerminalHost: "tty.example.com", Capabilities: map[string]json.RawMessage{
				"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example.com","auth":"agenthive"}}`),
			}},
		},
		{
			name:       "terminal host exposes server password",
			spec:       StoredSpec{OpencodeTerminalEnabled: true, OpencodeTerminalHost: "tty.example.com"},
			wantServer: "server-secret",
		},
		{
			name:     "code and browser hosts expose enabled capability passwords",
			spec:     StoredSpec{CodeServerEnabled: true, CodeServerHost: "code.example.com", BrowserEnabled: true, BrowserHost: "browser.example.com"},
			wantCode: "code-secret", wantBrowser: "browser-secret",
		},
		{
			name: "capability hosts without enabled capabilities are hidden",
			spec: StoredSpec{CodeServerHost: "code.example.com", BrowserHost: "browser.example.com"},
		},
		{
			name: "enabled capabilities without hosts are hidden",
			spec: StoredSpec{CodeServerEnabled: true, BrowserEnabled: true},
		},
		{
			name: "AgentHive sign-in URLs do not return their passwords",
			spec: StoredSpec{AgentType: AgentClaude, IngressHost: "tty.example.com", BrowserEnabled: true, BrowserHost: "browser.example.com", Capabilities: map[string]json.RawMessage{
				"terminal": json.RawMessage(`{"tty":{"external":true,"host":"tty.example.com","auth":"agenthive"}}`),
				"browser":  json.RawMessage(`{"web":{"external":true,"host":"browser.example.com","auth":"agenthive"}}`),
			}},
		},
		{
			name: "protected code-server URL does not return its password",
			spec: StoredSpec{CodeServerEnabled: true, CodeServerHost: "ide.example.com", Capabilities: map[string]json.RawMessage{
				"code-server": json.RawMessage(`{"ide":{"external":true,"host":"ide.example.com","auth":"agenthive"}}`),
			}},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agent-server-auth", Namespace: "hive-bcdfghjklmnp"}, Data: map[string][]byte{"OPENCODE_SERVER_PASSWORD": []byte("server-secret")}},
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "hive-bcdfghjklmnp-code-server-ext", Namespace: "hive-bcdfghjklmnp"}, Data: map[string][]byte{"surface-ide-password": []byte("code-secret")}},
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "browser-auth", Namespace: "hive-bcdfghjklmnp"}, Data: map[string][]byte{"WEB_AUTHENTICATION_PASSWORD": []byte("browser-secret")}},
			)
			store := NewStore(client, newFakeDynamic(), storeTestNS)
			spec := tt.spec
			spec.Name, spec.ID, spec.Namespace = "agent", "bcdfghjklmnp", "hive-bcdfghjklmnp"
			if spec.AgentType == "" {
				spec.AgentType = AgentOpenCode
			}
			spec.WorkloadName = "agent"
			if err := store.Reserve(ctx, spec, "request"); err != nil {
				t.Fatal(err)
			}
			if tt.name == "AgentHive sign-in URLs do not return their passwords" {
				stored, err := store.GetByID(ctx, spec.ID)
				if err != nil || !hasAgentHiveProtectedSurface(*stored, "terminal", "tty") || !hasAgentHiveProtectedSurface(*stored, "browser", "web") {
					t.Fatalf("stored protected settings were lost: stored=%+v err=%v", stored.Capabilities, err)
				}
			}
			p := &Provisioner{k8s: client, store: store}
			got, err := p.GetPasswords(ctx, spec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.ServerPassword != tt.wantServer || got.CodeServerPassword != tt.wantCode || got.BrowserPassword != tt.wantBrowser {
				stored, _ := store.GetByID(ctx, spec.ID)
				t.Fatalf("GetPasswords() = %+v, want server=%q code=%q browser=%q (type=%q terminal=%v protected=%v)", got, tt.wantServer, tt.wantCode, tt.wantBrowser, stored.AgentType, isTerminalAgent(stored.AgentType), hasAgentHiveProtectedSurface(*stored, "terminal", "tty"))
			}
		})
	}
}

func TestGenerateExtensionSecretsCreatesNew(t *testing.T) {
	ctx := context.Background()
	// Pre-create an empty secret so the fake client's Update path works.
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-test-mydb-ext", Namespace: "hive-test"},
		Type:       corev1.SecretTypeOpaque,
	})
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	p := &Provisioner{k8s: client, store: store}

	secrets := []v1alpha1.SecretSpec{
		{Name: "password", Length: 32},
		{Name: "token"},
	}

	result, err := p.GenerateExtensionSecrets(ctx, "hive-test", "mydb", secrets)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 2 {
		t.Fatalf("got %d secrets, want 2", len(result))
	}
	if _, ok := result["password"]; !ok {
		t.Error("missing password secret")
	}
	if _, ok := result["token"]; !ok {
		t.Error("missing token secret")
	}
	// Values are base64url-encoded random bytes.
	if len(result["password"]) == 0 {
		t.Error("password should not be empty")
	}
	if len(result["token"]) == 0 {
		t.Error("token should not be empty")
	}

	// Verify the Secret was updated in the cluster.
	secret, err := client.CoreV1().Secrets("hive-test").Get(ctx, "hive-test-mydb-ext", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("secret not found: %v", err)
	}
	if string(secret.Data["password"]) != result["password"] {
		t.Error("secret data mismatch for password")
	}
	if string(secret.Data["token"]) != result["token"] {
		t.Error("secret data mismatch for token")
	}
}

func TestGenerateExtensionSecretsPreservesExisting(t *testing.T) {
	ctx := context.Background()
	// Pre-create the secret with known values.
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-test-mydb-ext", Namespace: "hive-test"},
		Data:       map[string][]byte{"password": []byte("existing-value"), "token": []byte("existing-token")},
	})
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	p := &Provisioner{k8s: client, store: store}

	secrets := []v1alpha1.SecretSpec{
		{Name: "password", Length: 32},
		{Name: "token"},
	}

	result, err := p.GenerateExtensionSecrets(ctx, "hive-test", "mydb", secrets)
	if err != nil {
		t.Fatal(err)
	}
	if result["password"] != "existing-value" {
		t.Errorf("password = %q, want existing-value", result["password"])
	}
	if result["token"] != "existing-token" {
		t.Errorf("token = %q, want existing-token", result["token"])
	}
}

func TestGenerateExtensionSecretsAddsNewKey(t *testing.T) {
	ctx := context.Background()
	// Pre-create secret with one key.
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-test-mydb-ext", Namespace: "hive-test"},
		Data:       map[string][]byte{"password": []byte("existing-password")},
	})
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	p := &Provisioner{k8s: client, store: store}

	secrets := []v1alpha1.SecretSpec{
		{Name: "password", Length: 32},
		{Name: "apiKey"},
	}

	result, err := p.GenerateExtensionSecrets(ctx, "hive-test", "mydb", secrets)
	if err != nil {
		t.Fatal(err)
	}
	// Existing key preserved.
	if result["password"] != "existing-password" {
		t.Errorf("password = %q, want existing-password", result["password"])
	}
	// New key generated with default length 32 (base64url of 32 bytes = 43 chars).
	if len(result["apiKey"]) == 0 {
		t.Error("apiKey should be generated")
	}
}

func TestGetExtensionSecretsReturnsExisting(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "hive-test-mydb-ext", Namespace: "hive-test"},
		Data:       map[string][]byte{"password": []byte("stored-password")},
	})
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	p := &Provisioner{k8s: client, store: store}

	result, err := p.GetExtensionSecrets(ctx, "hive-test", "mydb")
	if err != nil {
		t.Fatal(err)
	}
	if result["password"] != "stored-password" {
		t.Errorf("password = %q, want stored-password", result["password"])
	}
}

func TestGetExtensionSecretsReturnsEmptyForMissing(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	p := &Provisioner{k8s: client, store: store}

	result, err := p.GetExtensionSecrets(ctx, "hive-test", "mydb")
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 0 {
		t.Errorf("got %d secrets, want 0", len(result))
	}
}

func TestGenerateExtensionSecretsCreatesOnNotFoundWithNilExisting(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	store := NewStore(client, newFakeDynamic(), storeTestNS)
	p := &Provisioner{k8s: client, store: store}

	secrets := []v1alpha1.SecretSpec{
		{Name: "password", Length: 32},
	}

	result, err := p.GenerateExtensionSecrets(ctx, "hive-test", "mydb", secrets)
	if err != nil {
		t.Fatal(err)
	}
	if len(result) != 1 {
		t.Fatalf("got %d secrets, want 1", len(result))
	}
	if len(result["password"]) == 0 {
		t.Error("password should not be empty")
	}

	secret, err := client.CoreV1().Secrets("hive-test").Get(ctx, "hive-test-mydb-ext", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("secret not found: %v", err)
	}
	if string(secret.Data["password"]) != result["password"] {
		t.Error("secret data mismatch for password")
	}
}
