package agenthivetls

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"

	"github.com/vadimzharov/agenthive/internal/egressproxyapi"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	ChatSecretName        = "agenthive-chat"
	EgressProxySecretName = egressproxyapi.Name
)

// EnsureChatSecret creates chat credentials once and renews the leaf before
// expiry. A valid Secret and its bearer secret are preserved across restarts.
func EnsureChatSecret(ctx context.Context, client kubernetes.Interface, namespace, service, clusterDomain string, now time.Time) (*corev1.Secret, error) {
	return ensureServiceSecret(ctx, client, ChatSecretName, service, namespace, clusterDomain, now, "chat")
}

// EnsureEgressProxySecret creates proxy credentials once and renews the leaf
// certificate before expiry. Valid credentials and the bearer secret survive
// restarts, just like the Chat credentials.
func EnsureEgressProxySecret(ctx context.Context, client kubernetes.Interface, namespace, service, clusterDomain string, now time.Time) (*corev1.Secret, error) {
	return ensureServiceSecret(ctx, client, EgressProxySecretName, service, namespace, clusterDomain, now, "egress proxy")
}

func ensureServiceSecret(ctx context.Context, client kubernetes.Interface, name, service, namespace, clusterDomain string, now time.Time, purpose string) (*corev1.Secret, error) {
	secrets := client.CoreV1().Secrets(namespace)
	sec, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		sec, err = Generate(service, namespace, clusterDomain, now)
		if err != nil {
			return nil, err
		}
		sec.Name = name
		sec.Namespace = namespace
		sec.Type = corev1.SecretTypeOpaque
		sec.Data["secret"] = make([]byte, 32)
		if _, err = rand.Read(sec.Data["secret"]); err != nil {
			return nil, err
		}
		sec.Data["secret"] = []byte(base64.RawURLEncoding.EncodeToString(sec.Data["secret"]))
		sec.Data["ca.crt"] = append([]byte(nil), sec.Data["ca.crt"]...)
		return secrets.Create(ctx, sec, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("read %s credentials: %w", purpose, err)
	}
	if len(sec.Data["secret"]) == 0 || len(sec.Data["ca.crt"]) == 0 {
		return nil, fmt.Errorf("%s credentials Secret is incomplete", purpose)
	}
	if LeafNeedsRenewal(sec, now) {
		if err = RenewLeaf(sec, service, namespace, clusterDomain, now); err != nil {
			return nil, err
		}
		sec, err = secrets.Update(ctx, sec, metav1.UpdateOptions{})
		if err != nil {
			return nil, fmt.Errorf("renew %s certificate: %w", purpose, err)
		}
	}
	return sec, nil
}
