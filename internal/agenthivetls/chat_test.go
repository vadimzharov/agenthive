package agenthivetls

import (
	"context"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"
)

func TestEnsureChatSecretKeepsBearerAndRenewsLeaf(t *testing.T) {
	client := fake.NewSimpleClientset()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	first, err := EnsureChatSecret(context.Background(), client, "agenthive", "agenthive-chat", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	secret := append([]byte(nil), first.Data["secret"]...)
	ca := append([]byte(nil), first.Data["ca.crt"]...)
	cert := append([]byte(nil), first.Data["tls.crt"]...)
	again, err := EnsureChatSecret(context.Background(), client, "agenthive", "agenthive-chat", "cluster.local", now.Add(100*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if string(again.Data["secret"]) != string(secret) || string(again.Data["ca.crt"]) != string(ca) || string(again.Data["tls.crt"]) != string(cert) {
		t.Fatal("valid chat credentials were replaced")
	}
	renewed, err := EnsureChatSecret(context.Background(), client, "agenthive", "agenthive-chat", "cluster.local", now.Add(340*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if string(renewed.Data["secret"]) != string(secret) || string(renewed.Data["ca.crt"]) != string(ca) || string(renewed.Data["tls.crt"]) == string(cert) {
		t.Fatal("chat leaf renewal did not preserve bearer and CA")
	}
}

func TestEnsureEgressProxySecretKeepsBearerAndRenewsLeaf(t *testing.T) {
	client := fake.NewSimpleClientset()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	first, err := EnsureEgressProxySecret(context.Background(), client, "agenthive", "agenthive-egress-proxy", "cluster.local", now)
	if err != nil {
		t.Fatal(err)
	}
	if first.Name != EgressProxySecretName || len(first.Data["secret"]) == 0 || len(first.Data["ca.crt"]) == 0 {
		t.Fatal("proxy credentials are incomplete")
	}
	secret := append([]byte(nil), first.Data["secret"]...)
	cert := append([]byte(nil), first.Data["tls.crt"]...)
	got, err := EnsureEgressProxySecret(context.Background(), client, "agenthive", "agenthive-egress-proxy", "cluster.local", now.Add(340*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Data["secret"]) != string(secret) || string(got.Data["tls.crt"]) == string(cert) {
		t.Fatal("proxy leaf renewal did not preserve the bearer secret")
	}
}
