package instances

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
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
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agent-server-auth", Namespace: "hive-bcdfghjklmnp"}, Data: map[string][]byte{"OPENCODE_SERVER_PASSWORD": []byte("server-secret")}},
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "code-server-auth", Namespace: "hive-bcdfghjklmnp"}, Data: map[string][]byte{"PASSWORD": []byte("code-secret")}},
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "browser-auth", Namespace: "hive-bcdfghjklmnp"}, Data: map[string][]byte{"WEB_AUTHENTICATION_PASSWORD": []byte("browser-secret")}},
			)
			store := NewStore(client, newFakeDynamic(), storeTestNS)
			spec := tt.spec
			spec.Name, spec.ID, spec.Namespace = "agent", "bcdfghjklmnp", "hive-bcdfghjklmnp"
			spec.AgentType, spec.WorkloadName = AgentOpenCode, "agent"
			if err := store.Reserve(ctx, spec, "request"); err != nil {
				t.Fatal(err)
			}
			p := &Provisioner{k8s: client, store: store}
			got, err := p.GetPasswords(ctx, spec.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.ServerPassword != tt.wantServer || got.CodeServerPassword != tt.wantCode || got.BrowserPassword != tt.wantBrowser {
				t.Fatalf("GetPasswords() = %+v, want server=%q code=%q browser=%q", got, tt.wantServer, tt.wantCode, tt.wantBrowser)
			}
		})
	}
}
